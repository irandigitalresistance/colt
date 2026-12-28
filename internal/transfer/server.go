package transfer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/methods"
)

// Fault controls a synthetic test endpoint. It never changes network policy.
type Fault struct {
	Path    string `json:"method"`
	Client  string `json:"client,omitempty"`
	Mode    string `json:"mode"`
	DelayMS int64  `json:"delay_ms,omitempty"`
}

func SetFault(root string, fault Fault) error {
	if _, err := profile.LoadServer(root); err != nil {
		return err
	}
	if err := fault.validate(); err != nil {
		return err
	}
	return disk.WriteJSON(filepath.Join(root, "fixture-condition.json"), fault)
}

func (f Fault) validate() error {
	if f.Path != "all" && !methods.IsPath(f.Path) || f.Client != "" && !disk.ValidLabel(f.Client) {
		return errors.New("invalid lab path or client")
	}
	switch {
	case (f.Mode == "ready" || f.Mode == "unavailable") && f.DelayMS == 0:
		return nil
	case f.Mode == "delay" && f.DelayMS >= 1 && f.DelayMS <= 2000:
		return nil
	default:
		return errors.New("invalid fixture condition")
	}
}

type fixtureServer struct {
	root   string
	store  *Store
	events *evidence.Journal
}

func Serve(ctx context.Context, root string, ready func()) error {
	release, err := disk.Lock(filepath.Join(root, ".server.lock"))
	if err != nil {
		return err
	}
	defer release()
	settings, err := profile.LoadServer(root)
	if err != nil {
		return err
	}
	cert, err := settings.TLS()
	if err != nil {
		return err
	}
	journal, err := evidence.NewJournal(root, "server")
	if err != nil {
		return err
	}
	service := &fixtureServer{root, NewStore(filepath.Join(root, "files")), journal}
	servers := make([]*http.Server, 0, len(settings.Endpoints))
	listeners := make([]net.Listener, 0, len(settings.Endpoints))
	for _, endpoint := range settings.Endpoints {
		addr := net.JoinHostPort(settings.Address, strconv.Itoa(int(endpoint.Port)))
		listener, err := net.Listen("tcp4", addr)
		if err != nil {
			for _, opened := range listeners {
				opened.Close()
			}
			return err
		}
		listeners = append(listeners, listener)
		servers = append(servers, &http.Server{
			Handler: service.handler(endpoint.Method), Protocols: protocols(endpoint.Method),
			TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
			ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
			WriteTimeout: 45 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192,
		})
	}
	failures := make(chan error, len(servers))
	for i, server := range servers {
		go func() { failures <- server.ServeTLS(listeners[i], "", "") }()
	}
	if ready != nil {
		ready()
	}
	select {
	case <-ctx.Done():
		err = nil
	case err = <-failures:
	}
	for _, server := range servers {
		bound, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if closeErr := server.Shutdown(bound); closeErr != nil {
			server.Close()
		}
		cancel()
	}
	return err
}

func protocols(method string) *http.Protocols {
	p := new(http.Protocols)
	definition, _ := methods.ByID(method)
	p.SetHTTP1(definition.Protocol == "HTTP/1.1")
	p.SetHTTP2(definition.Protocol == "HTTP/2.0")
	return p
}

type requestContext struct {
	server  *fixtureServer
	writer  http.ResponseWriter
	request *http.Request
	event   evidence.Event
}

func (s *fixtureServer) handler(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/health" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		client := r.Header.Get("X-Colt-Client")
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !profile.Authorized(s.root, client, token) {
			failure(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		c := requestContext{
			server: s, writer: w, request: r,
			event: evidence.Event{Client: client, Method: path, Condition: "baseline"},
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/probe" {
			c.probe()
			return
		}
		attempt, err := strconv.Atoi(r.Header.Get("X-Colt-Attempt"))
		if err != nil || attempt < 1 || attempt > 1000000 {
			failure(w, http.StatusBadRequest, "invalid-request")
			return
		}
		c.event.Attempt = attempt
		if r.Method == http.MethodPost && r.URL.Path == "/v1/transfer" {
			c.begin()
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) != 6 || parts[0] != "" || parts[1] != "v1" || parts[2] != "transfer" ||
			!disk.ValidLabel(parts[3]) || !disk.ValidLabel(parts[4]) {
			failure(w, http.StatusNotFound, "invalid-request")
			return
		}
		c.event.Experiment, c.event.Transfer = parts[3], parts[4]
		record, err := s.store.Read(client, parts[3], parts[4])
		if err != nil {
			c.storeError(err)
			return
		}
		c.event.Direction, c.event.Condition = record.Spec.Direction, record.Spec.Condition
		if !c.allowed() {
			return
		}
		switch {
		case parts[5] == "chunk" && r.Method == http.MethodGet && record.Spec.Direction == "download":
			c.download(record)
		case parts[5] == "chunk" && r.Method == http.MethodPut && record.Spec.Direction == "upload":
			c.upload()
		case parts[5] == "verify" && r.Method == http.MethodPost:
			c.verify(record)
		default:
			failure(w, http.StatusBadRequest, "invalid-request")
		}
	}
}

func (c *requestContext) emit(kind, category string, bytes int64) bool {
	event := c.event
	event.Kind, event.Category, event.Verified = kind, category, bytes
	if err := c.server.events.Emit(event); err != nil {
		failure(c.writer, http.StatusInternalServerError, "storage")
		return false
	}
	return true
}

func (c *requestContext) allowed() bool {
	var f Fault
	err := disk.ReadJSON(filepath.Join(c.server.root, "fixture-condition.json"), &f)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || f.validate() != nil {
		failure(c.writer, http.StatusInternalServerError, "storage")
		return false
	}
	if (f.Path != "all" && f.Path != c.event.Method) || (f.Client != "" && f.Client != c.event.Client) {
		return true
	}
	switch f.Mode {
	case "unavailable":
		if c.emit("path-unavailable", "unavailable", 0) {
			failure(c.writer, http.StatusServiceUnavailable, "unavailable")
		}
		return false
	case "delay":
		timer := time.NewTimer(time.Duration(f.DelayMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-c.request.Context().Done():
			return false
		}
	}
	return true
}

func (c *requestContext) probe() {
	c.event.Experiment = c.request.URL.Query().Get("experiment")
	c.event.Transfer = "probe"
	if !disk.ValidLabel(c.event.Experiment) {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	if c.allowed() && c.emit("probe", "ok", 0) {
		reply(c.writer, map[string]string{"status": "ok"})
	}
}

func (c *requestContext) begin() {
	var spec Spec
	if err := disk.Decode(http.MaxBytesReader(c.writer, c.request.Body, 4096), &spec); err != nil || spec.Validate() != nil {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	c.event.Experiment, c.event.Transfer, c.event.Direction, c.event.Condition =
		spec.Experiment, spec.ID, spec.Direction, spec.Condition
	if !c.allowed() {
		return
	}
	r, err := c.server.store.Begin(c.event.Client, spec)
	if err != nil {
		c.storeError(err)
		return
	}
	if c.emit("accepted", "", r.Verified) {
		reply(c.writer, r)
	}
}

func (c *requestContext) offset() (int64, error) {
	return strconv.ParseInt(c.request.URL.Query().Get("offset"), 10, 64)
}

func (c *requestContext) download(r Record) {
	offset, err := c.offset()
	if err != nil {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	data, err := r.Spec.Fixture(offset, nil)
	if err != nil {
		c.storeError(err)
		return
	}
	if !c.emit("sent", "", offset) {
		return
	}
	c.writer.Header().Set("Content-Type", "application/octet-stream")
	c.writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	c.writer.Write(data)
}

func (c *requestContext) upload() {
	offset, err := c.offset()
	if err != nil {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.writer, c.request.Body, ChunkSize))
	if err != nil {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	c.storeReply(c.server.store.WriteChunk(c.event.Client, c.event.Experiment, c.event.Transfer, offset, data))
}

func (c *requestContext) verify(r Record) {
	if r.Spec.Direction == "upload" {
		c.storeReply(c.server.store.Verify(c.event.Client, c.event.Experiment, c.event.Transfer))
		return
	}
	var receipt struct {
		Digest string `json:"digest"`
	}
	if err := disk.Decode(http.MaxBytesReader(c.writer, c.request.Body, 4096), &receipt); err != nil || len(receipt.Digest) != 64 {
		failure(c.writer, http.StatusBadRequest, "invalid-request")
		return
	}
	c.storeReply(c.server.store.Confirm(c.event.Client, c.event.Experiment, c.event.Transfer, receipt.Digest))
}

func (c *requestContext) storeReply(r Record, changed bool, err error) {
	if err != nil {
		c.storeError(err)
		return
	}
	kind := "confirmed"
	if r.Completed {
		kind = "finished"
	} else if !changed {
		kind = "duplicate"
	}
	if c.emit(kind, "", r.Verified) {
		reply(c.writer, r)
	}
}

func (c *requestContext) storeError(err error) {
	status, category := http.StatusInternalServerError, "storage"
	switch {
	case errors.Is(err, ErrIntegrity):
		status, category = http.StatusUnprocessableEntity, "integrity"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrOffset):
		status, category = http.StatusConflict, "conflict"
	case errors.Is(err, os.ErrNotExist):
		status, category = http.StatusNotFound, "missing"
	}
	if c.emit("error", category, 0) {
		failure(c.writer, status, category)
	}
}

func failure(w http.ResponseWriter, status int, category string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"category": category})
}

func reply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

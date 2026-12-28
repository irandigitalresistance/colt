package transfer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/methods"
)

type Client struct {
	profile profile.Client
	paths   map[string]*labPath
	root    string
	logSize int64
}

type ClientSettings struct {
	LogMaxBytes int64
	Platform    string
}

type labPath struct {
	url, protocol string
	client        *http.Client
	identity      profile.Client
	platform      string
}

type Options struct {
	Paths        []string
	RequestLimit time.Duration
	Retry        time.Duration
	Pace         time.Duration
}

type Result struct {
	Spec      Spec   `json:"spec"`
	Verified  int64  `json:"verified"`
	Digest    string `json:"digest"`
	Attempts  int    `json:"attempts"`
	Method    string `json:"method,omitempty"`
	Completed bool   `json:"completed"`
}

type CheckResult struct {
	Method   string `json:"method"`
	Outcome  string `json:"outcome"`
	Category string `json:"category,omitempty"`
	Millis   int64  `json:"elapsed_ms"`
}

type pathError struct {
	category  string
	retryable bool
}

func (e pathError) Error() string { return e.category }

func NewClient(p profile.Client, root string) (*Client, error) {
	return NewClientWithSettings(p, root, ClientSettings{})
}

func NewClientWithSettings(p profile.Client, root string, settings ClientSettings) (*Client, error) {
	platform := settings.Platform
	if platform == "" {
		platform = "cli"
	}
	if platform != "cli" && platform != "android" {
		return nil, errors.New("unknown COLT client platform")
	}
	if settings.LogMaxBytes < 0 {
		return nil, errors.New("invalid event retention limit")
	}
	roots, err := p.Roots()
	if err != nil {
		return nil, err
	}
	paths := make(map[string]*labPath)
	for _, e := range p.Endpoints {
		method, ok := methods.ByID(e.Method)
		if !ok || !profile.LabAddress(p.Address) || e.Port == 0 {
			return nil, errors.New("invalid lab endpoint")
		}
		address := net.JoinHostPort(p.Address, strconv.Itoa(int(e.Port)))
		// The transport can keep a dial alive after a request has expired.
		// Bound it independently so a restored path does not inherit old work.
		connectLimit := time.Duration(p.Defaults.RequestMillis) * time.Millisecond
		dialer := &net.Dialer{Timeout: connectLimit, KeepAlive: 15 * time.Second}
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, target string) (net.Conn, error) {
				if target != address {
					return nil, errors.New("unexpected fixture destination")
				}
				return dialer.DialContext(ctx, "tcp4", address)
			},
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
			Protocols:       protocols(e.Method), IdleConnTimeout: 15 * time.Second,
			TLSHandshakeTimeout: connectLimit,
			MaxConnsPerHost:     2, MaxIdleConnsPerHost: 1, DisableCompression: true,
		}
		paths[e.Method] = &labPath{
			url: "https://" + address, protocol: method.Protocol, identity: p, platform: platform,
			client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}},
		}
	}
	return &Client{profile: p, paths: paths, root: root, logSize: settings.LogMaxBytes}, nil
}

func (c *Client) Close() {
	for _, path := range c.paths {
		path.client.CloseIdleConnections()
	}
}

func (p *labPath) request(ctx context.Context, timeout time.Duration, method, route string,
	attempt int, data []byte, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, p.url+route, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Colt-Client", p.identity.ClientID)
	req.Header.Set("X-Colt-Client-Kind", p.platform)
	req.Header.Set("Authorization", "Bearer "+p.identity.Token)
	req.Header.Set("X-Colt-Attempt", strconv.Itoa(attempt))
	res, err := p.client.Do(req)
	if err != nil {
		p.client.CloseIdleConnections()
		return nil, connectionError(ctx, err)
	}
	defer res.Body.Close()
	if res.Proto != p.protocol {
		return nil, pathError{"protocol-mismatch", false}
	}
	if res.StatusCode != http.StatusOK {
		return nil, responseError(res.StatusCode)
	}
	if maxBytes < 1 {
		return nil, pathError{"invalid-response", false}
	}
	out, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, connectionError(ctx, err)
	}
	if int64(len(out)) > maxBytes {
		return nil, pathError{"invalid-response", false}
	}
	return out, nil
}

func connectionError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	var timeout net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return pathError{"timeout", true}
	}
	var verification *tls.CertificateVerificationError
	if errors.As(err, &verification) {
		return pathError{"certificate", false}
	}
	return pathError{"unreachable", true}
}

func responseError(code int) error {
	switch code {
	case http.StatusServiceUnavailable:
		return pathError{"unavailable", true}
	case http.StatusUnauthorized:
		return pathError{"unauthorized", false}
	case http.StatusConflict:
		return pathError{"conflict", false}
	case http.StatusInternalServerError:
		return pathError{"storage", false}
	case http.StatusUnprocessableEntity:
		return pathError{"integrity", false}
	default:
		return pathError{"invalid-response", false}
	}
}

func (p *labPath) record(ctx context.Context, timeout time.Duration, method, route string, attempt int,
	data []byte, spec Spec) (Record, error) {
	var r Record
	raw, err := p.request(ctx, timeout, method, route, attempt, data, 4096)
	if err != nil {
		return r, err
	}
	if err := disk.Decode(bytes.NewReader(raw), &r); err != nil || r.Spec != spec ||
		r.Verified < 0 || r.Verified > spec.Size ||
		(r.Verified != spec.Size && r.Verified%ChunkSize != 0) ||
		(r.Completed && (r.Verified != spec.Size || len(r.Digest) != 64)) {
		return r, pathError{"invalid-response", false}
	}
	return r, nil
}

func (c *Client) checkDNS(ctx context.Context, limit time.Duration) error {
	if c.profile.DNS == "" {
		return pathError{"not-configured", false}
	}
	addr := net.JoinHostPort(c.profile.DNS, "53")
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		dialer := &net.Dialer{}
		return dialer.DialContext(ctx, network, addr)
	}}
	hosts, err := resolver.LookupIP(ctx, "ip4", "allowed.test.")
	if err != nil {
		return pathError{"lookup-failed", false}
	}
	for _, ip := range hosts {
		if ip.String() == c.profile.Address {
			return nil
		}
	}
	return pathError{"unexpected-answer", false}
}

func (c *Client) Check(ctx context.Context, experiment string) ([]CheckResult, error) {
	if !disk.ValidLabel(experiment) {
		return nil, errors.New("choose a valid experiment label")
	}
	j, err := evidence.NewJournal(c.root, "client", c.logSize)
	if err != nil {
		return nil, err
	}
	return c.check(ctx, experiment, "", j, time.Duration(c.profile.Defaults.RequestMillis)*time.Millisecond)
}

func (c *Client) check(ctx context.Context, experiment, associated string, j *evidence.Journal,
	timeout time.Duration) ([]CheckResult, error) {
	checks := make([]CheckResult, 0, len(c.profile.Endpoints)+1)
	for _, endpoint := range append(append([]profile.Endpoint{}, c.profile.Endpoints...), profile.Endpoint{Method: "lab-dns"}) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := time.Now()
		var err error
		if endpoint.Method == "lab-dns" {
			err = c.checkDNS(ctx, timeout)
		} else {
			var b []byte
			b, err = c.paths[endpoint.Method].request(ctx, timeout, http.MethodGet,
				"/v1/probe?experiment="+experiment, 0, nil, 1024)
			var probe struct {
				Status string `json:"status"`
			}
			if err == nil && (disk.Decode(bytes.NewReader(b), &probe) != nil || probe.Status != "ok") {
				err = pathError{"invalid-response", false}
			}
		}
		r := CheckResult{Method: endpoint.Method, Outcome: "passed", Millis: time.Since(start).Milliseconds()}
		status := "ok"
		if err != nil {
			r.Outcome, r.Category = "failed", errorCategory(err)
			status = r.Category
			if status == "not-configured" {
				r.Outcome = "unsupported"
			}
		}
		checks = append(checks, r)
		if associated == "" {
			associated = "probe"
		}
		if err := j.Emit(evidence.Event{
			Experiment: experiment, Client: c.profile.ClientID, Transfer: associated,
			Kind: "probe", Condition: "baseline", Method: endpoint.Method, Category: status,
		}); err != nil {
			return nil, err
		}
	}
	return checks, nil
}

type session struct {
	Spec      Spec     `json:"spec"`
	Paths     []string `json:"paths"`
	Verified  int64    `json:"verified"`
	Method    string   `json:"method"`
	Attempt   int      `json:"attempt"`
	Completed bool     `json:"completed"`
	Digest    string   `json:"digest,omitempty"`
}

type runner struct {
	client  *Client
	store   *Store
	journal *evidence.Journal
	record  session
	file    string
	options Options
}

func (c *Client) Run(ctx context.Context, spec Spec, options Options) (Result, error) {
	if err := spec.Validate(); err != nil {
		return Result{}, err
	}
	if err := c.configure(&options); err != nil {
		return Result{}, err
	}
	path := filepath.Join(c.root, "sessions", c.profile.ClientID, spec.Experiment, spec.ID)
	release, err := disk.Lock(filepath.Join(path, ".lock"))
	if err != nil {
		return Result{}, err
	}
	defer release()
	r, err := c.openSession(path, spec, options)
	if err != nil {
		return Result{}, err
	}
	if r.record.Completed {
		if spec.Direction == "download" {
			if _, _, err := r.store.Verify(c.profile.ClientID, spec.Experiment, spec.ID); err != nil {
				return r.result(), err
			}
		}
		return r.result(), nil
	}
	if r.record.Attempt == 0 {
		// Record all standard path checks even if the first one succeeds.
		if _, err := c.check(ctx, spec.Experiment, spec.ID, r.journal, options.RequestLimit); err != nil {
			return r.result(), err
		}
	}
	err = r.run(ctx)
	return r.result(), err
}

func (c *Client) configure(o *Options) error {
	if len(o.Paths) == 0 {
		for _, path := range c.profile.Endpoints {
			o.Paths = append(o.Paths, path.Method)
		}
	}
	seen := make(map[string]bool)
	for _, path := range o.Paths {
		if c.paths[path] == nil || seen[path] {
			return errors.New("choose distinct configured transfer methods")
		}
		seen[path] = true
	}
	if o.RequestLimit == 0 {
		o.RequestLimit = time.Duration(c.profile.Defaults.RequestMillis) * time.Millisecond
	}
	if o.Retry == 0 {
		o.Retry = time.Duration(c.profile.Defaults.RetryMillis) * time.Millisecond
	}
	if o.RequestLimit < 100*time.Millisecond || o.RequestLimit > 30*time.Second ||
		o.Retry < 25*time.Millisecond || o.Retry > 5*time.Second || o.Pace < 0 || o.Pace > 5*time.Second {
		return errors.New("invalid request, retry or pacing interval")
	}
	return nil
}

func (c *Client) openSession(path string, spec Spec, options Options) (*runner, error) {
	file := filepath.Join(path, "session.json")
	record := session{Spec: spec, Paths: options.Paths}
	err := disk.ReadJSON(file, &record)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := disk.WriteJSON(file, record); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case record.Spec != spec || !slices.Equal(record.Paths, options.Paths):
		return nil, ErrConflict
	}
	journal, err := evidence.NewJournal(c.root, "client", c.logSize)
	if err != nil {
		return nil, err
	}
	store := NewStore(filepath.Join(c.root, "files"))
	if spec.Direction == "download" {
		r, err := store.Begin(c.profile.ClientID, spec)
		if err != nil {
			return nil, err
		}
		record.Verified = r.Verified
	}
	return &runner{c, store, journal, record, file, options}, nil
}

func (r *runner) result() Result {
	m := r.record
	return resultOf(m)
}

func resultOf(s session) Result {
	return Result{
		Spec: s.Spec, Verified: s.Verified, Digest: s.Digest,
		Attempts: s.Attempt, Method: s.Method, Completed: s.Completed,
	}
}

// Progress returns the last saved checkpoint for a client transfer.
func (c *Client) Progress(experiment, id string) (Result, error) {
	if !disk.ValidLabel(experiment) || !disk.ValidLabel(id) {
		return Result{}, errors.New("choose valid experiment and transfer labels")
	}
	var saved session
	path := filepath.Join(c.root, "sessions", c.profile.ClientID, experiment, id, "session.json")
	if err := disk.ReadJSON(path, &saved); err != nil {
		return Result{}, err
	}
	if saved.Spec.Direction == "download" {
		store := NewStore(filepath.Join(c.root, "files"))
		if record, err := store.Read(c.profile.ClientID, experiment, id); err == nil {
			saved.Verified = record.Verified
		} else if !errors.Is(err, os.ErrNotExist) {
			return Result{}, err
		}
	}
	return resultOf(saved), nil
}

func (r *runner) run(ctx context.Context) error {
	index := 0
	for i, path := range r.options.Paths {
		if path == r.record.Method {
			index = i
			break
		}
	}
	failures := 0
	cause := "initial"
	if r.record.Attempt != 0 {
		cause = "restart"
	}
	for ctx.Err() == nil {
		if r.record.Attempt >= 1000000 {
			return errors.New("attempt limit reached")
		}
		r.record.Attempt++
		r.record.Method = r.options.Paths[index]
		if err := disk.WriteJSON(r.file, r.record); err != nil {
			return err
		}
		if err := r.emit("attempt", cause); err != nil {
			return err
		}
		position := r.record.Verified
		err := r.attempt(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		category := errorCategory(err)
		if eventErr := r.emit("error", category); eventErr != nil {
			return errors.Join(err, eventErr)
		}
		var fault pathError
		if !errors.As(err, &fault) || !fault.retryable {
			return err
		}
		cause = "retry"
		index = (index + 1) % len(r.options.Paths)
		if r.record.Verified != position {
			failures = 0
		}
		failures++
		if failures >= len(r.options.Paths) {
			if err := pause(ctx, r.options.Retry); err != nil {
				return err
			}
			failures = 0
		}
	}
	return ctx.Err()
}

func (r *runner) attempt(ctx context.Context) error {
	spec := r.record.Spec
	p := r.client.paths[r.record.Method]
	options, n := r.options, r.record.Attempt
	data, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	record, err := p.record(ctx, options.RequestLimit, http.MethodPost, "/v1/transfer", n, data, spec)
	if err != nil {
		return err
	}
	if spec.Direction == "upload" {
		// The receiver's durable cursor may be one block ahead after a lost reply.
		if record.Verified < r.record.Verified || record.Verified > r.record.Verified+ChunkSize {
			return ErrIntegrity
		}
		r.record.Verified = record.Verified
	}
	for r.record.Verified < spec.Size {
		if err := r.chunk(ctx, p); err != nil {
			return err
		}
		if options.Pace > 0 && r.record.Verified < spec.Size {
			if err := pause(ctx, options.Pace); err != nil {
				return err
			}
		}
	}
	return r.finish(ctx, p)
}

func (r *runner) route(action string) string {
	return "/v1/transfer/" + r.record.Spec.Experiment + "/" + r.record.Spec.ID + "/" + action
}

func (r *runner) chunk(ctx context.Context, p *labPath) error {
	spec, n, offset := r.record.Spec, r.record.Attempt, r.record.Verified
	route := r.route("chunk") + "?offset=" + strconv.FormatInt(offset, 10)
	var rcv Record
	var err error
	kind := "confirmed"
	if spec.Direction == "upload" {
		var upload []byte
		upload, err = spec.Fixture(offset, nil)
		if err != nil {
			return err
		}
		rcv, err = p.record(ctx, r.options.RequestLimit, http.MethodPut, route, n, upload, spec)
		if err == nil && rcv.Verified != offset+int64(len(upload)) {
			return ErrIntegrity
		}
		kind = "acknowledged"
	} else {
		var data []byte
		data, err = p.request(ctx, r.options.RequestLimit, http.MethodGet, route, n, nil, ChunkSize)
		if err == nil {
			rcv, _, err = r.store.WriteChunk(r.client.profile.ClientID, spec.Experiment, spec.ID, offset, data)
		}
	}
	if err != nil {
		return err
	}
	r.record.Verified = rcv.Verified
	if kind == "acknowledged" {
		if err := disk.WriteJSON(r.file, r.record); err != nil {
			return err
		}
	}
	return r.emit(kind, "")
}

func (r *runner) finish(ctx context.Context, p *labPath) error {
	spec, client := r.record.Spec, r.client.profile.ClientID
	var digest string
	var data []byte
	if spec.Direction == "download" {
		record, _, err := r.store.Verify(client, spec.Experiment, spec.ID)
		if err != nil {
			return err
		}
		digest = record.Digest
		data, err = json.Marshal(map[string]string{"digest": digest})
		if err != nil {
			return err
		}
	} else {
		var err error
		digest, err = spec.Digest()
		if err != nil {
			return err
		}
	}
	remote, err := p.record(ctx, 30*time.Second, http.MethodPost, r.route("verify"), r.record.Attempt, data, spec)
	if err != nil {
		return err
	}
	if !remote.Completed || remote.Digest != digest {
		return ErrIntegrity
	}
	r.record.Digest, r.record.Completed = digest, true
	if err := r.emit("finished", "ok"); err != nil {
		return err
	}
	return disk.WriteJSON(r.file, r.record)
}

func pause(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *runner) emit(kind, category string) error {
	s := r.record.Spec
	return r.journal.Emit(evidence.Event{
		Experiment: s.Experiment, Client: r.client.profile.ClientID, Transfer: s.ID,
		Attempt: r.record.Attempt, Method: r.record.Method, Direction: s.Direction,
		Condition: s.Condition, Kind: kind, Category: category, Verified: r.record.Verified,
	})
}

func errorCategory(err error) string {
	var fault pathError
	if errors.As(err, &fault) {
		return fault.category
	}
	if errors.Is(err, ErrIntegrity) {
		return "integrity"
	}
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrOffset) {
		return "conflict"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "cancelled"
	}
	return "storage"
}

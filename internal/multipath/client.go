package multipath

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/methodtest"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/protocol/group"
	M "github.com/sagernet/sing/common/metadata"
)

const challengeSize = 4096
const packetSize = 96

type Client struct {
	p      Profile
	box    *box.Box
	cancel context.CancelFunc
	live   *liveStats
}

func open(ctx context.Context, p Profile, in obj) (*Client, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	sub, cancel := context.WithCancel(ctx)
	live, _ := ctx.Value(observerKey{}).(*liveStats)
	for _, r := range p.Routes {
		if r.ID == "bale" {
			link := bale.New(sub, p.Label, r.Secret, p.Trust(), nil)
			if in["type"] == "tun" {
				link.Prepare(sub)
			} else if in == nil {
				link.Start()
			}
			sub = context.WithValue(sub, baleKey{}, link)
		}
	}
	b, e := startBox(sub, p.clientOptions(in), nil)
	if e != nil {
		cancel()
		return nil, e
	}
	return &Client{p: p, box: b, cancel: cancel, live: live}, nil
}

func (c *Client) Close() error { c.cancel(); return c.box.Close() }

func (c *Client) dialCheck(ctx context.Context, id, network string) (net.Conn, error) {
	ob, ok := c.box.Outbound().Outbound(id)
	if !ok {
		return nil, errors.New("unregistered outbound")
	}
	dest := M.ParseSocksaddr(probeAddr(id))
	var conn net.Conn
	var err error
	for {
		conn, err = ob.DialContext(ctx, network, dest)
		if err == nil {
			return conn, nil
		}
		if id != "openconnect" && !strings.HasPrefix(id, "openvpn-") {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
}

func (c *Client) check(ctx context.Context, id, network string) error {
	conn, err := c.dialCheck(ctx, id, network)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if end, ok := ctx.Deadline(); ok {
		conn.SetDeadline(end)
	}
	var stream net.Conn = conn
	size := packetSize
	if network == "tcp" {
		stream = tls.Client(conn, c.p.Trust())
		size = challengeSize
	}
	nonce := make([]byte, size)
	rand.Read(nonce)
	if n, err := stream.Write(nonce); err != nil {
		return err
	} else if n != size {
		return io.ErrShortWrite
	}
	out := make([]byte, size)
	if network == "udp" {
		// Datagram adapters may read the entire encrypted frame into the
		// caller's buffer before removing their own framing.
		buf := make([]byte, 4096)
		n, err := stream.Read(buf)
		if err != nil {
			return err
		}
		out = buf[:n]
	} else if _, err := io.ReadFull(stream, out); err != nil {
		return err
	}
	if !bytes.Equal(nonce, out) {
		return errors.New("challenge mismatch")
	}
	return nil
}

// TestAll executes every configured entry directly, without using the
// selector. A working backup must never conceal a failure of the named path.
func TestAll(ctx context.Context, p Profile) (methodtest.Report, error) {
	report := methodtest.NewReport()
	p = p.WithMeeting(ctx, "client")
	if err := p.Validate(); err != nil {
		return report, err
	}
	if ctx.Err() != nil {
		for _, r := range p.Paths() {
			report.Add(methodtest.Result{Method: r.ID, Outcome: "skipped", Detail: "Canceled."})
		}
		return report, nil
	}
	c, err := open(ctx, p, nil)
	if err == nil {
		defer c.Close()
	}
	hasProxy := p.LocalSOCKS && proxyAvailable()
	for _, r := range p.Paths() {
		if strings.HasPrefix(r.ID, socksPrefix) && !hasProxy {
			report.Add(methodtest.Result{Method: r.ID, Outcome: "skipped", Detail: "Local SOCKS5 companion unavailable."})
			continue
		}
		if ctx.Err() != nil {
			report.Add(methodtest.Result{Method: r.ID, Outcome: "skipped", Detail: "Canceled."})
			continue
		}
		if r.ID == "bale" {
			if e := bale.Status(ctx, p.Label, "client"); e != nil {
				report.Add(methodtest.Result{Method: r.ID, Outcome: "skipped", Detail: e.Error()})
				continue
			}
		}
		start := time.Now()
		// If one engine fails at startup, isolate each route and continue.
		// Profile-level validation still applies to the whole document.
		probe := c
		if probe == nil {
			one := p
			base := r
			base.ID = baseID(r.ID)
			one.Routes = []Route{base}
			if !strings.HasPrefix(r.ID, echPrefix) {
				one.ECH = ""
			}
			one.LocalSOCKS = strings.HasPrefix(r.ID, socksPrefix)
			probe, err = open(ctx, one, nil)
			if err != nil {
				report.Add(methodtest.Result{Method: r.ID, Outcome: "failed", Detail: "The protocol engine could not start.", Millis: time.Since(start).Milliseconds()})
				continue
			}
		}
		result := methodtest.Result{Method: r.ID, Outcome: "passed"}
		spec, _ := find(r.ID)
		var details []string
		for _, n := range spec.networks() {
			began := time.Now()
			sub, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := probe.check(sub, r.ID, n)
			status := "verified"
			if err != nil {
				result.Outcome = "failed"
				status = "no verified reply"
				if code := bale.Code(err); code != "" {
					status = code
				}
				if sub.Err() != nil && bale.Code(err) == "" {
					status = "timeout"
				}
				var cert *tls.CertificateVerificationError
				if errors.As(err, &cert) {
					status = "certificate verification failed"
				}
			}
			cancel()
			result.Payloads = append(result.Payloads, methodtest.Payload{
				Network: n, Outcome: strings.ReplaceAll(status, " ", "-"), Millis: time.Since(began).Milliseconds(),
			})
			details = append(details, strings.ToUpper(n)+" "+status)
		}
		if c == nil {
			probe.Close()
		}
		result.Detail = strings.Join(details, ", ")
		result.Millis = time.Since(start).Milliseconds()
		report.Add(result)
	}
	return report, nil
}

// Selection changes independently for streams and packets. An outage never
// switches to a direct connection.
type Selection struct {
	TCP string `json:"tcp"`
	UDP string `json:"udp"`
}

func (s Selection) String() string { return fmt.Sprintf("TCP %s · UDP %s", s.TCP, s.UDP) }

func (c *Client) selectRoute(name, id string) error {
	ob, ok := c.box.Outbound().Outbound(name)
	selector, valid := ob.(*group.Selector)
	if !ok || !valid || !selector.SelectOutbound(id) {
		return errors.New("could not select verified method")
	}
	return nil
}

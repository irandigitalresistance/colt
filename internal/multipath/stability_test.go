//go:build with_gvisor

package multipath

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/meettest"
)

// Reproduce a gateway closing an established stream after the first reply.
// The next authenticated sample must be on a new session. Also check the
// pre-watch verifier, where closure after a reply is the expected behavior.
func TestWatchDisconnectAndLegacy(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", addr, addr, 49410, []string{"https-connect"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair([]byte(cfg.Certificate), []byte(cfg.Key))
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		var count atomic.Int32
		go accept(ctx, ln, func(c net.Conn) {
			if count.Add(1) > 1 && !legacy {
				serveVerifier(c)
				return
			}
			data := make([]byte, challengeSize)
			if _, err := io.ReadFull(c, data); err != nil {
				return
			}
			if !legacy {
				copy(data, watchAck)
			}
			c.Write(data)
		})
		engine, err := startBox(ctx, cfg.serverOptions(ln.Addr().(*net.TCPAddr).Port), newMetrics(cfg.Profile))
		if err != nil {
			ln.Close()
			cancel()
			t.Fatal(err)
		}
		var rows []Sample
		err = watch(ctx, p, 1200*time.Millisecond, 200*time.Millisecond, func(s Sample) { rows = append(rows, s) })
		engine.Close()
		ln.Close()
		cancel()
		if err != nil || len(rows) < 3 || rows[0].Result != "ok" || rows[2].Result != "ok" || rows[2].Session < 2 {
			t.Fatal(err, rows)
		}
		if legacy {
			for _, r := range rows {
				if r.Reused || r.Mode != "single-echo" || r.Result != "ok" {
					t.Fatal(rows)
				}
			}
		} else if rows[1].Result == "ok" || !rows[1].Reused || rows[2].Reused || rows[2].Mode != "stream" {
			t.Fatal(rows)
		}
	}
}

// An explicit soak run also exercises the real ten-minute clock.
func TestStabilityAllConfigured(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	addr := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", addr, addr, 49110, integrationIDs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, sc := meettest.Pair(t, "sample")
	srv, err := Listen(sc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	duration, interval := 4*time.Second, time.Second
	var log *json.Encoder
	if path := os.Getenv("COLT_SOAK_RESULTS"); path != "" {
		duration, interval = 10*time.Minute, watchInterval
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		log = json.NewEncoder(f)
	}
	runs := map[string][]Sample{}
	err = watch(cc, p, duration, interval, func(s Sample) {
		if log != nil {
			log.Encode(s)
		}
		k := s.Method + "/" + s.Protocol
		runs[k] = append(runs[k], s)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range integrationIDs() {
		m, _ := find(id)
		for _, n := range m.networks() {
			key := m.ID + "/" + n
			rows := runs[key]
			if len(rows) < 2 {
				t.Errorf("%s missing samples", key)
				continue
			}
			good, reused := 0, 0
			for _, s := range rows {
				if s.Result == "ok" {
					good++
					if s.Reused {
						reused++
					}
				}
			}
			if good < 2 || reused == 0 {
				t.Errorf("%s verified %d/%d, reused %d. First %+v", key, good, len(rows), reused, rows[0])
			}
		}
	}
	t.Log("tested", len(p.Routes), "methods and", len(runs), "streams or packet associations")
}

func TestWatchCancel(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	p, cfg, e := Issue("sample", addr, addr, 48980, []string{"https-connect"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	srv, e := Listen(t.Context(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	if err := Watch(ctx, p, 10*time.Minute, func(s Sample) { n++; cancel() }); n != 1 || err != context.Canceled {
		t.Fatal(n, err)
	}
}

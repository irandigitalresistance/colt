//go:build with_gvisor && with_quic

package multipath

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func enhancedFixture(t *testing.T, ids []string, port int) (Profile, Profile, ServerConfig) {
	t.Helper()
	ip := netip.MustParseAddr("127.0.0.1")
	p, c, err := Issue("sample", ip, ip, port, ids, nil)
	if err != nil {
		t.Fatal(err)
	}
	public, err := c.EnableECH()
	if err != nil {
		t.Fatal(err)
	}
	enriched, err := p.Enhance(public, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(enriched)
	if bytes.Contains(raw, []byte(c.ECHKey)) || bytes.Contains(raw, []byte("ECH KEYS")) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
		t.Fatal("private key in client profile")
	}
	parsed, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return p, parsed, c
}

func TestECHPaths(t *testing.T) {
	old, p, c := enhancedFixture(t, IDs()[:34], 52700)
	server, err := Listen(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	for _, profile := range []Profile{old, p} {
		client, err := open(t.Context(), profile, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range profile.Paths() {
			if strings.HasPrefix(r.ID, echPrefix) != (profile.ECH != "") {
				continue
			}
			t.Run(r.ID, func(t *testing.T) {
				s, _ := find(r.ID)
				for _, n := range s.networks() {
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					err := client.check(ctx, r.ID, n)
					cancel()
					if err != nil {
						t.Errorf("%s %v", n, err)
					}
				}
			})
		}
		client.Close()
	}
}

func TestECHRejectUnrelatedKey(t *testing.T) {
	_, p, s := enhancedFixture(t, []string{"https-connect"}, 52758)
	_, other, different := enhancedFixture(t, []string{"https-connect"}, 52759)
	mismatch, _ := different.EnableECH()
	if _, err := p.Enhance(mismatch, false); err == nil {
		t.Fatal("accepted different enrollment")
	}
	srv, err := Listen(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	p.ECH = other.ECH
	r, err := TestAll(t.Context(), p)
	if err != nil || r.Passed != 1 || r.Failed != 1 || r.Results[1].Outcome != "failed" {
		t.Fatalf("expected ordinary TLS only, got %v %v", r, err)
	}
}

// Use a loopback-only SOCKS fixture. Count accepted handshakes so a
// successful ordinary TLS connection cannot conceal a broken detour.
func TestLocalCompanionPaths(t *testing.T) {
	_, p, c := enhancedFixture(t, IDs()[:34], 52900)
	p.LocalSOCKS = true
	ln, err := net.Listen("tcp4", localProxy)
	if err != nil {
		t.Skip("reserved loopback proxy port already occupied")
	}
	defer ln.Close()
	srv, err := Listen(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	var calls atomic.Int32
	go accept(t.Context(), ln, func(conn net.Conn) {
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		var req [10]byte
		if _, e := io.ReadFull(conn, req[:2]); e != nil || req[0] != 5 {
			return
		}
		if _, e := io.CopyN(io.Discard, conn, int64(req[1])); e != nil {
			return
		}
		conn.Write([]byte{5, 0})
		if _, e := io.ReadFull(conn, req[:]); e != nil || req[1] != 1 || req[3] != 1 || !bytes.Equal(req[4:8], []byte{127, 0, 0, 1}) {
			return
		}
		port := int(req[8])<<8 | int(req[9])
		if port < 52900 || port >= 52934 {
			return
		}
		remote, e := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if e != nil {
			return
		}
		defer remote.Close()
		calls.Add(1)
		conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
		go func() { io.Copy(remote, conn); remote.Close() }()
		io.Copy(conn, remote)
	})
	cl, err := open(t.Context(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	count := 0
	for _, r := range p.Paths() {
		if !strings.HasPrefix(r.ID, socksPrefix) {
			continue
		}
		count++
		t.Run(r.ID, func(t *testing.T) {
			n := calls.Load()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			if err := cl.check(ctx, r.ID, "tcp"); err != nil {
				t.Fatal(err)
			}
			if calls.Load() == n {
				t.Fatal("missing SOCKS handshake")
			}
		})
	}
	if count == 0 {
		t.Fatal("no local paths")
	}
	ln.Close()
	sub := p
	sub.Routes = []Route{p.Routes[8]}
	res, e := TestAll(t.Context(), sub)
	if e != nil || res.Skipped != 1 || res.Passed != 2 || res.Failed != 0 {
		t.Fatalf("missing companion: %+v, %v", res, e)
	}
}

func TestNoECHSilentFallback(t *testing.T) {
	_, p, c := enhancedFixture(t, IDs()[:34], 53012)
	c.ECHKey = ""
	c.ECH = ""
	srv, e := Listen(t.Context(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	cl, e := open(t.Context(), p, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cl.Close()
	for _, r := range p.Paths() {
		if !strings.HasPrefix(r.ID, echPrefix) {
			continue
		}
		t.Run(r.ID, func(t *testing.T) {
			spec, _ := find(r.ID)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if cl.check(ctx, r.ID, spec.networks()[0]) == nil {
				t.Fatal("claimed ECH against legacy server")
			}
		})
	}
}

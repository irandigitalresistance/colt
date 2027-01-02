//go:build with_gvisor && with_quic

package multipath

import (
	"context"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

// Verify both the limit and that a slow candidate cannot delay a verified one.
func TestRacePathsBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var started, active atomic.Int32
	gate := make(chan struct{})
	got := racePaths(ctx, []string{"slow1", "slow2", "slow3", "fail", "winner", "late"}, func(ctx context.Context, id string) bool {
		if active.Add(1) > 4 {
			t.Error("too many simultaneous handshakes")
		}
		defer active.Add(-1)
		if started.Add(1) == 4 {
			close(gate)
		}
		select {
		case <-ctx.Done():
			return false
		case <-gate:
		}
		switch id {
		case "fail":
			return false
		case "winner":
			return true
		default:
			<-ctx.Done()
			return false
		}
	})
	if got != "winner" || active.Load() != 0 || started.Load() != 5 {
		t.Fatalf("selection %s, started %d, active %d", got, started.Load(), active.Load())
	}
	cancel()
	if got := racePaths(ctx, []string{"canceled"}, func(context.Context, string) bool { t.Error("started after cancellation"); return true }); got != "offline" {
		t.Fatal(got)
	}
}

// Drop each listener independently, then restore the first without restarting
// the client. A successful result requires an authenticated payload exchange.
func TestMonitorRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ip := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", ip, ip, 52963, []string{"https-connect", "ssh"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := func(i int) *Server {
		part := cfg
		part.Routes = cfg.Routes[i : i+1]
		srv, err := Listen(ctx, part)
		if err != nil {
			t.Fatal(err)
		}
		return srv
	}
	c, err := open(ctx, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	m := pathMonitor{client: c, network: "tcp"}
	defer m.active.close()
	current := "offline"
	expect := func(want string) {
		t.Helper()
		before := time.Now()
		current = m.next(ctx, current)
		if current != want {
			t.Fatalf("wanted %s, got %s", want, current)
		}
		elapsed := time.Since(before)
		if elapsed > 2*time.Second {
			t.Errorf("%s took %v on loopback", want, elapsed)
		}
		t.Logf("%s after %s", current, elapsed)
	}
	for range 5 {
		tls := start(0)
		expect("https-connect")
		ssh := start(1)
		for range 6 {
			expect("https-connect")
		}
		tls.Close()
		expect("ssh")
		ssh.Close()
		expect("offline")
	}
}

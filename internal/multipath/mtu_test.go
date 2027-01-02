//go:build with_gvisor && with_quic

package multipath

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

// Simulate an IPv4 path where encapsulated datagrams larger than the
// underlying link disappear. A small UDP echo alone would miss this.
func TestOpenVPNUDPReducedMTU(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	ip := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", ip, ip, 52966, []string{"openvpn-udp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Routes = append([]Route(nil), cfg.Routes...)
	server, err := Listen(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	relay, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	target := netip.AddrPortFrom(ip, cfg.Routes[0].Port)
	p.Routes[0].Port = relay.LocalAddr().(*net.UDPAddr).AddrPort().Port()
	var oversized atomic.Int32
	go func() {
		buf := make([]byte, 65536)
		var peer netip.AddrPort
		for {
			n, from, err := relay.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if n > 1372 {
				oversized.Add(1)
				continue
			}
			dest := target
			if from == target {
				dest = peer
			} else {
				peer = from
			}
			if dest.IsValid() {
				_, _ = relay.WriteToUDPAddrPort(buf[:n], dest)
			}
		}
	}()
	report, err := TestAll(ctx, p)
	if err != nil || report.Passed != 1 || oversized.Load() != 0 {
		t.Fatalf("oversized=%d, report=%v, error=%v", oversized.Load(), report, err)
	}
}

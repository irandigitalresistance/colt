//go:build linux && with_gvisor

package multipath

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/meettest"
	M "github.com/sagernet/sing/common/metadata"
)

// Only in a disposable, offline container with its own network namespace.
func requireNamespace(t *testing.T) {
	if os.Getenv("COLT_ISOLATED_TUN") != "1" {
		t.Skip("requires disposable Linux test namespace")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal("requires Docker")
	}
}

func TestIsolatedTUN(t *testing.T) {
	requireNamespace(t)
	p, _, e := Issue("sample", netip.MustParseAddr("10.221.9.5"), netip.MustParseAddr("10.221.9.6"), 48800, []string{"https-connect"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	c, e := open(t.Context(), p, tunOptions(p))
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
}

// Exercise the real destination policy with an independent server. These
// packets never use the reserved verifier address or the echo overrides.
func TestIsolatedTraffic(t *testing.T) {
	requireNamespace(t)
	ip := netip.MustParseAddr("10.221.9.4")
	target := M.Socksaddr{Addr: ip, Port: 18787}
	raw := target.String()
	listener, e := net.Listen("tcp4", raw)
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	go accept(t.Context(), listener, func(c net.Conn) { io.CopyN(c, c, 1031) })
	udp, e := net.ListenPacket("udp4", raw)
	if e != nil {
		t.Fatal(e)
	}
	defer udp.Close()
	go func() {
		b := make([]byte, 4096)
		for {
			n, addr, e := udp.ReadFrom(b)
			if e != nil {
				return
			}
			udp.WriteTo(b[:n], addr)
		}
	}()
	p, s, e := Issue("sample", ip, ip, 48040, integrationIDs(), []netip.Prefix{netip.PrefixFrom(ip, 32)})
	if e != nil {
		t.Fatal(e)
	}
	cc, sc := meettest.Pair(t, "sample")
	server, e := Listen(sc, s)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	c, e := open(cc, p, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	for _, id := range integrationIDs() {
		item, _ := find(id)
		for _, network := range item.networks() {
			t.Run(item.ID+"-"+network, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				out, ok := c.box.Outbound().Outbound(item.ID)
				if !ok {
					t.Fatal("outbound missing")
				}
				b := make([]byte, 1031)
				rand.Read(b)
				back := make([]byte, 4096)
				deadline, _ := ctx.Deadline()
				if network == "udp" {
					packet, e := out.ListenPacket(ctx, target)
					if e != nil {
						t.Fatal(e)
					}
					defer packet.Close()
					context.AfterFunc(ctx, func() { packet.Close() })
					packet.SetDeadline(deadline)
					if _, e = packet.WriteTo(b, target.UDPAddr()); e != nil {
						t.Fatal(e)
					}
					n, _, e := packet.ReadFrom(back)
					if e != nil {
						t.Fatal(e)
					}
					back = back[:n]
				} else {
					stream, e := out.DialContext(ctx, network, target)
					if e != nil {
						t.Fatal(e)
					}
					defer stream.Close()
					context.AfterFunc(ctx, func() { stream.Close() })
					stream.SetDeadline(deadline)
					if _, e = stream.Write(b); e != nil {
						t.Fatal(e)
					}
					back = back[:len(b)]
					if _, e = io.ReadFull(stream, back); e != nil {
						t.Fatal(e)
					}
				}
				if !bytes.Equal(b, back) {
					t.Fatal("independent payload mismatch")
				}
			})
		}
	}
}

package multipath

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/meettest"
	M "github.com/sagernet/sing/common/metadata"
)

func TestBaleRoom(t *testing.T) {
	if !meettest.Enabled() {
		t.Skip("set COLT_LIVEKIT_TEST_PORT for a loopback LiveKit dev server")
	}
	addr := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", addr, addr, 49420, []string{"bale", "shadowsocks"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, sc := meettest.Pair(t, "sample")
	// Interrupt the meeting without touching the independent standby.
	backup := cfg
	backup.Routes = backup.Routes[1:]
	other, err := Listen(sc, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if other != nil {
			other.Close()
		}
	}()
	cfg.Routes = cfg.Routes[:1]
	cfg.Allow = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	server, err := Listen(sc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if server != nil {
			server.Close()
		}
	}()
	c, err := open(cc, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, network := range []string{"tcp", "udp"} {
		sub, end := context.WithTimeout(cc, 8*time.Second)
		err = c.check(sub, "bale", network)
		end()
		if err != nil {
			t.Fatalf("%s %v %+v", network, err, server.Stats())
		}
	}
	out, _ := c.box.Outbound().Outbound("bale")
	ctx, cancel := context.WithTimeout(cc, 5*time.Second)
	defer cancel()
	if bad, err := out.DialContext(ctx, "tcp", M.ParseSocksaddr("192.0.2.1:80")); err == nil {
		bad.Close()
		t.Fatal("allowed unauthorized destination")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		sock, e := ln.Accept()
		if e == nil {
			defer sock.Close()
			io.Copy(sock, sock)
		}
	}()
	conn, err := out.DialContext(ctx, "tcp", M.ParseSocksaddr(ln.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	defer conn.Close()
	challenge := make([]byte, 128<<10)
	rand.Read(challenge)
	back := make([]byte, len(challenge))
	if _, err = conn.Write(challenge); err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(conn, back); err != nil || !bytes.Equal(challenge, back) {
		t.Fatal("stream corruption", err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 65535)
		for {
			n, a, e := udp.ReadFrom(buf)
			if e != nil {
				return
			}
			udp.WriteTo(buf[:n], a)
		}
	}()
	dest := M.ParseSocksaddr(udp.LocalAddr().String())
	packet, err := out.ListenPacket(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	packet.SetDeadline(time.Now().Add(3 * time.Second))
	for _, sz := range []int{1024, 8192, 5} {
		if _, e := packet.WriteTo(challenge[:sz], dest.UDPAddr()); e != nil {
			t.Fatal(e)
		}
		if n, _, e := packet.ReadFrom(back); e != nil || n != sz || !bytes.Equal(challenge[:sz], back[:sz]) {
			t.Fatal("datagram corruption", n, e)
		}
	}
	for _, n := range []string{"tcp", "udp"} {
		if selected := c.healthy(cc, n, "bale"); selected != "bale" {
			t.Fatal("unexpected active selection", selected)
		}
	}
	rows := server.Stats()
	if len(rows) != 1 || rows[0].Meeting != "authenticated" || rows[0].StreamChecks < 2 || rows[0].PacketChecks < 2 || rows[0].Packets != 1 || rows[0].Streams != 1 {
		t.Fatal(rows)
	}
	begin := time.Now()
	server.Close()
	server = nil
	for _, n := range []string{"tcp", "udp"} {
		if selected := c.healthy(cc, n, "bale"); selected != "shadowsocks" {
			t.Fatal("no verified fallback", n, selected)
		}
	}
	t.Log("verified fallback for both networks", time.Since(begin))
	if time.Since(begin) >= 2*time.Second {
		t.Fatal("recovery exceeded 2s")
	}
	other.Close()
	other = nil
	for _, n := range []string{"tcp", "udp"} {
		if selected := c.healthy(cc, n, "shadowsocks"); selected != "offline" {
			t.Fatal("expected fail-closed", selected)
		}
	}
}

// Regular tests retain the complete original 34-method matrix. The optional
// integration run adds both real Meet paths using the local dev server.
func integrationIDs() []string {
	ids := IDs()
	if !meettest.Enabled() {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == "bale" })
	}
	return ids
}

func TestBaleUnpaired(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("sample", addr, addr, 49424, []string{"bale", "shadowsocks"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := Listen(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	for _, ctx := range []context.Context{t.Context(), bale.WithGrant(t.Context(), []byte("wtc1:must_not_be_exposed"))} {
		report, err := TestAll(ctx, p)
		if err != nil || report.Skipped != 1 || report.Passed != 1 || report.Failed != 0 || report.Results[0].Method != "bale" {
			t.Fatal(report, err)
		}
		b, _ := json.Marshal(report)
		if bytes.Contains(b, []byte("must_not_be_exposed")) || bytes.Contains(b, []byte(p.Routes[0].Secret)) {
			t.Fatal("grant or profile in report")
		}
	}
}

func TestBaleLegacyPairing(t *testing.T) {
	ip := netip.MustParseAddr("127.0.0.1")
	p, cfg, err := Issue("old", ip, ip, 48220, IDs()[:34], nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p)
	plain, err := Parse(raw)
	if err != nil || len(plain.WithMeeting(t.Context(), "client").Routes) != 34 {
		t.Fatal("old profile changed", err)
	}
	ctx := bale.WithGrant(t.Context(), []byte("expired"))
	op, os := plain.WithMeeting(ctx, "client"), cfg.Profile.WithMeeting(ctx, "server")
	if len(op.Routes) != 35 || len(os.Routes) != 35 || op.Validate() != nil || os.Validate() != nil || op.Routes[34] != os.Routes[34] || op.Routes[34].Secret == p.Routes[3].Secret {
		t.Fatal("inconsistent meeting credentials")
	}
	after, _ := json.Marshal(plain)
	if !bytes.Equal(raw, after) {
		t.Fatal("original profile was changed")
	}
}

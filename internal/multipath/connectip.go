package multipath

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	connectip "github.com/quic-go/connect-ip-go"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	stackdev "github.com/sagernet/sing-box/transport/openvpn"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"go4.org/netipx"
)

var ipClient = netip.MustParsePrefix("10.251.13.2/32")

// Each CONNECT-IP stream has its own in-memory IPv4 stack. The shared
// device implementation only converts packets to sockets. The wire protocol
// here is RFC 9484, with address assignment and explicit route advertisements.
type packetWriter interface{ WritePacket([]byte) ([]byte, error) }

func attachIP(ctx context.Context, conn packetWriter, local netip.Prefix, logger log.ContextLogger, handler tun.Handler) (stackdev.Device, error) {
	d, err := stackdev.NewDevice(stackdev.DeviceOptions{Context: ctx, Logger: logger, MTU: 1200,
		Handler: handler, UDPTimeout: 60 * time.Second, ICMPTimeout: 4 * time.Second,
		Configuration: stackdev.Configuration{Address: []netip.Prefix{local}}})
	if err != nil {
		return nil, err
	}
	d.SetPacketWriter(func(packets []*buf.Buffer) error {
		defer buf.ReleaseMulti(packets)
		for _, p := range packets {
			if _, err := conn.WritePacket(p.Bytes()); err != nil {
				return err
			}
		}
		return nil
	})
	if err = d.Start(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func readIP(c *connectip.Conn, d stackdev.Device) {
	b := make([]byte, 2048)
	for {
		n, e := c.ReadPacket(b)
		if e != nil {
			return
		}
		if n < 20 || b[0]>>4 != 4 {
			continue
		}
		if e = d.WriteInboundBuffers([]*buf.Buffer{buf.As(b[:n])}); e != nil {
			return
		}
	}
}

func (m *httpTunnel) ipFlow(ctx context.Context, c *connectip.Conn, n string, dest M.Socksaddr) (net.Conn, error) {
	success := false
	defer func() {
		if !success {
			c.Close()
		}
	}()
	assigned, e := c.ReceiveAddressAssignment(ctx)
	if e != nil {
		return nil, e
	}
	if len(assigned) != 1 || assigned[0].IPPrefix != ipClient {
		return nil, errors.New("unexpected CONNECT-IP address")
	}
	routes, e := c.Routes(ctx)
	if e != nil {
		return nil, e
	}
	allowed := false
	for _, r := range routes {
		if dest.Addr.Compare(r.StartIP) >= 0 && dest.Addr.Compare(r.EndIP) <= 0 {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("destination outside CONNECT-IP routes")
	}
	d, e := attachIP(m.ctx, c, ipClient, m.logger, nil)
	if e != nil {
		return nil, e
	}
	success = true
	finish := sync.OnceFunc(func() { c.Close(); d.Close() })
	go func() { defer finish(); readIP(c, d) }()
	stream, e := d.DialContext(ctx, n, dest)
	if e != nil {
		finish()
		return nil, e
	}
	return &ipConn{Conn: stream, finish: finish}, nil
}

func (s ServerConfig) serveIP(engine *box.Box, w http.ResponseWriter, r *http.Request) {
	req, e := connectip.ParseProxyRequest(r, ipTemplate)
	if e != nil || r.URL.Path != "/.well-known/masque/ip/" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var ranges netipx.IPSetBuilder
	ranges.Add(netip.MustParseAddr(probeIP))
	for _, a := range s.Allow {
		ranges.AddPrefix(a)
	}
	set, e := ranges.IPSet()
	if e != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var routes []connectip.IPRoute
	for _, block := range set.Ranges() {
		routes = append(routes, connectip.IPRoute{StartIP: block.From(), EndIP: block.To()})
	}
	c, e := (&connectip.Proxy{}).Proxy(w, req)
	if e != nil {
		return
	}
	defer c.Close()
	h := &ipHandler{engine.Router(), s, "connect-ip"}
	d, e := attachIP(r.Context(), c, netip.MustParsePrefix("10.251.13.1/32"), engine.LogFactory().Logger(), h)
	if e != nil {
		return
	}
	defer d.Close()
	if c.AssignAddresses([]netip.Prefix{ipClient}) != nil || c.AdvertiseRoute(routes) != nil {
		return
	}
	readIP(c, d)
}

// Apply the same destination policy before accepting a flow and again in
// the common router. This endpoint never forwards raw frames to the host.
type ipHandler struct {
	router adapter.Router
	server ServerConfig
	method string
}

func (h *ipHandler) JudgeFlow(proto uint8, src, dst netip.AddrPort, _ []byte) tun.FlowVerdict {
	_, allow := h.server.destination(h.method, dst, "")
	if !allow || !ipClient.Contains(src.Addr()) || (proto != 6 && proto != 17) {
		return tun.FlowVerdict{Action: tun.ActionDrop}
	}
	return tun.FlowVerdict{Action: tun.ActionFlow}
}
func (h *ipHandler) NewDNSPacket([]byte, M.Socksaddr, M.Socksaddr, N.PacketWriter) {}
func (h *ipHandler) meta(src, dst M.Socksaddr) adapter.InboundContext {
	return adapter.InboundContext{Inbound: h.method, InboundType: h.method, Source: src, Destination: dst}
}
func (h *ipHandler) NewConnectionEx(ctx context.Context, c net.Conn, src, dst M.Socksaddr, onClose N.CloseHandlerFunc) {
	h.router.RouteConnectionEx(ctx, c, h.meta(src, dst), onClose)
}
func (h *ipHandler) NewPacketConnectionEx(ctx context.Context, c N.PacketConn, src, dst M.Socksaddr, onClose N.CloseHandlerFunc) {
	h.router.RoutePacketConnectionEx(ctx, c, h.meta(src, dst), onClose)
}

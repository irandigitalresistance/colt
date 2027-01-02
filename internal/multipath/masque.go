package multipath

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/pem"
	"errors"
	boxtls "github.com/sagernet/sing-box/common/tls"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	connectip "github.com/quic-go/connect-ip-go"
	masque "github.com/quic-go/masque-go"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/yosida95/uritemplate/v3"
)

var (
	udpTemplate = uritemplate.MustNew("https://" + ServerName + "/.well-known/masque/udp/{target_host}/{target_port}/")
	ipTemplate  = uritemplate.MustNew("https://" + ServerName + "/.well-known/masque/ip/")
)

type httpTunnelOptions struct {
	ECH    string     `json:"ech_config,omitempty"`
	Detour string     `json:"detour,omitempty"`
	User   string     `json:"user,omitempty"`
	Server netip.Addr `json:"server"`
	Port   uint16     `json:"server_port"`
	Secret string     `json:"secret"`
	Cert   string     `json:"cert"`
}
type httpTunnel struct {
	outbound.Adapter
	ctx     context.Context
	logger  log.ContextLogger
	dialer  N.Dialer
	options httpTunnelOptions
}

func newHTTPTunnel(ctx context.Context, _ adapter.Router, l log.ContextLogger, tag string, opt httpTunnelOptions) (adapter.Outbound, error) {
	d, err := dialer.New(ctx, option.DialerOptions{Detour: opt.Detour}, false)
	if err != nil {
		return nil, err
	}
	spec, ok := find(tag)
	if !ok || (spec.Protocol != "masque" && spec.Protocol != "naive") {
		return nil, ErrProfile
	}
	return &httpTunnel{outbound.NewAdapter(spec.Protocol, tag, spec.networks(), nil), ctx, l, d, opt}, nil
}

// Use the engine's protected socket for the underlying QUIC connection even
// with Android VpnService or a desktop default route installed.
func (m *httpTunnel) dialQUIC(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
	dest := M.Socksaddr{Addr: m.options.Server, Port: m.options.Port}
	socket, err := m.dialer.ListenPacket(ctx, dest)
	if err != nil {
		return nil, err
	}
	q, err := quic.Dial(ctx, socket, dest.UDPAddr(), tc, qc)
	if err != nil {
		socket.Close()
		return nil, err
	}
	stop := context.AfterFunc(m.ctx, func() { q.CloseWithError(0, "") })
	context.AfterFunc(q.Context(), func() { stop(); socket.Close() })
	return q, nil
}

func (m *httpTunnel) DialContext(ctx context.Context, n string, dest M.Socksaddr) (net.Conn, error) {
	if !dest.Addr.Is4() || dest.Port == 0 {
		return nil, errors.New("IPv4 destination required")
	}
	tc := (Profile{Certificate: m.options.Cert}).Trust()
	if m.options.ECH != "" {
		block, _ := pem.Decode([]byte(m.options.ECH))
		if block == nil {
			return nil, ErrProfile
		}
		tc.MinVersion = tls.VersionTLS13
		tc.EncryptedClientHelloConfigList = block.Bytes
	}
	if m.Type() == "naive" {
		if n != "tcp" {
			return nil, errors.New("Naïve CONNECT requires a stream")
		}
		return m.dialNaive(ctx, tc, dest)
	}
	tc.NextProtos = []string{http3.NextProtoH3}
	auth := "Bearer " + m.options.Secret
	if baseID(m.Tag()) == "connect-udp" {
		if n != "udp" {
			return nil, errors.New("CONNECT-UDP requires a datagram")
		}
		req, e := masque.NewRequest(ctx, udpTemplate, dest.String())
		if e != nil {
			return nil, e
		}
		req.Header().Set("Authorization", auth)
		tr := &masque.Transport{TLSClientConfig: tc, DialAddr: m.dialQUIC}
		c, _, e := tr.Dial(req)
		if e != nil {
			return nil, e
		}
		return &udpFlow{c, dest.UDPAddr()}, nil
	}
	req, e := connectip.NewRequest(ctx, ipTemplate)
	if e != nil {
		return nil, e
	}
	req.Header().Set("Authorization", auth)
	tr := &connectip.Transport{TLSClientConfig: tc, DialAddr: m.dialQUIC}
	c, _, e := tr.Dial(req)
	if e != nil {
		return nil, e
	}
	return m.ipFlow(ctx, c, n, dest)
}

func (m *httpTunnel) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	c, err := m.DialContext(ctx, "udp", dest)
	if err != nil {
		return nil, err
	}
	return &fixedPacket{c}, nil
}

type udpFlow struct {
	*masque.Conn
	remote *net.UDPAddr
}

func (c *udpFlow) RemoteAddr() net.Addr        { return c.remote }
func (c *udpFlow) Read(b []byte) (int, error)  { n, _, err := c.ReadFrom(b); return n, err }
func (c *udpFlow) Write(b []byte) (int, error) { return c.WriteTo(b, c.remote) }

type fixedPacket struct{ net.Conn }

func (c *fixedPacket) ReadFrom(b []byte) (int, net.Addr, error) {
	n, e := c.Read(b)
	return n, c.RemoteAddr(), e
}
func (c *fixedPacket) WriteTo(b []byte, a net.Addr) (int, error) {
	if a == nil || a.String() != c.RemoteAddr().String() {
		return 0, errors.New("destination changed")
	}
	return c.Write(b)
}

type ipConn struct {
	net.Conn
	finish func()
	once   sync.Once
}

func (c *ipConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.finish)
	return err
}

func (s ServerConfig) listenMasque(ctx context.Context, r Route, pair tls.Certificate, probe string, engine *box.Box, stats metrics) error {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{Port: int(r.Port)})
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 64)
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+r.Secret)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.ID == "connect-ip" {
			s.serveIP(engine, w, req)
			return
		}
		target, e := masque.ParseProxyRequest(req, udpTemplate)
		if e != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		addr, e := netip.ParseAddrPort(target.Target)
		if e != nil || !addr.Addr().Is4() || addr.Port() == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		dest, allowed := s.destination(r.ID, addr, probe)
		if !allowed {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		target.Target = dest
		stats.record(r.ID, true, dest == probe)
		_ = (&masque.Proxy{}).Proxy(req.Context(), w, target)
	})
	tc := &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
	if s.ECHKey != "" {
		block, _ := pem.Decode([]byte(s.ECHKey))
		if block == nil {
			pc.Close()
			return ErrProfile
		}
		tc.EncryptedClientHelloKeys, err = boxtls.UnmarshalECHKeys(block.Bytes)
		if err != nil {
			pc.Close()
			return ErrProfile
		}
	}
	h := &http3.Server{TLSConfig: tc, EnableDatagrams: true,
		QUICConfig: &quic.Config{EnableDatagrams: true, HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 60 * time.Second},
		Handler:    handler, MaxHeaderBytes: 8192}
	context.AfterFunc(ctx, func() { pc.Close(); h.Close() })
	go func() { defer pc.Close(); _ = h.Serve(pc) }()
	return nil
}

func (s ServerConfig) destination(id string, a netip.AddrPort, probe string) (string, bool) {
	if a.Addr().String() == probeIP {
		return probe, a.String() == probeAddr(id)
	}
	for _, p := range s.Allow {
		if p.Contains(a.Addr()) {
			return a.String(), true
		}
	}
	return "", false
}

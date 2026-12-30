package multipath

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"

	"github.com/amnezia-vpn/amneziawg-go/conn"
	"github.com/amnezia-vpn/amneziawg-go/device"
	awgtun "github.com/amnezia-vpn/amneziawg-go/tun"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	stackdev "github.com/sagernet/sing-box/transport/openvpn"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

// Run the upstream implementation in its WireGuard-compatible mode. It is
// separately keyed and tested, but is not another wire protocol.
type awgOptions struct {
	Gateway netip.Addr `json:"gateway"`
	Route   Route      `json:"route"`
}
type awgClient struct {
	outbound.Adapter
	ctx     context.Context
	options awgOptions
	logger  log.ContextLogger
	stack   stackdev.Device
}

func newAWG(ctx context.Context, _ adapter.Router, l log.ContextLogger, tag string, opt awgOptions) (adapter.Outbound, error) {
	return &awgClient{Adapter: outbound.NewAdapter("amneziawg-go", tag, []string{"tcp", "udp"}, nil), ctx: ctx, options: opt, logger: l}, nil
}
func (a *awgClient) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	d, closeFn, e := startAWG(a.ctx, a.logger, a.options, nil)
	if e != nil {
		return e
	}
	a.stack = d
	scope.Add(closeFn)
	return nil
}
func (a *awgClient) DialContext(ctx context.Context, n string, d M.Socksaddr) (net.Conn, error) {
	return a.stack.DialContext(ctx, n, d)
}
func (a *awgClient) ListenPacket(ctx context.Context, d M.Socksaddr) (net.PacketConn, error) {
	return a.stack.ListenPacket(ctx, d)
}

func (s ServerConfig) listenAWG(ctx context.Context, r Route, engine *box.Box) error {
	_, closeFn, e := startAWG(ctx, engine.LogFactory().Logger(), awgOptions{Route: r}, &ipHandler{engine.Router(), s, r.ID})
	if e != nil {
		return e
	}
	context.AfterFunc(ctx, func() { closeFn() })
	return nil
}

func startAWG(ctx context.Context, l log.ContextLogger, o awgOptions, h tun.Handler) (stackdev.Device, func() error, error) {
	key := func(value string) string {
		b, _ := base64.StdEncoding.DecodeString(value)
		return hex.EncodeToString(b)
	}
	config := "private_key=" + key(o.Route.Secret) + "\n"
	local := ipClient
	if h != nil {
		local = netip.MustParsePrefix("10.251.13.1/32")
		config += fmt.Sprintf("listen_port=%d\n", o.Route.Port)
	}
	config += "public_key=" + key(o.Route.Peer) + "\n"
	if h == nil {
		config += fmt.Sprintf("endpoint=%s:%d\nallowed_ip=0.0.0.0/0\n", o.Gateway, o.Route.Port)
	} else {
		config += "allowed_ip=" + ipClient.String() + "\n"
	}
	t := &awgTUN{events: make(chan awgtun.Event), queue: make(chan []byte, 64), done: make(chan struct{})}
	stack, e := attachIP(ctx, t, local, l, h)
	if e != nil {
		return nil, nil, e
	}
	t.stack = stack
	bind := conn.NewStdNetBind()
	d := device.NewDevice(t, bind, device.NewLogger(device.LogLevelSilent, ""))
	closeFn := func() error { d.Close(); return stack.Close() }
	if d.IpcSet(config) != nil || d.Up() != nil {
		closeFn()
		return nil, nil, errors.New("cannot start AmneziaWG device")
	}
	if platform := service.FromContext[adapter.PlatformInterface](ctx); platform != nil && platform.UsePlatformAutoDetectInterfaceControl() {
		fds, ok := bind.(conn.PeekLookAtSocketFd)
		if !ok {
			closeFn()
			return nil, nil, errors.New("no socket protection available")
		}
		fd, e := fds.PeekLookAtSocketFd4()
		if e != nil || platform.AutoDetectInterfaceControl(fd) != nil {
			closeFn()
			return nil, nil, errors.New("could not protect AmneziaWG socket")
		}
	}
	return stack, closeFn, nil
}

type awgTUN struct {
	stack  stackdev.Device
	events chan awgtun.Event
	queue  chan []byte
	done   chan struct{}
	close  sync.Once
}

func (t *awgTUN) File() *os.File              { return nil }
func (t *awgTUN) Name() (string, error)       { return "colt-virtual", nil }
func (t *awgTUN) MTU() (int, error)           { return 1200, nil }
func (t *awgTUN) Events() <-chan awgtun.Event { return t.events }
func (t *awgTUN) BatchSize() int              { return 1 }
func (t *awgTUN) Close() error                { t.close.Do(func() { close(t.done); close(t.events) }); return nil }
func (t *awgTUN) Read(p [][]byte, sizes []int, off int) (int, error) {
	select {
	case <-t.done:
		return 0, os.ErrClosed
	case b := <-t.queue:
		sizes[0] = copy(p[0][off:], b)
		if sizes[0] != len(b) {
			return 0, io.ErrShortBuffer
		}
		return 1, nil
	}
}
func (t *awgTUN) Write(p [][]byte, off int) (int, error) {
	for i, b := range p {
		if e := t.stack.WriteInboundBuffers([]*buf.Buffer{buf.As(b[off:])}); e != nil {
			return i, e
		}
	}
	return len(p), nil
}
func (t *awgTUN) WritePacket(b []byte) ([]byte, error) {
	select {
	case <-t.done:
		return nil, os.ErrClosed
	case t.queue <- append([]byte(nil), b...):
		return nil, nil
	default:
		return nil, nil // bounded virtual device drops on congestion
	}
}

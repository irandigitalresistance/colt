package multipath

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/crypto/ssh"
)

type sshOptions struct {
	Detour   string     `json:"detour,omitempty"`
	User     string     `json:"user"`
	Password string     `json:"password"`
	Server   netip.Addr `json:"server"`
	Port     uint16     `json:"server_port"`
	HostKey  string     `json:"host_key"`
}

type sshOutbound struct {
	outbound.Adapter
	ctx     context.Context
	dialer  N.Dialer
	gateway M.Socksaddr
	config  *ssh.ClientConfig
}

func newSSH(ctx context.Context, _ adapter.Router, _ log.ContextLogger, tag string, opt sshOptions) (adapter.Outbound, error) {
	d, err := dialer.New(ctx, option.DialerOptions{Detour: opt.Detour}, false)
	if err != nil {
		return nil, err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(opt.HostKey))
	if err != nil {
		return nil, ErrProfile
	}
	cfg := &ssh.ClientConfig{
		User: opt.User, Auth: []ssh.AuthMethod{ssh.Password(opt.Password)},
		HostKeyCallback: ssh.FixedHostKey(key),
	}
	return &sshOutbound{outbound.NewAdapter("ssh", tag, []string{"tcp"}, nil), ctx, d,
		M.Socksaddr{Addr: opt.Server, Port: opt.Port}, cfg}, nil
}

// Each stream owns its session. A stalled channel on a previously established
// connection must never block the next health check. Closing the underlying
// socket interrupts both handshake and channel setup, even during packet loss.
func (s *sshOutbound) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	if network != "tcp" || !dest.Addr.Is4() || dest.Port == 0 {
		return nil, errors.New("SSH requires an IPv4 stream destination")
	}
	sub, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := s.dialer.DialContext(sub, "tcp", s.gateway)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(sub, func() { raw.Close() })
	release := context.AfterFunc(s.ctx, func() { raw.Close() })
	closeSession := sync.OnceFunc(func() { release(); raw.Close() })
	handshake, channels, requests, err := ssh.NewClientConn(raw, s.gateway.String(), s.config)
	if err != nil {
		closeSession()
		return nil, err
	}
	client := ssh.NewClient(handshake, channels, requests)
	stream, err := client.DialContext(sub, "tcp", dest.String())
	if err != nil || !stop() {
		closeSession()
		if err != nil {
			return nil, err
		}
		return nil, sub.Err()
	}
	return &sshStream{stream, closeSession}, nil
}

type sshStream struct {
	net.Conn
	closeSession func()
}

func (s *sshStream) Close() error {
	s.closeSession()
	return nil
}

func (*sshOutbound) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errors.New("SSH does not support datagrams")
}

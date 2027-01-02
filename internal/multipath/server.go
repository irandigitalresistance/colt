package multipath

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"golang.org/x/crypto/ssh"
)

type Server struct {
	cancel  context.CancelFunc
	engine  io.Closer
	metrics metrics
	meeting *bale.Link
}

func (s *Server) Close() error {
	s.cancel()
	return s.engine.Close()
}

// Listen runs authenticated methods and a loopback-only verifier. No test
// listener is exposed on the data network.
func Listen(parent context.Context, c ServerConfig) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c.Profile = c.Profile.WithMeeting(parent, "server")
	pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
	if err != nil {
		return nil, errors.New("invalid gateway certificate")
	}
	ctx, cancel := context.WithCancel(parent)
	ok := false
	defer func() {
		if !ok {
			cancel()
		}
	}()
	ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	udp, err := net.ListenPacket("udp4", address)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { udp.Close() })
	go accept(ctx, ln, serveVerifier)
	go func() {
		buf := make([]byte, 512)
		for {
			n, a, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			if n == packetSize {
				udp.WriteTo(buf[:n], a)
			}
		}
	}()
	stats := newMetrics(c.Profile)
	for _, r := range c.Routes {
		if r.ID == "ssh" {
			if err = c.listenSSH(ctx, r, address, stats); err != nil {
				return nil, err
			}
		}
	}
	engine, err := startBox(ctx, c.serverOptions(port), stats)
	if err != nil {
		return nil, err
	}
	for _, r := range c.Routes {
		if r.ID == "amneziawg-go" {
			if err = c.listenAWG(ctx, r, engine); err != nil {
				engine.Close()
				return nil, err
			}
		}
		if r.ID == "openconnect" {
			if err = c.listenCSTP(ctx, r, pair, engine); err != nil {
				engine.Close()
				return nil, err
			}
		}
		if r.ID == "connect-ip" || r.ID == "connect-udp" {
			if err = c.listenMasque(ctx, r, pair, address, engine, stats); err != nil {
				engine.Close()
				return nil, err
			}
		}
	}
	srv := &Server{cancel: cancel, engine: engine, metrics: stats}
	for _, r := range c.Routes {
		if r.ID == "bale" {
			srv.meeting = c.listenBale(ctx, r, pair, address, stats)
		}
	}
	ok = true
	return srv, nil
}

func accept(ctx context.Context, ln net.Listener, serve func(net.Conn)) {
	slots := make(chan struct{}, 64)
	for {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer c.Close()
			stop := context.AfterFunc(ctx, func() { c.Close() })
			defer stop()
			serve(c)
		}()
	}
}

// SSH accepts only direct-tcpip to the same explicitly allowed IP ranges as
// the other listeners. No shell, commands, reverse forwarding, or files.
func (s ServerConfig) listenSSH(ctx context.Context, r Route, probe string, stats metrics) error {
	signer, err := ssh.ParsePrivateKey([]byte(s.Key))
	if err != nil {
		return err
	}
	cfg := &ssh.ServerConfig{MaxAuthTries: 2, PasswordCallback: func(meta ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if meta.User() != s.Label || subtle.ConstantTimeCompare(pw, []byte(r.Secret)) != 1 {
			return nil, errors.New("access denied")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", r.Port))
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { ln.Close() })
	go accept(ctx, ln, func(raw net.Conn) {
		raw.SetDeadline(time.Now().Add(8 * time.Second))
		session, channels, requests, e := ssh.NewServerConn(raw, cfg)
		if e != nil {
			return
		}
		defer session.Close()
		raw.SetDeadline(time.Time{})
		go ssh.DiscardRequests(requests)
		for c := range channels {
			var d struct {
				Host       string
				Port       uint32
				Source     string
				SourcePort uint32
			}
			if c.ChannelType() != "direct-tcpip" || ssh.Unmarshal(c.ExtraData(), &d) != nil || d.Port > 65535 || d.Port == 0 {
				c.Reject(ssh.Prohibited, "unsupported channel")
				continue
			}
			ip, e := netip.ParseAddr(d.Host)
			if e != nil || ip.Zone() != "" {
				c.Reject(ssh.Prohibited, "IP required")
				continue
			}
			dest, allowed := s.destination(r.ID, netip.AddrPortFrom(ip, uint16(d.Port)), probe)
			if !allowed {
				c.Reject(ssh.Prohibited, "outside permitted network")
				continue
			}
			go func() {
				dial := net.Dialer{Timeout: 4 * time.Second}
				conn, e := dial.DialContext(ctx, "tcp", dest)
				if e != nil {
					c.Reject(ssh.ConnectionFailed, "unavailable")
					return
				}
				defer conn.Close()
				ch, reqs, e := c.Accept()
				if e != nil {
					return
				}
				defer ch.Close()
				stats.record(r.ID, false, dest == probe)
				go ssh.DiscardRequests(reqs)
				go func() { io.Copy(conn, ch); conn.Close() }()
				io.Copy(ch, conn)
			}()
		}
	})
	return nil
}

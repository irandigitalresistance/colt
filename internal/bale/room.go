package bale

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/livekit/protocol/logger"
	sdk "github.com/livekit/server-sdk-go/v2"
)

// Pion also reads the SDK default logger independently of the room logger.
func init() { sdk.SetLogger(logger.GetDiscardLogger()) }

const topicPrefix = "colt.bale.v1."
const maxMessage = 12 << 10

// Link owns exactly one meeting participant for the lifetime of an engine.
// TCP, datagram associations and probes share one authenticated TLS session.
type Link struct {
	ctx     context.Context
	grant   grant
	cfg     *tls.Config
	secret  string
	serve   func(context.Context, net.Conn)
	once    sync.Once
	mu      sync.Mutex
	session *yamux.Session
	changed chan struct{}
	status  error
}

func New(ctx context.Context, label, secret string, cfg *tls.Config, serve func(context.Context, net.Conn)) *Link {
	role := "client"
	if serve != nil {
		role = "server"
	}
	g, err := configured(ctx, label, role)
	l := &Link{ctx: ctx, grant: g, cfg: cfg, secret: secret, serve: serve, changed: make(chan struct{}), status: err}
	if err == nil && serve != nil {
		l.Start()
	}
	return l
}
func (l *Link) Start() {
	if l.grant.Token != "" {
		l.once.Do(func() { go l.run() })
	}
}
func (l *Link) set(s *yamux.Session, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.session, l.status = s, err
	close(l.changed)
	l.changed = make(chan struct{})
}
func (l *Link) State() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session != nil {
		return "authenticated"
	}
	if c := Code(l.status); c != "" {
		return c
	}
	return "connecting"
}

// Prepare establishes WebRTC on the underlying network before a device VPN
// installs its routes. Failure never prevents other outbounds from starting.
func (l *Link) Prepare(ctx context.Context) {
	warm, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	_, _ = l.wait(warm)
}

func (l *Link) Open(ctx context.Context) (net.Conn, error) {
	s, err := l.wait(ctx)
	if err != nil {
		return nil, err
	}
	// A full mux backlog must not hold up the active route health deadline.
	type result struct {
		conn net.Conn
		err  error
	}
	opened := make(chan result)
	go func() {
		c, e := s.Open()
		select {
		case opened <- result{c, e}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-opened:
		return r.conn, r.err
	}
}

func (l *Link) wait(ctx context.Context) (*yamux.Session, error) {
	l.Start()
	for {
		l.mu.Lock()
		s, err, wake := l.session, l.status, l.changed
		l.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if s != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return s, nil
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return nil, ErrPeer
			}
			return nil, ctx.Err()
		case <-l.ctx.Done():
			return nil, net.ErrClosed
		case <-wake:
		}
	}
}
func (l *Link) run() {
	ctx, cancel := context.WithDeadline(l.ctx, l.grant.expires)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			l.set(nil, ErrExpired)
		}
	}()
	for ctx.Err() == nil {
		l.set(nil, nil)
		err := l.meet(ctx)
		l.set(nil, err)
		if err == ErrDisabled || (err == ErrAuth && l.serve == nil) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

type message struct {
	topic string
	data  []byte
}

func (l *Link) meet(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cb := sdk.NewRoomCallback()
	cb.OnDisconnected = cancel
	cb.OnReconnecting = cancel
	cb.OnParticipantDisconnected = func(p *sdk.RemoteParticipant) {
		if p.Identity() == l.grant.Peer {
			cancel()
		}
	}
	inbox := make(chan message, 128)
	cb.OnDataPacket = func(pkt sdk.DataPacket, params sdk.DataReceiveParams) {
		d, ok := pkt.(*sdk.UserDataPacket)
		if !ok || params.SenderIdentity != l.grant.Peer || params.Sender == nil || !strings.HasPrefix(d.Topic, topicPrefix) || len(d.Topic) != len(topicPrefix)+32 || len(d.Payload) == 0 || len(d.Payload) > maxMessage {
			return
		}
		// Never block the SDK event loop or continue after a dropped stream byte.
		select {
		case inbox <- message{d.Topic, d.Payload}:
		default:
			cancel()
		}
	}
	r := sdk.NewRoom(cb)
	defer r.Disconnect()
	if err := r.JoinWithContextAndToken(ctx, l.grant.URL, l.grant.Token,
		sdk.WithAutoSubscribe(false), sdk.WithSinglePeerConnection(), sdk.WithDisableRegionDiscovery(),
		sdk.WithLogger(logger.GetDiscardLogger()), sdk.WithConnectTimeout(6*time.Second)); err != nil {
		return ErrJoin
	}
	if !r.LocalParticipant.Permissions().GetCanPublishData() {
		return ErrDisabled
	}

	// A separate random topic prevents stale frames from an earlier connection
	// from being spliced into a new session. No calls or media tracks are created.
	send := func(topic string, data []byte) error {
		if ctx.Err() != nil || !r.LocalParticipant.Permissions().GetCanPublishData() {
			return ErrDisabled
		}
		return r.LocalParticipant.PublishDataPacket(sdk.UserData(data),
			sdk.WithDataPublishTopic(topic), sdk.WithDataPublishReliable(true),
			sdk.WithDataPublishDestination([]string{l.grant.Peer}))
	}
	var id [16]byte
	rand.Read(id[:])
	topic := topicPrefix + hex.EncodeToString(id[:])
	// A participant can be visible before the receiver's channel is open.
	// Exchange a targeted ready frame before emitting the first TLS record.
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	ready := false
	for !ready {
		select {
		case <-ctx.Done():
			return ErrPeer
		case <-tick.C:
			if l.serve == nil && r.GetParticipantByIdentity(l.grant.Peer) != nil {
				if send(topic, []byte{0}) != nil {
					return ErrJoin
				}
			}
		case m := <-inbox:
			if len(m.data) != 1 {
				continue
			}
			if l.serve != nil && m.data[0] == 0 {
				topic = m.topic
				if send(topic, []byte{1}) != nil {
					return ErrJoin
				}
				ready = true
			} else if l.serve == nil && m.topic == topic && m.data[0] == 1 {
				ready = true
			}
		}
	}
	tick.Stop()
	raw, wire := net.Pipe()
	defer raw.Close()
	defer wire.Close()
	stop := context.AfterFunc(ctx, func() { wire.Close() })
	defer stop()
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-inbox:
				if m.topic != topic {
					continue
				}
				if l.serve != nil && len(m.data) == 1 && m.data[0] == 0 {
					if send(topic, []byte{1}) != nil {
						return
					}
				}
				if m.data[0] != 2 || len(m.data) < 2 {
					continue
				}
				if _, err := wire.Write(m.data[1:]); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer cancel()
		for {
			buf := make([]byte, maxMessage)
			buf[0] = 2
			n, err := wire.Read(buf[1:])
			if err != nil || send(topic, buf[:n+1]) != nil {
				return
			}
		}
	}()
	return l.authenticate(ctx, raw)
}

func (l *Link) authenticate(ctx context.Context, raw net.Conn) error {
	_ = raw.SetDeadline(time.Now().Add(8 * time.Second))
	var secure *tls.Conn
	if l.serve == nil {
		secure = tls.Client(raw, l.cfg)
		if _, err := io.WriteString(secure, l.secret); err != nil {
			return ErrJoin
		}
		var ack [1]byte
		if _, err := io.ReadFull(secure, ack[:]); err != nil || ack[0] != 1 {
			return ErrAuth
		}
	} else {
		secure = tls.Server(raw, l.cfg)
		supplied := make([]byte, len(l.secret))
		if _, err := io.ReadFull(secure, supplied); err != nil {
			return ErrJoin
		}
		if subtle.ConstantTimeCompare(supplied, []byte(l.secret)) != 1 {
			secure.Write([]byte{0})
			return ErrAuth
		}
		if _, err := secure.Write([]byte{1}); err != nil {
			return ErrJoin
		}
	}
	_ = raw.SetDeadline(time.Time{})
	opts := yamux.DefaultConfig()
	opts.LogOutput = io.Discard
	opts.ConnectionWriteTimeout = 5 * time.Second
	opts.StreamOpenTimeout = 5 * time.Second
	opts.StreamCloseTimeout = 10 * time.Second
	opts.KeepAliveInterval = 5 * time.Second
	factory := yamux.Client
	if l.serve != nil {
		factory = yamux.Server
	}
	s, err := factory(secure, opts)
	if err != nil {
		return ErrJoin
	}
	defer s.Close()
	l.set(s, nil)
	if l.serve == nil {
		select {
		case <-s.CloseChan():
		case <-ctx.Done():
		}
		return ErrPeer
	}
	slots := make(chan struct{}, 64)
	for {
		stream, err := s.AcceptStreamWithContext(ctx)
		if err != nil {
			return ErrPeer
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer stream.Close()
				l.serve(ctx, stream)
			}()
		default:
			stream.Close()
		}
	}
}

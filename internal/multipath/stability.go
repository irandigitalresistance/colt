package multipath

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// Only the existing authenticated loopback verifier handles these requests.
// The first record is compatible with the original single-echo verifier.
const (
	watchHello    = "COLT-watch-1?"
	watchAck      = "COLT-watch-1!"
	watchBlock    = 512
	watchInterval = 10 * time.Second
	maxSamples    = 61
)

func serveVerifier(conn net.Conn) {
	start := time.Now()
	conn.SetDeadline(start.Add(8 * time.Second))
	buf := make([]byte, challengeSize)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return
	}
	watch := bytes.HasPrefix(buf, []byte(watchHello))
	if watch {
		copy(buf, watchAck)
	}
	if n, err := conn.Write(buf); err != nil || n != len(buf) || !watch {
		return
	}
	// Bounded lifetime, idle time, payload size and number of records.
	buf = buf[:watchBlock]
	for i := 1; i < maxSamples && time.Since(start) < 11*time.Minute; i++ {
		conn.SetDeadline(time.Now().Add(35 * time.Second))
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		if n, err := conn.Write(buf); err != nil || n != len(buf) {
			return
		}
	}
}

type Sample struct {
	Method   string `json:"method"`
	Protocol string `json:"protocol"`
	Seq      int    `json:"sequence"`
	Offset   int64  `json:"offset_ms"`
	MS       int64  `json:"elapsed_ms"`
	DialMS   int64  `json:"open_ms,omitempty"`
	Result   string `json:"result"`
	Stage    string `json:"stage"`
	Sent     int    `json:"sent_bytes"`
	Received int    `json:"received_bytes"`
	Session  int    `json:"session"`
	Reused   bool   `json:"reused"`
	Mode     string `json:"mode"`
}

// Skipped distinguishes a local enrollment issue from a failed path.
func (s Sample) Skipped() bool {
	if strings.HasPrefix(s.Method, socksPrefix) && s.Result == "proxy-unavailable" {
		return true
	}
	if s.Method != "bale" {
		return false
	}
	switch s.Result {
	case "meeting-required", "meeting-invalid", "meeting-expired", "data-disabled":
		return true
	}
	return false
}

type streamCheck struct {
	client      *Client
	id, network string
	conn        net.Conn
	session     int
	mode        string
}

func (p *streamCheck) close() {
	if p.conn != nil {
		p.conn.Close()
		p.conn = nil
	}
}

func (p *streamCheck) sample(parent context.Context, start time.Time, seq int) Sample {
	begin := time.Now()
	s := Sample{Method: p.id, Protocol: p.network, Seq: seq, Offset: begin.Sub(start).Milliseconds(), Stage: "open", Reused: p.conn != nil}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	err := p.exchange(ctx, &s)
	s.MS = time.Since(begin).Milliseconds()
	s.Mode, s.Session = p.mode, p.session
	s.Result = outcome(err, ctx.Err())
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		s.Stage = "certificate"
	}
	if err != nil || p.mode == "single-echo" {
		p.close()
	}
	return s
}

func (p *streamCheck) exchange(ctx context.Context, s *Sample) error {
	tcp := p.network == "tcp"
	if p.conn == nil {
		p.session++
		began := time.Now()
		raw, err := p.client.dialCheck(ctx, p.id, p.network)
		s.DialMS = time.Since(began).Milliseconds()
		if err != nil {
			return err
		}
		p.conn = raw
		if tcp {
			p.conn = tls.Client(raw, p.client.p.Trust())
		} else {
			p.mode = "datagram"
		}
	}
	conn := p.conn
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	end, _ := ctx.Deadline()
	// masque-go v0.7.0 keeps an expired read context when the next
	// deadline is set after an idle period. The close timer above also
	// bounds the datagram read, without poisoning the next sample.
	if baseID(p.id) != "connect-udp" {
		conn.SetDeadline(end)
	}
	size := packetSize
	if tcp {
		size = watchBlock
		if !s.Reused {
			s.Stage = "handshake"
			if err := conn.(*tls.Conn).HandshakeContext(ctx); err != nil {
				return err
			}
			size = challengeSize
		}
	}
	sent := make([]byte, size)
	rand.Read(sent)
	if tcp && !s.Reused {
		copy(sent, watchHello)
	}
	s.Stage = "write"
	n, err := conn.Write(sent)
	s.Sent = n
	if err != nil {
		return err
	}
	if n != size {
		return io.ErrShortWrite
	}
	s.Stage = "reply"
	buf := make([]byte, challengeSize)
	if tcp {
		n, err = io.ReadFull(conn, buf[:size])
	} else {
		n, err = conn.Read(buf)
	}
	s.Received = n
	if err != nil {
		return err
	}
	s.Stage = "verify"
	if tcp && !s.Reused {
		if bytes.HasPrefix(buf, []byte(watchAck)) {
			copy(sent, watchAck)
			p.mode = "stream"
		} else {
			p.mode = "single-echo"
		}
	}
	if n != size || !bytes.Equal(sent, buf[:n]) {
		return errors.New("unverified reply")
	}
	s.Stage = "verified"
	return nil
}

// Watch pins one logical connection per supported payload to its named method.
// Keep successes open between samples. A failed path is retried independently.
// Calls to emit are serialized. No system routes, selector, or user traffic.
func Watch(ctx context.Context, p Profile, duration time.Duration, emit func(Sample)) error {
	return watch(ctx, p.WithMeeting(ctx, "client"), duration, watchInterval, emit)
}

func watch(ctx context.Context, p Profile, duration, interval time.Duration, emit func(Sample)) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if duration <= 0 || duration > 10*time.Minute || interval <= 0 {
		return errors.New("invalid observation window")
	}
	c, err := open(ctx, p, nil)
	if err != nil {
		return errors.New("could not start the test engine")
	}
	defer c.Close()
	start := time.Now()
	var workers sync.WaitGroup
	var record sync.Mutex
	slots := make(chan struct{}, 16)
	order := 0
	hasProxy := p.LocalSOCKS && proxyAvailable()
	for _, route := range p.Paths() {
		if strings.HasPrefix(route.ID, socksPrefix) && !hasProxy {
			record.Lock()
			emit(Sample{Method: route.ID, Protocol: "tcp", Seq: 1, Stage: "open", Mode: "unknown", Result: "proxy-unavailable"})
			record.Unlock()
			continue
		}
		spec, _ := find(route.ID)
		for _, network := range spec.networks() {
			probe := streamCheck{client: c, id: route.ID, network: network, mode: "unknown"}
			stagger := time.Duration(order) * min(25*time.Millisecond, interval/128)
			order++
			workers.Go(func() {
				defer probe.close()
				due := start.Add(stagger)
				end := start.Add(duration)
				for seq := 1; seq <= maxSamples; seq++ {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Until(due)):
					}
					select {
					case <-ctx.Done():
						return
					case slots <- struct{}{}:
					}
					if ctx.Err() != nil {
						<-slots
						return
					}
					s := probe.sample(ctx, start, seq)
					<-slots
					if ctx.Err() != nil {
						return
					}
					record.Lock()
					emit(s)
					record.Unlock()
					if s.Skipped() || !due.Before(end) || !time.Now().Before(end) {
						return
					}
					step := interval
					if probe.mode == "single-echo" {
						step *= 2
					}
					due = due.Add(step)
					if due.Before(time.Now()) {
						due = time.Now().Add(step)
					}
					if due.After(end) {
						due = end
					}
				}
			})
		}
	}
	workers.Wait()
	return ctx.Err()
}

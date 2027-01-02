package multipath

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
)

type baleKey struct{}
type baleOutbound struct {
	outbound.Adapter
	link *bale.Link
}

func newBale(ctx context.Context, _ adapter.Router, _ log.ContextLogger, tag string, _ struct{}) (adapter.Outbound, error) {
	l, ok := ctx.Value(baleKey{}).(*bale.Link)
	if !ok {
		return nil, bale.ErrMissing
	}
	return &baleOutbound{outbound.NewAdapter("bale", tag, []string{"tcp", "udp"}, nil), l}, nil
}

// Each mux stream carries one IPv4 flow. There is deliberately no resolver
// or free-form target string at this boundary. The gateway applies the same
// destination policy as the other COLT outbounds before acknowledging it.
func (m *baleOutbound) DialContext(ctx context.Context, n string, d M.Socksaddr) (net.Conn, error) {
	if !d.Addr.Is4() || d.Port == 0 || (n != "tcp" && n != "udp") {
		return nil, errors.New("invalid BALE destination")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c, err := m.link.Open(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	end, _ := ctx.Deadline()
	c.SetDeadline(end)
	var h [7]byte
	if n == "udp" {
		h[0] = 1
	}
	copy(h[1:5], d.Addr.AsSlice())
	binary.BigEndian.PutUint16(h[5:], d.Port)
	_, err = c.Write(h[:])
	var ack [1]byte
	if err == nil {
		_, err = io.ReadFull(c, ack[:])
	}
	if !stop() || err != nil || ack[0] != 1 {
		c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		return nil, errors.New("BALE destination denied or unavailable")
	}
	c.SetDeadline(time.Time{})
	if n == "udp" {
		return &balePackets{Conn: c, remote: d.UDPAddr()}, nil
	}
	return c, nil
}

func (m *baleOutbound) ListenPacket(ctx context.Context, d M.Socksaddr) (net.PacketConn, error) {
	c, err := m.DialContext(ctx, "udp", d)
	if err != nil {
		return nil, err
	}
	return &fixedPacket{c}, nil
}

type balePackets struct {
	net.Conn
	remote      net.Addr
	read, write sync.Mutex
}

func (c *balePackets) RemoteAddr() net.Addr { return c.remote }
func (c *balePackets) Write(p []byte) (int, error) {
	if len(p) > 65507 {
		return 0, errors.New("oversize UDP datagram")
	}
	c.write.Lock()
	defer c.write.Unlock()
	buf := make([]byte, len(p)+2)
	binary.BigEndian.PutUint16(buf, uint16(len(p)))
	copy(buf[2:], p)
	n, err := c.Conn.Write(buf)
	if err != nil || n != len(buf) {
		c.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return 0, err
	}
	return len(p), nil
}
func (c *balePackets) Read(p []byte) (int, error) {
	c.read.Lock()
	defer c.read.Unlock()
	var size [2]byte
	if n, err := io.ReadFull(c.Conn, size[:]); err != nil {
		if n > 0 {
			c.Close()
		}
		return 0, err
	}
	length := int(binary.BigEndian.Uint16(size[:]))
	if length > 65507 {
		c.Close()
		return 0, errors.New("invalid UDP frame")
	}
	n, err := io.ReadFull(c.Conn, p[:min(length, len(p))])
	if err == nil && length > n {
		_, err = io.CopyN(io.Discard, c.Conn, int64(length-n))
	}
	if err != nil {
		c.Close()
		return 0, err
	}
	return n, nil
}

func (s ServerConfig) listenBale(ctx context.Context, r Route, pair tls.Certificate, probe string, stats metrics) *bale.Link {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	return bale.New(ctx, s.Label, r.Secret, cfg, func(ctx context.Context, c net.Conn) {
		c.SetDeadline(time.Now().Add(8 * time.Second))
		var h [7]byte
		if _, err := io.ReadFull(c, h[:]); err != nil || h[0] > 1 {
			return
		}
		addr := netip.AddrPortFrom(netip.AddrFrom4([4]byte(h[1:5])), binary.BigEndian.Uint16(h[5:]))
		dest, ok := s.destination(r.ID, addr, probe)
		if !ok || addr.Port() == 0 {
			c.Write([]byte{0})
			return
		}
		n := "tcp"
		if h[0] == 1 {
			n = "udp"
		}
		d := net.Dialer{Timeout: 4 * time.Second}
		out, err := d.DialContext(ctx, n, dest)
		if err != nil {
			c.Write([]byte{0})
			return
		}
		defer out.Close()
		if _, err := c.Write([]byte{1}); err != nil {
			return
		}
		stats.record(r.ID, n == "udp", dest == probe)
		c.SetDeadline(time.Time{})
		if n == "udp" {
			c = &balePackets{Conn: c, remote: out.RemoteAddr()}
		}
		done := make(chan struct{}, 2)
		relay := func(dst, src net.Conn) {
			defer func() { done <- struct{}{} }()
			if n == "tcp" {
				io.Copy(dst, src)
				return
			}
			buf := make([]byte, 65507)
			for {
				src.SetReadDeadline(time.Now().Add(2 * time.Minute))
				count, err := src.Read(buf)
				if err != nil {
					return
				}
				if _, err = dst.Write(buf[:count]); err != nil {
					return
				}
			}
		}
		go relay(c, out)
		go relay(out, c)
		select {
		case <-ctx.Done():
		case <-done:
		}
	})
}

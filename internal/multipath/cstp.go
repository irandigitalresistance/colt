package multipath

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/common/buf"
)

// CSTP over TLS with direct session cookies. No web login, shell, DTLS,
// compression or arbitrary configuration is accepted by this endpoint.
type cstpWriter struct{ net.Conn }

func (w cstpWriter) send(kind byte, p []byte) error {
	if len(p) > 1500 {
		return io.ErrShortBuffer
	}
	frame := make([]byte, 8+len(p))
	copy(frame, "STF\x01")
	binary.BigEndian.PutUint16(frame[4:6], uint16(len(p)))
	frame[6] = kind
	copy(frame[8:], p)
	w.SetWriteDeadline(time.Now().Add(8 * time.Second))
	_, err := w.Write(frame)
	return err
}
func (w cstpWriter) WritePacket(b []byte) ([]byte, error) { return nil, w.send(0, b) }
func (s ServerConfig) listenCSTP(ctx context.Context, r Route, pair tls.Certificate, engine *box.Box) error {
	l, e := tls.Listen("tcp4", fmt.Sprintf(":%d", r.Port), &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	if e != nil {
		return e
	}
	context.AfterFunc(ctx, func() { l.Close() })
	go accept(ctx, l, func(c net.Conn) {
		c.SetDeadline(time.Now().Add(8 * time.Second))
		limited := &io.LimitedReader{R: c, N: 16384}
		reader := bufio.NewReader(limited)
		req, e := http.ReadRequest(reader)
		if e != nil {
			return
		}
		cookie, e := req.Cookie("webvpn")
		if req.Method != http.MethodConnect || req.RequestURI != "/CSCOSSLC/tunnel" ||
			req.Header.Get("X-CSTP-Version") != "1" || req.ContentLength != 0 || e != nil ||
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.Secret)) != 1 {
			io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
			return
		}
		limited.N = 1 << 62
		sub, cancel := context.WithCancel(ctx)
		defer cancel()
		w := cstpWriter{c}
		h := &ipHandler{engine.Router(), s, r.ID}
		d, e := attachIP(sub, w, netip.MustParsePrefix("10.251.13.1/32"), engine.LogFactory().Logger(), h)
		if e != nil {
			return
		}
		defer d.Close()
		if _, e = io.WriteString(c, "HTTP/1.1 200 CONNECTED\r\nX-CSTP-Version: 1\r\nX-CSTP-Address: "+ipClient.Addr().String()+"\r\nX-CSTP-Netmask: 255.255.255.0\r\nX-CSTP-MTU: 1200\r\nX-CSTP-DPD: 20\r\nX-CSTP-Keepalive: 15\r\n\r\n"); e != nil {
			return
		}
		var frame [1500]byte
		for {
			c.SetReadDeadline(time.Now().Add(90 * time.Second))
			if _, e = io.ReadFull(reader, frame[:8]); e != nil || string(frame[:4]) != "STF\x01" || frame[7] != 0 {
				return
			}
			n := int(binary.BigEndian.Uint16(frame[4:6]))
			kind := frame[6]
			if n > len(frame) {
				return
			}
			if _, e = io.ReadFull(reader, frame[:n]); e != nil {
				return
			}
			switch kind {
			case 0:
				if n < 20 || frame[0]>>4 != 4 || netip.AddrFrom4([4]byte(frame[12:16])) != ipClient.Addr() {
					return
				}
				if d.WriteInboundBuffers([]*buf.Buffer{buf.As(frame[:n])}) != nil {
					return
				}
			case 3:
				if w.send(4, frame[:n]) != nil {
					return
				}
			case 4, 7:
			default:
				return
			}
		}
	})
	return nil
}

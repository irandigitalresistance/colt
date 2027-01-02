package multipath

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"

	"github.com/quic-go/quic-go/http3"
	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/net/http2"
)

// Naïve HTTP CONNECT wire compatibility with the registered sing-box server.
// Use ordinary Go TLS and HTTP stacks. No Chromium runtime is needed or
// emulated. Only a pinned, authenticated CONNECT to the provisioned peer
// can become a COLT route.
func (m *httpTunnel) dialNaive(ctx context.Context, tc *tls.Config, dest M.Socksaddr) (net.Conn, error) {
	sub, cancel := context.WithCancel(m.ctx)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	reader, writer := io.Pipe()
	req, err := http.NewRequestWithContext(sub, http.MethodConnect, "https://"+ServerName, reader)
	if err != nil {
		cancel()
		reader.Close()
		writer.Close()
		return nil, err
	}
	req.Host = dest.String()
	req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(m.options.User+":"+m.options.Secret)))
	req.Header.Set("Padding", "0")
	var transport http.RoundTripper
	var closeTransport func()
	proto := 2
	if baseID(m.Tag()) == "naive-h3" {
		proto = 3
		tr := &http3.Transport{TLSClientConfig: tc, Dial: m.dialQUIC, DisableCompression: true}
		transport = tr
		closeTransport = func() { _ = tr.Close() }
	} else {
		tc.NextProtos = []string{http2.NextProtoTLS}
		tr := &http2.Transport{DisableCompression: true, TLSClientConfig: tc,
			DialTLSContext: func(ctx context.Context, _, _ string, _ *tls.Config) (net.Conn, error) {
				raw, e := m.dialer.DialContext(ctx, "tcp", M.Socksaddr{Addr: m.options.Server, Port: m.options.Port})
				if e != nil {
					return nil, e
				}
				c := tls.Client(raw, tc)
				if e = c.HandshakeContext(ctx); e != nil {
					raw.Close()
					return nil, e
				}
				if c.ConnectionState().NegotiatedProtocol != "h2" {
					raw.Close()
					return nil, errors.New("HTTP/2 not negotiated")
				}
				return c, nil
			}}
		transport = tr
		closeTransport = tr.CloseIdleConnections
	}
	response, e := transport.RoundTrip(req)
	if e != nil || response.StatusCode != http.StatusOK || response.ProtoMajor != proto || response.Header.Get("Padding") == "" || !stop() {
		cancel()
		if response != nil {
			response.Body.Close()
		}
		writer.Close()
		reader.Close()
		closeTransport()
		if e != nil {
			return nil, e
		}
		return nil, errors.New("CONNECT session rejected")
	}
	local, relay := net.Pipe()
	closeAll := sync.OnceFunc(func() {
		cancel()
		relay.Close()
		writer.Close()
		reader.Close()
		response.Body.Close()
		closeTransport()
	})
	go func() { defer closeAll(); _ = writeNaiveRecords(writer, relay) }()
	go func() { defer closeAll(); _ = readNaiveRecords(relay, response.Body) }()
	return local, nil
}

// The first eight records have a 16-bit payload size and one byte for
// the optional padding length. COLT emits zero-length optional padding.
func writeNaiveRecords(w io.Writer, r io.Reader) error {
	frame := make([]byte, 16*1024+3)
	for range 8 {
		n, e := r.Read(frame[3:])
		if n > 0 {
			binary.BigEndian.PutUint16(frame[:2], uint16(n))
			if _, err := w.Write(frame[:n+3]); err != nil {
				return err
			}
		}
		if e != nil {
			return e
		}
	}
	_, e := io.Copy(w, r)
	return e
}
func readNaiveRecords(w io.Writer, r io.Reader) error {
	var header [3]byte
	for range 8 {
		if _, e := io.ReadFull(r, header[:]); e != nil {
			return e
		}
		if _, e := io.CopyN(w, r, int64(binary.BigEndian.Uint16(header[:2]))); e != nil {
			return e
		}
		if _, e := io.CopyN(io.Discard, r, int64(header[2])); e != nil {
			return e
		}
	}
	_, e := io.Copy(w, r)
	return e
}

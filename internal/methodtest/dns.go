package methodtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

var (
	errAnswer   = errors.New("invalid DNS response")
	errProtocol = errors.New("unexpected HTTP version")
	errHTTP     = errors.New("HTTPS resolver rejected the query")
)

// Use only published DNS services on the configured resolver itself. The
// hostname is used for certificate verification, never for a second lookup.
func httpsHost(addr netip.Addr) string {
	switch addr.String() {
	case "1.1.1.1", "1.0.0.1", "2606:4700:4700::1111", "2606:4700:4700::1001":
		return "cloudflare-dns.com"
	case "8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844":
		return "dns.google"
	case "9.9.9.9", "149.112.112.112", "2620:fe::fe", "2620:fe::9":
		return "dns.quad9.net"
	}
	return ""
}

type dnsMethod struct {
	label   string
	network string
}

var resolverMethods = []dnsMethod{
	{"DNS / UDP", "udp"},
	{"DNS / TCP", "tcp"},
	{"DNS over HTTPS / HTTP/1.1", "http/1.1"},
	{"DNS over HTTPS / HTTP/2", "h2"},
}

func (m dnsMethod) https() bool { return m.network == "http/1.1" || m.network == "h2" }

func (m dnsMethod) check(ctx context.Context, dial dialFunc, resolver netip.Addr) error {
	question := dnsmessage.Question{
		Name: dnsmessage.MustNewName("example.com."), Class: dnsmessage.ClassINET, Type: dnsmessage.TypeA,
	}
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{question},
	}
	if !m.https() {
		var id [2]byte
		rand.Read(id[:])
		query.ID = binary.BigEndian.Uint16(id[:])
	}
	raw, err := query.Pack()
	if err != nil {
		return err
	}
	var reply []byte
	if m.https() {
		reply, err = exchangeHTTPS(ctx, dial, resolver, m.network == "h2", raw)
	} else {
		reply, err = exchange(ctx, dial, resolver, m.network, raw)
	}
	if err != nil {
		return err
	}
	var response dnsmessage.Message
	if response.Unpack(reply) != nil || !response.Response || response.Truncated || response.ID != query.ID ||
		response.RCode != dnsmessage.RCodeSuccess || len(response.Questions) != 1 || response.Questions[0] != question {
		return errAnswer
	}
	for _, answer := range response.Answers {
		if answer.Header.Type == question.Type && answer.Header.Class == question.Class && answer.Header.Name == question.Name {
			return nil
		}
	}
	return errAnswer
}

func exchange(ctx context.Context, dial dialFunc, resolver netip.Addr, network string, raw []byte) ([]byte, error) {
	conn, err := dial(ctx, network, netip.AddrPortFrom(resolver, 53).String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if limit, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(limit); err != nil {
			return nil, err
		}
	}
	if network == "tcp" {
		raw = append(binary.BigEndian.AppendUint16(nil, uint16(len(raw))), raw...)
	}
	if _, err := conn.Write(raw); err != nil {
		return nil, err
	}
	if network == "udp" {
		packet := make([]byte, 4096)
		n, err := conn.Read(packet)
		return packet[:n], err
	}
	var size uint16
	if err := binary.Read(conn, binary.BigEndian, &size); err != nil {
		return nil, err
	}
	packet := make([]byte, size)
	_, err = io.ReadFull(conn, packet)
	return packet, err
}

func exchangeHTTPS(ctx context.Context, dial dialFunc, resolver netip.Addr, h2 bool, raw []byte) ([]byte, error) {
	host := httpsHost(resolver)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/dns-query", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Content-Type", "application/dns-message")
	protocols := new(http.Protocols)
	protocols.SetHTTP1(!h2)
	protocols.SetHTTP2(h2)
	transport := &http.Transport{
		Protocols: protocols,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, "tcp", netip.AddrPortFrom(resolver, 443).String())
		},
		TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS12},
		DisableCompression: true,
	}
	defer transport.CloseIdleConnections()
	// RoundTrip deliberately does not follow redirects or use system proxies.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if (h2 && resp.ProtoMajor != 2) || (!h2 && resp.Proto != "HTTP/1.1") {
		return nil, errProtocol
	}
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(resp.Header.Get("Content-Type"), "application/dns-message") {
		return nil, errHTTP
	}
	return io.ReadAll(io.LimitReader(resp.Body, 65535))
}

func explain(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	var certificate *tls.CertificateVerificationError
	var netErr net.Error
	switch {
	case ctx.Err() == context.Canceled:
		return "Test canceled."
	case ctx.Err() == context.DeadlineExceeded || errors.As(err, &netErr) && netErr.Timeout():
		return "No response within 4 seconds. Check forwarding and resolver access."
	case errors.As(err, &certificate):
		return "Resolver certificate verification failed. Check device time and trust settings."
	case errors.Is(err, errProtocol), errors.Is(err, errHTTP), errors.Is(err, errAnswer):
		return err.Error()
	default:
		return "Connection failed inside the tunnel. Check routing and resolver availability."
	}
}

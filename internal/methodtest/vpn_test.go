package methodtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/vpnprofile"
	"golang.org/x/net/dns/dnsmessage"
)

func TestNoHandshakeSkipsDependentChecks(t *testing.T) {
	// A UDP listener alone must never count as a working gateway.
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	peer := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	config, err := vpnprofile.Parse([]byte("[Interface]\nPrivateKey = " + key +
		"\nAddress = 10.1.0.2/32, fd00::2/128\nDNS = 1.1.1.1\n" +
		"[Peer]\nPublicKey = " + peer + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = " + listener.LocalAddr().String()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	report := VPN(ctx, config)
	if report.Passed != 0 || report.Failed != 1 || report.Skipped != 4 ||
		report.Results[0].Method != handshake || report.Results[0].Outcome != "failed" {
		t.Fatalf("incorrect failure attribution: %+v", report)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{key, peer, "127.0.0.1", "1.1.1.1", "10.1.0.2"} {
		if strings.Contains(report.Text()+string(data), secret) {
			t.Fatal("private details in report")
		}
	}
}

func TestResolverFailureDoesNotStopNextCheck(t *testing.T) {
	resolver := netip.MustParseAddr("10.2.0.1")
	dial := func(_ context.Context, network, address string) (net.Conn, error) {
		if address != "10.2.0.1:53" {
			t.Fatal("unexpected destination")
		}
		if network == "udp" {
			return nil, errors.New("private network error")
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var size uint16
			if binary.Read(server, binary.BigEndian, &size) != nil {
				return
			}
			packet := make([]byte, size)
			var msg dnsmessage.Message
			if _, err := io.ReadFull(server, packet); err != nil || msg.Unpack(packet) != nil || len(msg.Questions) != 1 {
				return
			}
			msg.Response = true
			msg.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: msg.Questions[0].Name, Class: dnsmessage.ClassINET},
				Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}},
			}}
			reply, err := msg.Pack()
			if err == nil {
				server.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(reply))), reply...))
			}
		}()
		return client, nil
	}
	report := NewReport()
	testResolvers(t.Context(), &report, dial, []netip.Addr{resolver})
	if report.Failed != 1 || report.Passed != 1 || report.Skipped != 2 ||
		report.Results[0].Outcome != "failed" || report.Results[1].Outcome != "passed" ||
		strings.Contains(report.Text(), "private network error") {
		t.Fatalf("incorrect partial results: %+v", report)
	}
}

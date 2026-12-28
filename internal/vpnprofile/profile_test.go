package vpnprofile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func testProfile() string {
	client := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	gateway := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	return "[Interface]\nPrivateKey = " + client + "\nAddress = 10.1.0.2/32, fd00::2/128\nDNS = 1.1.1.1\nMTU = 1280\n" +
		"\n[Peer]\nPublicKey = " + gateway + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = vpn.example.com:51820\nPersistentKeepalive = 25\n"
}

func TestPortableCOLTProfile(t *testing.T) {
	original := testProfile()
	windowsFile := []byte("\ufeff" + strings.ReplaceAll(original, "\n", "\r\n"))
	profile, err := Parse(windowsFile)
	if err != nil || profile.Endpoint != "vpn.example.com:51820" || !bytes.Equal(profile.Bytes(), []byte(original)) {
		t.Fatal("portable profile did not round-trip")
	}
	envelope, err := json.Marshal(map[string]any{"kind": "colt-vpn", "version": 1, "label": "test", "wireguard": original})
	if err != nil {
		t.Fatal(err)
	}
	output, err := ParseCOLT(envelope)
	if err != nil || !bytes.Equal(output.Bytes(), []byte(original)) {
		t.Fatal("portable COLT profile changed the WireGuard payload")
	}
}

func TestRejectsProfileHooksAndNonDefaultRoutes(t *testing.T) {
	original := testProfile()
	for _, option := range []string{"PreUp", "PostUp", "PreDown", "PostDown", "Table", "SaveConfig"} {
		t.Run(option, func(t *testing.T) {
			profile := strings.Replace(original, "[Interface]\n", "[Interface]\n"+option+" = unusable\n", 1)
			if _, err := Parse([]byte(profile)); err == nil {
				t.Fatal("unsupported option was accepted")
			}
		})
	}
	if _, err := Parse([]byte(strings.Replace(original, "0.0.0.0/0, ::/0", "0.0.0.0/0", 1))); err == nil {
		t.Fatal("an IPv4-only route profile was accepted")
	}
}

package multipath

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const ServerName = "gateway.colt.test"
const MaxProfile = 64 << 10

// Each ID selects a concrete protocol, transport or implementation to test.
type Spec struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Variant  string `json:"transport,omitempty"`
	UDP      bool   `json:"datagrams"`
}

func (s Spec) networks() []string {
	if baseID(s.ID) == "connect-udp" {
		return []string{"udp"}
	}
	if s.UDP {
		return []string{"tcp", "udp"}
	}
	return []string{"tcp"}
}

func (s Spec) MarshalJSON() ([]byte, error) {
	type spec Spec
	return json.Marshal(struct {
		spec
		Payloads []string `json:"payloads"`
	}{spec(s), s.networks()})
}

var specs = func() []Spec {
	items := []Spec{
		{"wireguard", "wireguard", "udp", true},
		{"openvpn-tcp", "openvpn", "tcp", true}, {"openvpn-udp", "openvpn", "udp", true},
		{"shadowsocks", "shadowsocks", "chacha20-ietf-poly1305", true},
		{"shadowsocks-2022", "shadowsocks", "2022-blake3-aes-256-gcm", true},
		{"hysteria2", "hysteria2", "quic", true}, {"hysteria", "hysteria", "quic", true}, {"tuic", "tuic", "quic", true},
		{"https-connect", "http", "tls", false}, {"ssh", "ssh", "tcp", false},
	}
	for _, p := range []string{"vless", "vmess", "trojan"} {
		for _, t := range []string{"tls", "ws", "http", "grpc", "httpupgrade", "quic"} {
			items = append(items, Spec{p + "-" + t, p, t, true})
		}
	}
	items = append(items, Spec{"connect-udp", "masque", "connect-udp", true}, Spec{"connect-ip", "masque", "connect-ip", true})
	items = append(items, Spec{"openconnect", "openconnect", "cstp", true})
	items = append(items, Spec{"amneziawg-go", "wireguard", "amneziawg-go", true})
	items = append(items, Spec{"naive-h2", "naive", "h2", false}, Spec{"naive-h3", "naive", "h3", false})
	items = append(items, Spec{"bale", "bale", "meet-data", true})
	return items
}()

func Methods() []Spec { return slices.Clone(specs) }

var pathSpecs = PathMethods()

func find(id string) (Spec, bool) {
	for _, s := range pathSpecs {
		if s.ID == id {
			return s, true
		}
	}
	return Spec{}, false
}
func IDs() []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.ID)
	}
	return out
}
func CheckIDs(ids []string) error {
	if len(ids) == 0 || len(ids) > len(specs) {
		return errors.New("choose at least one supported method")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if _, ok := find(id); !ok || baseID(id) != id || seen[id] {
			return errors.New("unknown or repeated method ID")
		}
		seen[id] = true
	}
	return nil
}

type Route struct {
	ID     string `json:"id"`
	Port   uint16 `json:"port"`
	Secret string `json:"secret"`
	Peer   string `json:"peer,omitempty"`
}

type Profile struct {
	Kind        string     `json:"kind"`
	Version     int        `json:"version"`
	Label       string     `json:"label"`
	Gateway     netip.Addr `json:"gateway"`
	DNS         netip.Addr `json:"dns"`
	Certificate string     `json:"certificate"`
	Routes      []Route    `json:"methods"`
	ECH         string     `json:"ech_config,omitempty"`
	LocalSOCKS  bool       `json:"local_socks,omitempty"`
}

// ServerConfig stays on the gateway. Never put its TLS or WireGuard private
// key in the exported profile.
type ServerConfig struct {
	Profile
	Key    string         `json:"tls_key"`
	ECHKey string         `json:"ech_key,omitempty"`
	Allow  []netip.Prefix `json:"allow"`
}

var labelRE = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}$")
var ErrProfile = errors.New("invalid COLT v2 profile, check the certificate, methods, keys and gateway")

func IsV2(raw []byte) bool {
	var h struct {
		Kind    string
		Version int
	}
	return json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &h) == nil && h.Kind == "colt-vpn" && h.Version == 2
}
func Parse(raw []byte) (Profile, error) {
	var p Profile
	if len(raw) > MaxProfile {
		return p, ErrProfile
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || p.Validate() != nil {
		return Profile{}, ErrProfile
	}
	return p, nil
}
func goodIP(ip netip.Addr) bool { return ip.Is4() && (ip.IsGlobalUnicast() || ip.IsLoopback()) }
func (p Profile) Validate() error {
	if (p.ECH != "" && !validECH(p.ECH)) || p.Kind != "colt-vpn" || p.Version != 2 || !labelRE.MatchString(p.Label) || !goodIP(p.Gateway) || !goodIP(p.DNS) {
		return ErrProfile
	}
	block, rest := pem.Decode([]byte(p.Certificate))
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return ErrProfile
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || cert.VerifyHostname(ServerName) != nil || time.Now().After(cert.NotAfter) || time.Now().Before(cert.NotBefore) {
		return ErrProfile
	}
	ids := []string{}
	ports := map[uint16]bool{}
	for _, r := range p.Routes {
		ids = append(ids, r.ID)
		if r.Port == 0 || ports[r.Port] || !validKey(r.Secret) {
			return ErrProfile
		}
		ports[r.Port] = true
		switch r.ID {
		case "wireguard", "amneziawg-go":
			if !validKey(r.Peer) {
				return ErrProfile
			}
		case "ssh":
			if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(r.Peer)); err != nil {
				return ErrProfile
			}
		default:
			if r.Peer != "" {
				return ErrProfile
			}
		}
	}
	return CheckIDs(ids)
}
func validKey(key string) bool {
	b, e := base64.StdEncoding.Strict().DecodeString(key)
	return e == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == key && !bytes.Equal(b, make([]byte, 32))
}
func (p Profile) Trust() *tls.Config {
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(p.Certificate))
	return &tls.Config{RootCAs: roots, ServerName: ServerName, MinVersion: tls.VersionTLS12}
}
func issueTLS() (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return "", "", err
	}
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: ServerName}, DNSNames: []string{ServerName}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})), nil
}
func newWG() (string, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// Issue allocates a separate listener block and independent credentials per client.
func Issue(label string, gateway, dns netip.Addr, first int, ids []string, allow []netip.Prefix) (Profile, ServerConfig, error) {
	var client Profile
	var server ServerConfig
	if err := CheckIDs(ids); err != nil {
		return client, server, err
	}
	if first < 1024 || first+len(ids) > 65536 {
		return client, server, fmt.Errorf("insufficient ports for %d methods", len(ids))
	}
	cert, key, err := issueTLS()
	if err != nil {
		return client, server, err
	}
	client = Profile{Kind: "colt-vpn", Version: 2, Label: label, Gateway: gateway, DNS: dns, Certificate: cert}
	server = ServerConfig{Profile: client, Key: key, Allow: slices.Clone(allow)}
	for i, id := range ids {
		var random [32]byte
		rand.Read(random[:])
		c := Route{ID: id, Port: uint16(first + i), Secret: base64.StdEncoding.EncodeToString(random[:])}
		s := c
		switch id {
		case "wireguard", "amneziawg-go":
			c.Secret, s.Peer, err = newWG()
			if err != nil {
				return Profile{}, ServerConfig{}, err
			}
			s.Secret, c.Peer, err = newWG()
			if err != nil {
				return Profile{}, ServerConfig{}, err
			}
		case "ssh":
			signer, err := ssh.ParsePrivateKey([]byte(key))
			if err != nil {
				return Profile{}, ServerConfig{}, err
			}
			c.Peer = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			s.Peer = c.Peer
		}
		client.Routes = append(client.Routes, c)
		server.Routes = append(server.Routes, s)
	}
	return client, server, client.Validate()
}

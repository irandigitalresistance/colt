package multipath

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	boxtls "github.com/sagernet/sing-box/common/tls"
)

// Paths are client alternatives to existing authenticated listeners. They
// never allocate ports or carry separate client secrets. Keep the 34 original
// listener IDs and verifier ports stable for pre-0.0.29 clients.
const (
	echPrefix   = "ech-"
	socksPrefix = "socks-"
	localProxy  = "127.0.0.1:9050"
	publicName  = "public.colt.test"
)

func baseID(id string) string {
	return strings.TrimPrefix(strings.TrimPrefix(id, echPrefix), socksPrefix)
}

func supportsECH(s Spec) bool {
	switch s.Protocol {
	case "http", "vless", "vmess", "trojan", "hysteria", "hysteria2", "tuic", "naive", "masque":
		return true
	}
	return false
}

func supportsSOCKS(s Spec) bool {
	switch s.Protocol {
	case "http", "vless", "vmess", "trojan", "ssh", "shadowsocks", "naive":
		return s.Variant != "quic" && s.Variant != "h3"
	}
	return false
}

// PathMethods lists possible tests, including those requiring explicit
// profile capabilities. Methods lists only gateway listeners.
func PathMethods() []Spec {
	out := Methods()
	for _, s := range specs {
		if supportsECH(s) {
			v := s
			v.ID = echPrefix + s.ID
			out = append(out, v)
		}
		if supportsSOCKS(s) {
			v := s
			v.ID = socksPrefix + s.ID
			v.UDP = false
			out = append(out, v)
		}
	}
	return out
}

func (p Profile) Paths() []Route {
	if p.ECH == "" && !p.LocalSOCKS {
		return p.Routes
	}
	paths := slices.Clone(p.Routes)
	for _, r := range p.Routes {
		s, _ := find(r.ID)
		if p.ECH != "" && supportsECH(s) {
			v := r
			v.ID = echPrefix + r.ID
			paths = append(paths, v)
		}
		if p.LocalSOCKS && supportsSOCKS(s) {
			v := r
			v.ID = socksPrefix + r.ID
			paths = append(paths, v)
		}
	}
	return paths
}

// A missing companion is an unmet local dependency. Never count a
// successful direct connection as a pass for this path.
func proxyAvailable() bool {
	c, err := net.DialTimeout("tcp4", localProxy, 250*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

type publicOptions struct {
	Fingerprint string `json:"certificate_sha256"`
	Config      string `json:"ech_config"`
}

func (p Profile) fingerprint() string {
	sum := sha256.Sum256([]byte(p.Certificate))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Generate the gateway key with the same library used by the TLS engine.
// Only the public configuration leaves the gateway.
func (s *ServerConfig) EnableECH() ([]byte, error) {
	if !slices.ContainsFunc(s.Routes, func(r Route) bool { sp, _ := find(r.ID); return supportsECH(sp) }) {
		return nil, errors.New("no compatible TLS routes")
	}
	if s.ECHKey == "" {
		config, key, err := boxtls.ECHKeygenDefault(publicName)
		if err != nil {
			return nil, err
		}
		s.ECH, s.ECHKey = config, key
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(publicOptions{s.fingerprint(), s.ECH})
}

func validECH(config string) bool {
	if len(config) > 512 {
		return false
	}
	block, rest := pem.Decode([]byte(config))
	if block == nil || block.Type != "ECH CONFIGS" || len(rest) != 0 || len(block.Headers) != 0 || string(pem.EncodeToMemory(block)) != config {
		return false
	}
	// Accept only the fixed single-config format the gateway issues. Never
	// accept an arbitrary outer DNS name, URI or filesystem reference.
	b := block.Bytes
	// Two length prefixes, version, config ID, KEM, then a 32-byte public key.
	const keyStart = 11
	const keyEnd = keyStart + 32
	// The TLS implementation checks the cipher suites and key during
	// handshake. The outer name must be the one reserved for this gateway.
	tail := append([]byte{0, byte(len(publicName))}, []byte(publicName)...)
	tail = append(tail, 0, 0)
	return len(b) > keyEnd+len(tail) && len(b) < 256 && bytes.Equal(b[:keyStart], []byte{0, byte(len(b) - 2), 0xfe, 0x0d, 0, byte(len(b) - 6), 0, 0, 32, 0, 32}) &&
		!bytes.Equal(b[keyStart:keyEnd], make([]byte, 32)) && bytes.HasSuffix(b, tail) &&
		int(b[keyEnd]) == 0 && int(b[keyEnd+1]) == len(b)-keyEnd-2-len(tail)
}

// Enhance keeps the original enrollment and only adds public capabilities.
// Refuse to mix a different gateway's configuration with the enrolled pin.
func (p Profile) Enhance(record []byte, localSOCKS bool) (Profile, error) {
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	if len(record) > 0 {
		var o publicOptions
		if len(record) > 1024 || json.Unmarshal(record, &o) != nil || o.Fingerprint != p.fingerprint() || !validECH(o.Config) {
			return Profile{}, errors.New("ECH configuration does not match this profile")
		}
		p.ECH = o.Config
	}
	p.LocalSOCKS = localSOCKS
	if len(p.Paths()) == len(p.Routes) {
		return Profile{}, errors.New("no compatible additional routes")
	}
	return p, p.Validate()
}

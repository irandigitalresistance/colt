// Package profile creates isolated lab identities and validates imported .colt files.
package profile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/methods"
)

const Version = 1

type Endpoint struct {
	Method string `json:"method"`
	Port   uint16 `json:"port"`
}

type Defaults struct {
	RequestMillis int64 `json:"request_ms"`
	RetryMillis   int64 `json:"retry_ms"`
}

type Client struct {
	Version   int        `json:"version"`
	ClientID  string     `json:"client_id"`
	Address   string     `json:"address"`
	Endpoints []Endpoint `json:"endpoints"`
	RootPEM   string     `json:"root_pem"`
	Token     string     `json:"token"`
	Defaults  Defaults   `json:"defaults"`
	DNS       string     `json:"dns,omitempty"`
}

type Server struct {
	Version   int        `json:"version"`
	Address   string     `json:"address"`
	Endpoints []Endpoint `json:"endpoints"`
	RootPEM   string     `json:"root_pem"`
	CertPEM   string     `json:"certificate_pem"`
	KeyPEM    string     `json:"key_pem"`
	Defaults  Defaults   `json:"defaults"`
	DNS       string     `json:"dns,omitempty"`
}

func LabAddress(value string) bool {
	addr, err := netip.ParseAddr(value)
	return err == nil && addr.Is4() && (addr.IsPrivate() || addr.IsLoopback())
}

func validate(address, dns string, endpoints []Endpoint, defaults Defaults) error {
	if !LabAddress(address) || (dns != "" && !LabAddress(dns)) {
		return errors.New("choose literal private IPv4 lab addresses")
	}
	if len(endpoints) == 0 || len(endpoints) > len(methods.Paths()) {
		return errors.New("expected configured HTTPS paths")
	}
	ports, ids := make(map[uint16]bool), make(map[string]bool)
	for _, e := range endpoints {
		if !methods.IsPath(e.Method) || e.Port == 0 || ports[e.Port] || ids[e.Method] {
			return errors.New("invalid or duplicate lab endpoint")
		}
		ports[e.Port], ids[e.Method] = true, true
	}
	if defaults.RequestMillis < 100 || defaults.RequestMillis > 30000 ||
		defaults.RetryMillis < 25 || defaults.RetryMillis > 5000 {
		return errors.New("invalid request or retry interval")
	}
	return nil
}

func Token() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func validToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

func privateFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errors.New("profile or server settings must have private file permissions (0600)")
	}
	return nil
}

func LoadClient(path string) (Client, error) {
	var c Client
	if filepath.Ext(path) != ".colt" {
		return c, errors.New("expected a .colt file")
	}
	if err := privateFile(path); err != nil {
		return c, err
	}
	if err := disk.ReadJSON(path, &c); err != nil {
		return c, fmt.Errorf("invalid COLT profile: %w", err)
	}
	return validatedClient(c)
}

// ParseClient validates a profile before an application saves a private copy.
func ParseClient(data []byte) (Client, error) {
	var c Client
	if len(data) > 1<<20 {
		return c, errors.New("expected a profile up to 1 MiB")
	}
	if err := disk.Decode(bytes.NewReader(data), &c); err != nil {
		return c, errors.New("invalid COLT profile format")
	}
	return validatedClient(c)
}

func validatedClient(c Client) (Client, error) {
	if c.Version != Version || !disk.ValidLabel(c.ClientID) || !validToken(c.Token) {
		return c, errors.New("invalid COLT profile version or identity")
	}
	if err := validate(c.Address, c.DNS, c.Endpoints, c.Defaults); err != nil {
		return c, err
	}
	if _, err := c.Roots(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Client) Roots() (*x509.CertPool, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(c.RootPEM)) {
		return nil, errors.New("invalid lab trust certificate")
	}
	return roots, nil
}

func LoadServer(root string) (Server, error) {
	var s Server
	path := filepath.Join(root, "server.json")
	if err := privateFile(path); err != nil {
		return s, err
	}
	if err := disk.ReadJSON(path, &s); err != nil {
		return s, err
	}
	if s.Version != Version {
		return s, errors.New("unknown COLT server settings version")
	}
	return s, validate(s.Address, s.DNS, s.Endpoints, s.Defaults)
}

func (s Server) TLS() (tls.Certificate, error) {
	return tls.X509KeyPair([]byte(s.CertPEM), []byte(s.KeyPEM))
}

func Issue(root, out string, names []string) error {
	if len(names) == 0 || len(names) > 189 {
		return errors.New("choose between 1 and 189 clients")
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if !disk.ValidLabel(name) || seen[name] {
			return errors.New("choose distinct lowercase client labels")
		}
		seen[name] = true
	}
	release, err := disk.Lock(filepath.Join(root, ".profile-issue.lock"))
	if err != nil {
		return err
	}
	defer release()
	s, err := LoadServer(root)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := issueClient(root, out, s, name); err != nil {
			return err
		}
	}
	return nil
}

func issueClient(root, out string, s Server, name string) error {
	token, err := savedToken(root, name)
	if errors.Is(err, os.ErrNotExist) {
		if token, err = Token(); err == nil {
			err = disk.AtomicWrite(filepath.Join(root, "clients", name), []byte(token))
		}
	}
	if err != nil {
		return err
	}
	path := filepath.Join(out, name+".colt")
	c := Client{Version, name, s.Address, s.Endpoints, s.RootPEM, token, s.Defaults, s.DNS}
	prior, err := LoadClient(path)
	switch {
	case err == nil && (prior.ClientID != name || prior.Token != token):
		return errors.New("profile output already contains a different identity")
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	default:
		return disk.WriteJSON(path, c)
	}
}

func savedToken(root, id string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "clients", id))
	if err != nil {
		return "", err
	}
	if !validToken(string(b)) {
		return "", errors.New("invalid stored credential")
	}
	return string(b), nil
}

func Authorized(root, id, token string) bool {
	if !disk.ValidLabel(id) || !validToken(token) {
		return false
	}
	saved, err := savedToken(root, id)
	return err == nil && subtle.ConstantTimeCompare([]byte(saved), []byte(token)) == 1
}

func Init(root, address, dns string, endpoints []Endpoint, defaults Defaults) error {
	if err := validate(address, dns, endpoints, defaults); err != nil {
		return err
	}
	release, err := disk.Lock(filepath.Join(root, ".profile-issue.lock"))
	if err != nil {
		return err
	}
	defer release()
	if _, err := LoadServer(root); err == nil {
		return errors.New("server is already initialized")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s, err := makeCertificate(address)
	if err != nil {
		return err
	}
	s.Version, s.Address, s.DNS, s.Endpoints, s.Defaults = Version, address, dns, endpoints, defaults
	return disk.WriteJSON(filepath.Join(root, "server.json"), s)
}

func makeCertificate(address string) (Server, error) {
	now := time.Now()
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	rootSerial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return Server{}, err
	}
	rootPublic, rootKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Server{}, err
	}
	root := &x509.Certificate{
		SerialNumber: rootSerial, Subject: pkix.Name{CommonName: "COLT isolated lab"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, rootPublic, rootKey)
	if err != nil {
		return Server{}, err
	}
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return Server{}, err
	}
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Server{}, err
	}
	leaf := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "COLT file fixture"},
		IPAddresses: []net.IP{net.ParseIP(address)},
		NotBefore:   now.Add(-time.Hour), NotAfter: root.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, root, public, rootKey)
	if err != nil {
		return Server{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Server{}, err
	}
	return Server{
		RootPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})),
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})),
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}, nil
}

// Package vpnprofile validates the portable subset of WireGuard used by COLT clients.
package vpnprofile

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const MaxBytes = 64 * 1024

type Config struct {
	Endpoint string
	values   map[string]string
}

var (
	hostLabel   = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$")
	clientLabel = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}$")
	ifaceKeys   = []string{"PrivateKey", "Address", "DNS", "ListenPort", "MTU"}
	peerKeys    = []string{"PublicKey", "PresharedKey", "AllowedIPs", "Endpoint", "PersistentKeepalive"}
)

// Parse accepts a single full-device peer and excludes executable wg-quick hooks.
func Parse(data []byte) (Config, error) {
	if len(data) == 0 || len(data) > MaxBytes {
		return Config{}, errors.New("choose a WireGuard profile up to 64 KiB")
	}
	values := make(map[string]string)
	allowed := map[string]string{}
	sections := map[string]bool{}
	section := ""
	s := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	s.Buffer(make([]byte, 4096), MaxBytes+1)
	for line := 1; s.Scan(); line++ {
		content, _, _ := strings.Cut(s.Text(), "#")
		content = strings.TrimSpace(content)
		if content == "" {
			continue
		}
		switch strings.ToLower(content) {
		case "[interface]":
			section, allowed = "interface", keySet(ifaceKeys)
		case "[peer]":
			section, allowed = "peer", keySet(peerKeys)
		default:
			key, value, found := strings.Cut(content, "=")
			name := allowed[strings.ToLower(strings.TrimSpace(key))]
			if !found || name == "" || strings.TrimSpace(value) == "" {
				return Config{}, fmt.Errorf("unsupported or invalid profile option on line %d", line)
			}
			value = strings.TrimSpace(value)
			if old, duplicate := values[name]; duplicate {
				switch name {
				case "Address", "DNS", "AllowedIPs":
					value = old + ", " + value
				default:
					return Config{}, fmt.Errorf("duplicate profile option on line %d", line)
				}
			}
			values[name] = value
			continue
		}
		if sections[section] {
			return Config{}, errors.New("choose a profile with one interface and one peer")
		}
		sections[section] = true
	}
	if err := s.Err(); err != nil {
		return Config{}, errors.New("could not read the WireGuard profile")
	}
	if !sections["interface"] || !sections["peer"] || !ValidKey(values["PrivateKey"]) || !ValidKey(values["PublicKey"]) {
		return Config{}, errors.New("the profile needs one WireGuard interface and one gateway key")
	}
	if psk := values["PresharedKey"]; psk != "" && !ValidKey(psk) {
		return Config{}, errors.New("the profile has an invalid preshared key")
	}
	for key, min := range map[string]int{"ListenPort": 0, "MTU": 1280, "PersistentKeepalive": 0} {
		if value, ok := values[key]; ok {
			n, err := strconv.ParseUint(value, 10, 16)
			if err != nil || n < uint64(min) {
				return Config{}, fmt.Errorf("the profile has an invalid %s", key)
			}
			values[key] = strconv.FormatUint(n, 10)
		}
	}
	addresses, err := prefixes(values["Address"])
	if err != nil {
		return Config{}, errors.New("the profile has an invalid tunnel address")
	}
	var v4, v6 bool
	for addr := range addresses {
		v4 = v4 || addr.Addr().Is4()
		v6 = v6 || addr.Addr().Is6()
	}
	if !v4 || !v6 {
		return Config{}, errors.New("the profile needs both IPv4 and IPv6 tunnel addresses")
	}
	routes, err := prefixes(values["AllowedIPs"])
	if err != nil || len(routes) != 2 || !routes[netip.MustParsePrefix("0.0.0.0/0")] || !routes[netip.MustParsePrefix("::/0")] {
		return Config{}, errors.New("the profile must route both IP families through the gateway")
	}
	for _, dns := range strings.Split(values["DNS"], ",") {
		addr, err := netip.ParseAddr(strings.TrimSpace(dns))
		if err != nil || addr.Zone() != "" || addr.Is4In6() {
			return Config{}, errors.New("the profile needs a valid DNS server address")
		}
	}
	host, portText, err := net.SplitHostPort(values["Endpoint"])
	port, portErr := strconv.ParseUint(portText, 10, 16)
	addr, addressErr := netip.ParseAddr(host)
	if err != nil || portErr != nil || port == 0 ||
		(addressErr != nil && !hostLabel.MatchString(host)) || (addressErr == nil && addr.Zone() != "") {
		return Config{}, errors.New("the profile needs a valid gateway address and port")
	}
	values["Endpoint"] = net.JoinHostPort(host, strconv.FormatUint(port, 10))

	return Config{Endpoint: values["Endpoint"], values: values}, nil
}

func keySet(keys []string) map[string]string {
	result := make(map[string]string, len(keys))
	for _, key := range keys {
		result[strings.ToLower(key)] = key
	}
	return result
}

func writeSection(out *strings.Builder, section string, keys []string, values map[string]string) {
	fmt.Fprintf(out, "[%s]\n", section)
	for _, key := range keys {
		if value, ok := values[key]; ok {
			fmt.Fprintf(out, "%s = %s\n", key, value)
		}
	}
}

func prefixes(values string) (map[netip.Prefix]bool, error) {
	result := map[netip.Prefix]bool{}
	for _, value := range strings.Split(values, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil || prefix.Addr().Is4In6() || result[prefix] {
			return nil, errors.New("invalid or duplicate prefix")
		}
		result[prefix] = true
	}
	return result, nil
}

func ValidKey(key string) bool {
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(raw) == 32 && base64.StdEncoding.EncodeToString(raw) == key
}

// Bytes returns a normalized configuration containing only validated options.
func (c Config) Bytes() []byte {
	var clean strings.Builder
	writeSection(&clean, "Interface", ifaceKeys, c.values)
	clean.WriteByte('\n')
	writeSection(&clean, "Peer", peerKeys, c.values)
	return []byte(clean.String())
}

// Network returns the validated address lists in profile order.
func (c Config) Network() (addresses, resolvers []netip.Addr, mtu int) {
	for _, value := range strings.Split(c.values["Address"], ",") {
		prefix := netip.MustParsePrefix(strings.TrimSpace(value))
		addresses = append(addresses, prefix.Addr())
	}
	for _, value := range strings.Split(c.values["DNS"], ",") {
		resolvers = append(resolvers, netip.MustParseAddr(strings.TrimSpace(value)))
	}
	mtu, _ = strconv.Atoi(c.values["MTU"])
	if mtu == 0 {
		mtu = 1280
	}
	return addresses, resolvers, mtu
}

// ProbeSettings contains secrets and goes only to an in-process WireGuard
// device. Use an ephemeral port and trigger a handshake even on idle peers.
func (c Config) ProbeSettings(endpoint netip.AddrPort) string {
	key := func(name string) string {
		data, _ := base64.StdEncoding.DecodeString(c.values[name])
		return hex.EncodeToString(data)
	}
	var settings strings.Builder
	fmt.Fprintf(&settings, "private_key=%s\npublic_key=%s\n", key("PrivateKey"), key("PublicKey"))
	if c.values["PresharedKey"] != "" {
		fmt.Fprintf(&settings, "preshared_key=%s\n", key("PresharedKey"))
	}
	fmt.Fprintf(&settings, "endpoint=%s\nallowed_ip=0.0.0.0/0\nallowed_ip=::/0\npersistent_keepalive_interval=25\n", endpoint)
	return settings.String()
}

func Read(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxBytes {
		return nil, errors.New("choose a regular profile file up to 64 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, errors.New("choose a profile file up to 64 KiB")
	}
	return data, nil
}

func Load(path string) (Config, error) {
	data, err := Read(path)
	if err != nil {
		return Config{}, err
	}
	return Parse(data)
}

// LoadCOLT reads the device-independent profile issued by the COLT server.
func LoadCOLT(path string) (Config, error) {
	data, err := Read(path)
	if err != nil {
		return Config{}, err
	}
	return ParseCOLT(data)
}

func ParseCOLT(data []byte) (Config, error) {
	var envelope struct {
		Kind      string `json:"kind"`
		Version   int    `json:"version"`
		Label     string `json:"label"`
		WireGuard string `json:"wireguard"`
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if len(data) > MaxBytes || json.Unmarshal(data, &envelope) != nil ||
		envelope.Kind != "colt-vpn" || envelope.Version != 1 || !clientLabel.MatchString(envelope.Label) {
		return Config{}, errors.New("choose a COLT VPN .colt profile")
	}
	return Parse([]byte(envelope.WireGuard))
}

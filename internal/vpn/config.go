// Package vpn provisions WireGuard gateways and exports aggregate traffic counters.
package vpn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

const DefaultState = ".colt-vpn"

var (
	deviceName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$")
	tunnelName = regexp.MustCompile("^[a-z][a-z0-9]{0,14}$")
	hostName   = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$")
)

type Settings struct {
	Interface string `json:"interface"`
	Egress    string `json:"egress"`
	Endpoint  string `json:"endpoint"`
	Port      uint16 `json:"port"`
	IPv4      string `json:"ipv4_subnet"`
	IPv6      string `json:"ipv6_subnet"`
	DNS       string `json:"dns"`
	IPv6Relay bool   `json:"ipv6_relay"`
}

type peer struct {
	Label  string `json:"label"`
	Key    string `json:"public_key"`
	Number uint8  `json:"number"`
}

type state struct {
	Settings
	Private string `json:"private_key"`
	Public  string `json:"public_key"`
	Peers   []peer `json:"peers"`
}

func (s Settings) validate() error {
	if !tunnelName.MatchString(s.Interface) || !deviceName.MatchString(s.Egress) || s.Interface == s.Egress {
		return errors.New("choose distinct VPN and egress interfaces, for example coltvpn and eth0")
	}
	host, portText, err := net.SplitHostPort(s.Endpoint)
	port, invalidPort := strconv.ParseUint(portText, 10, 16)
	if err != nil || invalidPort != nil || port == 0 || !validEndpointHost(host) || s.Port == 0 {
		return errors.New("pass a reachable VPN endpoint with a port, for example vpn.example.com:51820")
	}
	ipv4, err := netip.ParsePrefix(s.IPv4)
	if err != nil || !ipv4.Addr().Is4() || !ipv4.Addr().IsPrivate() || ipv4.Bits() != 24 || ipv4 != ipv4.Masked() {
		return errors.New("choose a private IPv4 /24 subnet, for example 10.203.16.0/24")
	}
	ipv6, err := netip.ParsePrefix(s.IPv6)
	if err != nil || !ipv6.Addr().Is6() || !ipv6.Addr().IsPrivate() || ipv6.Bits() != 64 || ipv6 != ipv6.Masked() {
		return errors.New("choose a private IPv6 /64 subnet")
	}
	if dns, err := netip.ParseAddr(s.DNS); err != nil || !dns.IsGlobalUnicast() || dns.IsPrivate() || dns.Is4In6() || dns.Zone() != "" || dns.Is6() && !s.IPv6Relay {
		return errors.New("choose a public DNS address reachable through the configured egress")
	}
	return nil
}

func validEndpointHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err == nil {
		return addr.IsGlobalUnicast() && addr.Zone() == ""
	}
	return hostName.MatchString(host)
}

func addressIn(prefix string, number uint8) netip.Addr {
	addr := netip.MustParsePrefix(prefix).Addr()
	if addr.Is4() {
		raw := addr.As4()
		raw[3] = number
		return netip.AddrFrom4(raw)
	}
	raw := addr.As16()
	raw[15] = number
	return netip.AddrFrom16(raw)
}

func readState(root string) (state, error) {
	var s state
	if err := disk.ReadJSON(filepath.Join(root, "vpn.json"), &s); err != nil {
		return s, err
	}
	if err := s.Settings.validate(); err != nil {
		return s, err
	}
	if !vpnprofile.ValidKey(s.Private) || !vpnprofile.ValidKey(s.Public) {
		return s, errors.New("invalid gateway key")
	}
	labels := map[string]bool{}
	addresses := map[uint8]bool{}
	keys := map[string]bool{s.Public: true}
	for _, p := range s.Peers {
		if !disk.ValidLabel(p.Label) || !vpnprofile.ValidKey(p.Key) || p.Number < 2 || p.Number > 254 ||
			labels[p.Label] || addresses[p.Number] || keys[p.Key] {
			return s, errors.New("invalid or duplicate VPN peer")
		}
		labels[p.Label], addresses[p.Number], keys[p.Key] = true, true, true
	}
	return s, nil
}

func Init(ctx context.Context, root string, settings Settings) error {
	if err := settings.validate(); err != nil {
		return err
	}
	release, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer release()
	destination := filepath.Join(root, "vpn.json")
	if _, err := os.Lstat(destination); err == nil {
		return errors.New("the VPN gateway is already initialized")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	private, public, err := keyPair(ctx)
	if err != nil {
		return err
	}
	return disk.WriteJSON(destination, state{Settings: settings, Private: private, Public: public, Peers: []peer{}})
}

func Enroll(ctx context.Context, root, label, destination string) error {
	if !disk.ValidLabel(label) || filepath.Ext(destination) != ".colt" {
		return errors.New("choose a client label and a private .colt output file")
	}
	release, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer release()
	s, err := readState(root)
	if err != nil {
		return err
	}
	taken := [256]bool{}
	for _, p := range s.Peers {
		if p.Label == label {
			return errors.New("a VPN peer already has this label")
		}
		taken[p.Number] = true
	}
	number := 2
	for number <= 254 && taken[number] {
		number++
	}
	if number > 254 {
		return errors.New("this VPN subnet has no free client addresses")
	}
	private, public, err := keyPair(ctx)
	if err != nil {
		return err
	}
	p := peer{Label: label, Key: public, Number: uint8(number)}
	profile := struct {
		Kind      string `json:"kind"`
		Version   int    `json:"version"`
		Label     string `json:"label"`
		WireGuard string `json:"wireguard"`
	}{"colt-vpn", 1, label, s.phoneConfig(p, private)}
	f, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	writeErr := json.NewEncoder(f).Encode(profile)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return errors.Join(err, os.Remove(destination))
	}
	s.Peers = append(s.Peers, p)
	if err := disk.WriteJSON(filepath.Join(root, "vpn.json"), s); err != nil {
		return errors.Join(err, os.Remove(destination))
	}
	return nil
}

func Revoke(root, label string) error {
	if !disk.ValidLabel(label) {
		return errors.New("choose a VPN client label")
	}
	release, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer release()
	s, err := readState(root)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(s.Peers, func(p peer) bool { return p.Label == label })
	if index < 0 {
		return errors.New("no VPN peer has this label")
	}
	s.Peers = slices.Delete(s.Peers, index, index+1)
	return disk.WriteJSON(filepath.Join(root, "vpn.json"), s)
}

func (s state) phoneConfig(p peer, private string) string {
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32, %s/128\nDNS = %s\nMTU = 1280\n\n"+
		"[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = %s\nPersistentKeepalive = 25\n",
		private, addressIn(s.IPv4, p.Number), addressIn(s.IPv6, p.Number), s.DNS, s.Public, s.Endpoint)
}

func (s state) interfaceConfig() []byte {
	var conf bytes.Buffer
	fmt.Fprintf(&conf, "[Interface]\nPrivateKey = %s\nListenPort = %d\n", s.Private, s.Port)
	for _, p := range s.Peers {
		fmt.Fprintf(&conf, "\n[Peer]\nPublicKey = %s\nAllowedIPs = %s/32, %s/128\n",
			p.Key, addressIn(s.IPv4, p.Number), addressIn(s.IPv6, p.Number))
	}
	return conf.Bytes()
}

func keyPair(ctx context.Context) (string, string, error) {
	raw, err := exec.CommandContext(ctx, "wg", "genkey").Output()
	if err != nil {
		return "", "", fmt.Errorf("wg genkey failed: %w", err)
	}
	cmd := exec.CommandContext(ctx, "wg", "pubkey")
	cmd.Stdin = bytes.NewReader(raw)
	pub, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("wg pubkey failed: %w", err)
	}
	private, public := strings.TrimSpace(string(raw)), strings.TrimSpace(string(pub))
	if !vpnprofile.ValidKey(private) || !vpnprofile.ValidKey(public) {
		return "", "", errors.New("WireGuard returned an invalid key")
	}
	return private, public, nil
}

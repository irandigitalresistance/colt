//go:build !windows && (!linux || android)

package diagnostics

import (
	"context"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func pingWindows(context.Context, string) *exec.Cmd { return nil }

func localNetwork() row {
	n := row{"transport": "unknown", "handover": "unknown"}
	if runtime.GOOS != "darwin" {
		return n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	output := func(bin string, args ...string) []string {
		b, _ := exec.CommandContext(ctx, bin, args...).Output()
		return strings.Split(string(b), "\n")
	}
	var name string
	for _, line := range output("/sbin/route", "-n", "get", "default") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), ": "); ok && k == "interface" {
			name = strings.TrimSpace(v)
		}
	}
	if name == "" {
		return n
	}
	n["ipv4_default"] = true
	if link, e := net.InterfaceByName(name); e == nil {
		n["mtu"] = link.MTU
	}
	if strings.HasPrefix(name, "utun") || strings.HasPrefix(name, "tun") {
		n["transport"] = "vpn"
	}
	var port string
	for _, line := range output("/usr/sbin/networksetup", "-listallhardwareports") {
		if strings.HasPrefix(line, "Hardware Port: ") {
			port = strings.ToLower(line)
		}
		if line == "Device: "+name {
			switch {
			case strings.Contains(port, "wi-fi"):
				n["transport"] = "wifi"
			case strings.Contains(port, "ethernet"):
				n["transport"] = "ethernet"
			default:
				n["transport"] = "other"
			}
		}
	}
	seen := map[string]bool{}
	v4, v6 := 0, 0
	for _, line := range output("/usr/sbin/scutil", "--dns") {
		if !strings.HasPrefix(strings.TrimSpace(line), "nameserver[") {
			continue
		}
		_, addr, _ := strings.Cut(line, " : ")
		if ip := net.ParseIP(addr); ip != nil && !seen[addr] {
			seen[addr] = true
			if ip.To4() != nil {
				v4++
			} else {
				v6++
			}
		}
	}
	if v4+v6 > 0 {
		n["dns_v4"], n["dns_v6"] = v4, v6
	}
	return n
}

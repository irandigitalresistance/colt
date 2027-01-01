//go:build linux && !android

package diagnostics

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func pingWindows(context.Context, string) *exec.Cmd { return nil }

func localNetwork() row {
	n := row{"transport": "unknown", "handover": "unknown"}
	routes, _ := os.ReadFile("/proc/net/route")
	for _, line := range strings.Split(string(routes), "\n") {
		values := strings.Fields(line)
		if len(values) < 8 || values[1] != "00000000" || values[7] != "00000000" {
			continue
		}
		name := values[0]
		link, e := net.InterfaceByName(name)
		if e != nil {
			continue
		}
		n["ipv4_default"], n["mtu"] = true, link.MTU
		_, wifi := os.Stat(filepath.Join("/sys/class/net", name, "wireless"))
		switch {
		case wifi == nil:
			n["transport"] = "wifi"
		case strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "wg"):
			n["transport"] = "vpn"
		case strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en"):
			n["transport"] = "ethernet"
		default:
			n["transport"] = "other"
		}
		break
	}
	if resolvers, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		v4, v6 := 0, 0
		for _, line := range strings.Split(string(resolvers), "\n") {
			words := strings.Fields(line)
			if len(words) < 2 || words[0] != "nameserver" {
				continue
			}
			if ip := net.ParseIP(words[1]); ip != nil {
				if ip.To4() != nil {
					v4++
				} else {
					v6++
				}
			}
		}
		n["dns_v4"], n["dns_v6"] = v4, v6
	}
	return n
}

package multipath

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Each pair is constructed from one typed entry, never from arbitrary engine JSON.
func (p Profile) options(r Route, key string) (obj, bool) {
	s, _ := find(r.ID)
	server := key != ""
	x := obj{"type": s.Protocol, "tag": s.ID}
	if s.ID == "bale" {
		return x, false
	}
	if server {
		x["listen"] = "0.0.0.0"
		x["listen_port"] = r.Port
	} else {
		x["server"] = p.Gateway.String()
		x["server_port"] = r.Port
	}
	tlsOpt := obj{"enabled": true, "certificate": p.Certificate}
	if server {
		tlsOpt["key"] = key
	} else {
		tlsOpt["server_name"] = ServerName
		if strings.HasPrefix(s.ID, echPrefix) {
			tlsOpt["min_version"] = "1.3"
			if s.Protocol == "naive" || s.Protocol == "masque" {
				x["ech_config"] = p.ECH
			} else {
				tlsOpt["ech"] = obj{"enabled": true, "config": p.ECH}
			}
		}
		if strings.HasPrefix(s.ID, socksPrefix) {
			x["detour"] = "local-socks"
			if s.Protocol == "shadowsocks" {
				x["network"] = "tcp"
			}
		}
	}
	user := obj{"name": p.Label}
	raw, _ := base64.StdEncoding.DecodeString(r.Secret)
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
	switch s.Protocol {
	case "naive":
		if !server {
			x["secret"] = r.Secret
			x["user"] = p.Label
			x["cert"] = p.Certificate
			return x, false
		}
		user = obj{"username": p.Label, "password": r.Secret}
		x["network"] = "tcp"
		if s.Variant == "h3" {
			x["network"] = "udp"
		}
	case "openconnect":
		return obj{"type": "openconnect", "tag": s.ID, "server": fmt.Sprintf("https://%s:%d", p.Gateway, r.Port), "cookie": "webvpn=" + r.Secret,
			"no_udp": true, "ipv6_disabled": true, "compression_disabled": true,
			"tls": obj{"server_name": ServerName, "system_trust_disabled": true, "certificate_authority": p.Certificate}}, true
	case "masque":
		x["secret"] = r.Secret
		x["cert"] = p.Certificate
		return x, false
	case "wireguard":
		if s.ID == "amneziawg-go" {
			return obj{"type": s.ID, "tag": s.ID, "gateway": p.Gateway, "route": r}, false
		}
		address, allowed := "10.251.10.2/32", "0.0.0.0/0"
		peer := obj{"public_key": r.Peer}
		if server {
			address, allowed = "10.251.10.1/24", "10.251.10.2/32"
		} else {
			peer["address"] = p.Gateway.String()
			peer["port"] = r.Port
		}
		peer["allowed_ips"] = []string{allowed}
		cfg := obj{"type": "wireguard", "tag": s.ID, "address": []string{address}, "private_key": r.Secret, "peers": []obj{peer}, "mtu": 1280, "workers": 1}
		if server {
			cfg["listen_port"] = r.Port
		}
		return cfg, true
	case "openvpn":
		x["network"] = s.Variant
		// Leave room for the encrypted outer datagram on lower-MTU links.
		// A full-size TUN packet can otherwise stall TCP while UDP echoes pass.
		if s.Variant == "udp" {
			x["mtu"] = 1200
		}
		delete(tlsOpt, "enabled")
		if server {
			x["type"] = "openvpn-server"
			address := "10.251.11.1/24"
			if s.Variant == "udp" {
				address = "10.251.12.1/24"
			}
			x["address"] = []string{address}
			x["users"] = []obj{{"username": p.Label, "password": r.Secret}}
			tlsOpt["verify_client_certificate"] = "none"
		} else {
			x["type"] = "openvpn-client"
			x["username"] = p.Label
			x["password"] = r.Secret
		}
		x["tls"] = tlsOpt
		return x, true
	case "ssh":
		x["user"] = p.Label
		x["password"] = r.Secret
		x["host_key"] = r.Peer
		return x, false
	case "shadowsocks":
		x["method"] = s.Variant
		x["password"] = r.Secret
		return x, false
	case "http":
		if server {
			user = obj{"username": p.Label, "password": r.Secret}
		} else {
			x["username"] = p.Label
			x["password"] = r.Secret
		}
	case "hysteria":
		x["up_mbps"] = 50
		x["down_mbps"] = 50
		if server {
			user["auth_str"] = r.Secret
		} else {
			x["auth_str"] = r.Secret
		}
	case "tuic":
		if server {
			user["uuid"] = uuid
			user["password"] = r.Secret
		} else {
			x["uuid"] = uuid
			x["password"] = r.Secret
		}
	case "vmess", "vless":
		if server {
			user["uuid"] = uuid
		} else {
			x["uuid"] = uuid
		}
	case "hysteria2", "trojan":
		if server {
			user["password"] = r.Secret
		} else {
			x["password"] = r.Secret
		}
	}
	if (s.Protocol == "vless" || s.Protocol == "vmess" || s.Protocol == "trojan") && s.Variant != "tls" {
		tr := obj{"type": s.Variant}
		switch s.Variant {
		case "ws", "http", "httpupgrade":
			tr["path"] = "/colt"
		case "grpc":
			tr["service_name"] = "colt"
		}
		x["transport"] = tr
	}
	if server {
		x["users"] = []obj{user}
	}
	x["tls"] = tlsOpt
	return x, false
}

const probeIP = "198.18.0.1"

func probePort(id string) int {
	for i, s := range pathSpecs {
		if s.ID == id {
			return 15000 + i
		}
	}
	return 0
}
func probeAddr(id string) string { return probeIP + ":" + strconv.Itoa(probePort(baseID(id))) }

func (s ServerConfig) serverOptions(port int) obj {
	var ins, eps, rules []obj
	for _, r := range s.Routes {
		if r.ID == "bale" || r.ID == "ssh" || r.ID == "connect-udp" {
			continue
		}
		if r.ID != "connect-ip" && r.ID != "openconnect" && r.ID != "amneziawg-go" {
			opt, isEP := s.options(r, s.Key)
			if sp, _ := find(r.ID); s.ECHKey != "" && supportsECH(sp) {
				opt["tls"].(obj)["ech"] = obj{"enabled": true, "key": s.ECHKey}
			}
			if isEP {
				eps = append(eps, opt)
			} else {
				ins = append(ins, opt)
			}
		}
		rules = append(rules, obj{"inbound": r.ID, "ip_cidr": probeIP + "/32", "port": probePort(r.ID), "override_address": "127.0.0.1", "override_port": port, "action": "route", "outbound": "egress"})
	}
	// No direct access to the machine, its management ports, or other networks
	// unless the server owner explicitly allows those destinations.
	rules = append(rules, obj{"ip_cidr": probeIP + "/32", "action": "reject"})
	if len(s.Allow) > 0 {
		rules = append(rules, obj{"ip_cidr": s.Allow, "action": "route", "outbound": "egress"})
	}
	rules = append(rules, obj{"action": "reject"})
	return obj{"inbounds": ins, "endpoints": eps, "outbounds": []obj{{"type": "direct", "tag": "egress"}}, "route": obj{"rules": rules, "final": "egress"}}
}

func (p Profile) clientOptions(inbound obj) obj {
	var tcp, udp []string
	var outs, eps []obj
	if p.LocalSOCKS {
		outs = append(outs, obj{"type": "socks", "tag": "local-socks", "server": "127.0.0.1", "server_port": 9050, "version": "5", "network": "tcp"})
	}
	for _, r := range p.Paths() {
		s, _ := find(r.ID)
		x, isEP := p.options(r, "")
		if isEP {
			eps = append(eps, x)
		} else {
			outs = append(outs, x)
		}
		if slices.Contains(s.networks(), "tcp") {
			tcp = append(tcp, r.ID)
		}
		if s.UDP {
			udp = append(udp, r.ID)
		}
	}
	groups := []obj{{"type": "block", "tag": "offline"}}
	for name, ids := range map[string][]string{"stream": tcp, "packet": udp} {
		groups = append(groups, obj{"type": "selector", "tag": name, "outbounds": append([]string{"offline"}, ids...), "interrupt_exist_connections": true})
	}
	route := obj{"final": "stream", "rules": []obj{{"network": "udp", "action": "route", "outbound": "packet"}}}
	cfg := obj{"outbounds": append(groups, outs...), "endpoints": eps, "route": route}
	if inbound != nil {
		cfg["inbounds"] = []obj{inbound}
		if inbound["type"] == "tun" {
			route["auto_detect_interface"] = true
		}
	}
	return cfg
}
func tunOptions(p Profile) obj {
	addresses := []string{"10.252.0.1/30", "fd8a:9a18:1234::1/126"}
	// Linux rejects any IPv6 assignment in IPv4-only network namespaces.
	// On dual-stack hosts keep the v6 route covered, including on read errors.
	if runtime.GOOS == "linux" {
		if flags, err := os.ReadFile("/proc/sys/net/ipv6/conf/all/disable_ipv6"); err == nil && strings.TrimSpace(string(flags)) == "1" {
			addresses = addresses[:1]
		}
	}
	return obj{"type": "tun", "tag": "device", "address": addresses, "mtu": 1280, "stack": "gvisor", "auto_route": true, "strict_route": true, "route_exclude_address": []netip.Prefix{netip.PrefixFrom(p.Gateway, 32)}, "dns_mode": "native", "dns_address": []netip.Addr{p.DNS}}
}

package diagnostics

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Bundled projection of the Android provider catalog. Never accept carrier
// names, SSIDs, addresses or arbitrary strings in a shareable diagnostic.
//
//go:embed operators.json
var operatorsJSON []byte
var operators = func() map[string][]string {
	var m map[string][]string
	if json.Unmarshal(operatorsJSON, &m) != nil {
		panic("invalid operator catalog")
	}
	return m
}()
var plmn = regexp.MustCompile("^[0-9]{5,6}$")

func sanitize(in row) row {
	out := row{"transport": "unknown", "handover": "unknown"}
	for key, allowed := range map[string]string{
		"transport": "unknown offline other vpn wifi ethernet cellular", "handover": "unknown changed stable", "private_dns": "active strict inactive", "radio": "2G 3G 4G 5G",
	} {
		if value, ok := in[key].(string); ok && slices.Contains(strings.Fields(allowed), value) {
			out[key] = value
		}
	}
	for _, k := range strings.Fields("validated captive metered roaming proxy ipv4_default ipv6_default") {
		if v, ok := in[k].(bool); ok {
			out[k] = v
		}
	}
	for k, upper := range map[string]int{"mtu": 65535, "dns_v4": 255, "dns_v6": 255, "up_kbps": 2147483647, "down_kbps": 2147483647} {
		f, ok := in[k].(float64)
		if i, yes := in[k].(int); yes {
			f, ok = float64(i), true
		}
		if ok && f >= 0 && f <= float64(upper) && f == float64(int(f)) && (f > 0 || strings.HasPrefix(k, "dns_")) {
			out[k] = int(f)
		}
	}
	if out["transport"] == "cellular" {
		if code, ok := in["plmn"].(string); ok && plmn.MatchString(code) && !strings.HasPrefix(code, "000") {
			out["plmn"] = code
		}
		if op, ok := in["operator"].(string); ok {
			if _, exists := operators[op]; exists {
				out["operator"] = op
			}
		}
	} else {
		delete(out, "radio")
		delete(out, "roaming")
	}
	return out
}

func extras(ctx context.Context, opt Options, gw netip.Addr, n row, start time.Time) []row {
	var result []row
	if n["transport"] == "vpn" || n["transport"] == "offline" || n["proxy"] == true || n["captive"] == true {
		return result
	}
	if opt.ISP {
		data := row{"measurement": "isp", "status": "unavailable"}
		if asn := lookup(ctx); asn != "" {
			data["asn"], data["status"] = asn, "measured"
			var matches []string
			for name, list := range operators {
				if slices.Contains(list, asn) {
					matches = append(matches, name)
				}
			}
			if len(matches) == 1 {
				data["isp"] = matches[0]
			}
		}
		data["offset_ms"] = time.Since(start).Milliseconds()
		result = append(result, data)
	}
	if opt.Echo && gw.Is4() && ctx.Err() == nil {
		data := echo(ctx, gw)
		data["offset_ms"] = time.Since(start).Milliseconds()
		result = append(result, data)
	}
	return result
}
func lookup(ctx context.Context) string {
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://ipwho.is/?fields=success,connection.asn", nil)
	res, err := c.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var reply struct {
		Success    bool
		Connection struct{ ASN uint32 }
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&reply) != nil || !reply.Success || reply.Connection.ASN == 0 {
		return ""
	}
	return "AS" + strconv.FormatUint(uint64(reply.Connection.ASN), 10)
}
func echo(ctx context.Context, ip netip.Addr) row {
	unavailable := row{"measurement": "gateway", "status": "unavailable"}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "android":
		cmd = exec.CommandContext(ctx, "/system/bin/ping", "-n", "-c", "3", "-W", "1", "-w", "5", ip.String())
	case "darwin":
		cmd = exec.CommandContext(ctx, "/sbin/ping", "-n", "-c", "3", "-W", "1000", ip.String())
	case "windows":
		cmd = pingWindows(ctx, ip.String())
	case "linux":
		cmd = exec.CommandContext(ctx, "/bin/ping", "-n", "-c", "3", "-W", "1", "-w", "5", ip.String())
	}
	if cmd == nil {
		return unavailable
	}
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	output, err := cmd.Output()
	if ctx.Err() != nil || (err != nil && len(output) == 0) {
		return unavailable
	}
	return parseEcho(string(output))
}

var ttlRE = regexp.MustCompile(`(?i)\bttl[= ]+([0-9]{1,3})\b`)
var msRE = regexp.MustCompile(`(?i)([0-9]+(?:[.,][0-9]+)?)\s*ms\b`)

func parseEcho(output string) row {
	data := row{"measurement": "gateway", "status": "no-reply", "sent": 3, "echoes": 0}
	var ttl, total int
	var replies []row
	for _, line := range strings.Split(output, "\n") {
		m := ttlRE.FindStringSubmatch(line)
		if len(m) == 0 || len(replies) == 3 {
			continue
		}
		t, _ := strconv.Atoi(m[1])
		if t < 1 || t > 255 {
			continue
		}
		if len(replies) == 0 {
			ttl = t
		} else if ttl != t {
			ttl = 0
		}
		reply := row{"ttl": t}
		if ms := msRE.FindStringSubmatch(line); len(ms) > 0 {
			v, _ := strconv.ParseFloat(strings.ReplaceAll(ms[1], ",", "."), 64)
			if v <= 6000 {
				reply["rtt_ms"] = int(v + 0.5)
				total += int(v + 0.5)
			}
		}
		replies = append(replies, reply)
	}
	if len(replies) > 0 {
		data["echoes"], data["status"], data["replies"] = len(replies), "measured", replies
		if total > 0 {
			data["mean_ms"] = total / len(replies)
		}
		for _, v := range []int{64, 128, 255} {
			if v >= ttl && v-ttl <= 48 {
				data["estimated_hops"], data["assumed_ttl"] = v-ttl, v
				break
			}
		}
	}
	return data
}

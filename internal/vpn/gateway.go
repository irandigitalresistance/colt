package vpn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
)

func Serve(ctx context.Context, root string, ready func()) (failure error) {
	if runtime.GOOS != "linux" {
		return errors.New("the VPN gateway runs on Linux or in the COLT VPN container")
	}
	release, err := disk.Lock(filepath.Join(root, ".gateway.lock"))
	if err != nil {
		return err
	}
	defer release()
	current, err := readState(root)
	if err != nil {
		return err
	}
	if err := requireForwarding(current.Settings); err != nil {
		return err
	}
	name := current.Interface
	table := "colt_" + name
	if _, err := run(ctx, nil, "ip", "link", "add", "dev", name, "type", "wireguard"); err != nil {
		return err
	}
	tableReady := false
	defer func() {
		_, err := run(context.Background(), nil, "ip", "link", "del", "dev", name)
		failure = errors.Join(failure, err)
		if tableReady {
			_, err := run(context.Background(), nil, "nft", "delete", "table", "inet", table)
			failure = errors.Join(failure, err)
		}
	}()
	if _, err := run(ctx, []byte(firewall(current.Settings, table)), "nft", "-f", "-"); err != nil {
		return err
	}
	tableReady = true
	if _, err := run(ctx, current.interfaceConfig(), "wg", "setconf", name, "/dev/stdin"); err != nil {
		return err
	}
	if _, err := run(ctx, nil, "ip", "address", "add", addressIn(current.IPv4, 1).String()+"/24", "dev", name); err != nil {
		return err
	}
	if current.IPv6Relay {
		if _, err := run(ctx, nil, "ip", "-6", "address", "add", addressIn(current.IPv6, 1).String()+"/64", "dev", name, "nodad"); err != nil {
			return err
		}
	}
	if _, err := run(ctx, nil, "ip", "link", "set", "dev", name, "mtu", "1280", "up"); err != nil {
		return err
	}

	started := time.Now().UTC()
	snapshot, err := collect(ctx, current, table, started)
	if err != nil {
		return err
	}
	if err := storeSnapshot(root, snapshot); err != nil {
		return err
	}
	defer func() {
		snapshot.State, snapshot.UpdatedAt = "stopped", time.Now().UTC()
		_ = storeSnapshot(root, snapshot)
	}()
	if ready != nil {
		ready()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		status := "running"
		next, err := readState(root)
		switch {
		case err != nil || next.Settings != current.Settings || next.Private != current.Private || next.Public != current.Public:
			status = "configuration-error"
		case !slices.Equal(next.Peers, current.Peers):
			if _, err := run(ctx, next.interfaceConfig(), "wg", "syncconf", name, "/dev/stdin"); err != nil {
				status = "configuration-error"
			} else {
				current = next
			}
		}
		if updated, err := collect(ctx, current, table, started); err == nil {
			snapshot = updated
			snapshot.State = status
			_ = storeSnapshot(root, snapshot)
		}
	}
}

func requireForwarding(s Settings) error {
	paths := []string{"/proc/sys/net/ipv4/ip_forward"}
	if s.IPv6Relay {
		paths = append(paths, "/proc/sys/net/ipv6/conf/all/forwarding")
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(data)) != "1" {
			return fmt.Errorf("enable Linux forwarding at %s in the gateway network namespace", path)
		}
	}
	_, err := run(context.Background(), nil, "ip", "link", "show", "dev", s.Egress)
	return err
}

func run(ctx context.Context, input []byte, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	output, err := cmd.Output()
	if err == nil {
		return output, nil
	}
	if exit, ok := err.(*exec.ExitError); ok && program != "wg" {
		// WireGuard may include a key from its configuration in a parse error.
		return nil, fmt.Errorf("%s %s: %s", program, args[0], strings.TrimSpace(string(exit.Stderr)))
	}
	return nil, fmt.Errorf("%s %s: %w", program, args[0], err)
}

func firewall(settings Settings, table string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "table inet %s {\n", table)
	for _, name := range counterNames {
		fmt.Fprintf(&out, " counter %s { }\n", name)
	}
	fmt.Fprintf(&out, " chain local_input { type filter hook input priority -10; policy accept; iifname %q drop; }\n",
		settings.Interface)
	fmt.Fprintf(&out, " chain relay { type filter hook forward priority -10; policy accept;\n"+
		"  iifname %q jump from_phone\n  oifname %q jump to_phone\n }\n", settings.Interface, settings.Interface)
	fmt.Fprintf(&out, " chain from_phone {\n  oifname != %q drop\n", settings.Egress)
	out.WriteString("  ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, " +
		"172.16.0.0/12, 192.0.0.0/24, 192.0.2.0/24, 192.168.0.0/16, 198.18.0.0/15, " +
		"198.51.100.0/24, 203.0.113.0/24, 224.0.0.0/4, 240.0.0.0/4 } drop\n")
	if settings.IPv6Relay {
		out.WriteString("  ip6 daddr != 2000::/3 reject with icmpv6 type no-route\n")
	} else {
		out.WriteString("  meta nfproto ipv6 reject with icmpv6 type no-route\n")
	}
	writeCounts(&out, "up", "dport")
	fmt.Fprintf(&out, " }\n chain to_phone {\n  iifname != %q drop\n  ct state != { established, related } drop\n",
		settings.Egress)
	writeCounts(&out, "down", "sport")
	fmt.Fprintf(&out, " }\n chain nat { type nat hook postrouting priority srcnat; policy accept;\n"+
		"  iifname %q oifname %q masquerade\n }\n}\n", settings.Interface, settings.Egress)
	return out.String()
}

func writeCounts(out *strings.Builder, direction, port string) {
	fmt.Fprintf(out, "  counter name all_%[1]s\n"+
		"  meta nfproto ipv4 counter name ipv4_%[1]s\n"+
		"  meta nfproto ipv6 counter name ipv6_%[1]s\n"+
		"  meta l4proto tcp counter name tcp_%[1]s\n"+
		"  meta l4proto udp counter name udp_%[1]s\n"+
		"  tcp %[2]s 443 counter name tcp443_%[1]s\n"+
		"  udp %[2]s 443 counter name udp443_%[1]s\n", direction, port)
}

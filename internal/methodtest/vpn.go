package methodtest

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/vpnprofile"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

const handshake = "WireGuard / UDP handshake"

// VPN runs a fresh authenticated handshake on a memory-only interface. Only
// diagnostic traffic enters this interface. The device VPN must be idle so
// the gateway never sees two competing endpoints for the same peer.
func VPN(ctx context.Context, cfg vpnprofile.Config) Report {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return observeVPN(ctx, cfg, nil)
}

// WatchVPN keeps the same isolated WireGuard device for repeated resolver
// checks. Only a failed initial handshake requires creating a new device.
func WatchVPN(ctx context.Context, cfg vpnprofile.Config, emit func(Report)) {
	for ctx.Err() == nil {
		failed := observeVPN(ctx, cfg, emit)
		if ctx.Err() != nil {
			return
		}
		emit(failed)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func observeVPN(ctx context.Context, cfg vpnprofile.Config, emit func(Report)) Report {
	report := NewReport()
	addresses, resolvers, mtu := cfg.Network()
	host, portText, _ := net.SplitHostPort(cfg.Endpoint)
	port, _ := strconv.ParseUint(portText, 10, 16)
	addr, err := netip.ParseAddr(host)
	if err != nil {
		start := time.Now()
		resolve, stop := context.WithTimeout(ctx, 4*time.Second)
		ips, err := net.DefaultResolver.LookupNetIP(resolve, "ip", host)
		stop()
		if err != nil || len(ips) == 0 {
			report.record("Gateway DNS", start, "Could not resolve the gateway name. Check the hostname and local DNS.")
			report.skip(handshake, "Gateway name unavailable.")
			testResolvers(ctx, &report, nil, resolvers)
			return report
		}
		addr = ips[0].Unmap()
		report.record("Gateway DNS", start, "")
	}

	start := time.Now()
	tun, network, err := netstack.CreateNetTUN(addresses, nil, mtu)
	if err != nil {
		report.record(handshake, start, "Could not prepare the test interface. Check the profile addresses.")
		testResolvers(ctx, &report, nil, resolvers)
		return report
	}
	wg := device.NewDevice(tun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer wg.Close()
	endpoint := netip.AddrPortFrom(addr, uint16(port))
	failure := startTunnel(ctx, wg, cfg.ProbeSettings(endpoint))
	report.record(handshake, start, failure)
	if failure != "" {
		testResolvers(ctx, &report, nil, resolvers)
		return report
	}
	for {
		tick, cancel := context.WithTimeout(ctx, 30*time.Second)
		testResolvers(tick, &report, network.DialContext, resolvers)
		cancel()
		if emit == nil || ctx.Err() != nil {
			return report
		}
		emit(report)
		select {
		case <-ctx.Done():
			return report
		case <-time.After(10 * time.Second):
		}
		report = NewReport()
	}
}

func startTunnel(ctx context.Context, wg *device.Device, settings string) string {
	if err := wg.IpcSet(settings); err != nil {
		return "WireGuard rejected the profile. Check the keys and endpoint."
	}
	if err := wg.Up(); err != nil {
		return "Could not open a local UDP socket. Check network permissions."
	}

	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				return "Test canceled."
			}
			return "No authenticated reply. Check peer enrollment, the server address, keys and UDP access."
		case <-tick.C:
			// The device was just created, so its first timestamp belongs to
			// this test. Never log the configuration returned by IpcGet.
			state, err := wg.IpcGet()
			if err != nil {
				return "Could not read the test tunnel state."
			}
			for line := range strings.SplitSeq(state, "\n") {
				if stamp, ok := strings.CutPrefix(line, "last_handshake_time_sec="); ok && stamp != "0" {
					return ""
				}
			}
		}
	}
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

func testResolvers(ctx context.Context, report *Report, dial dialFunc, resolvers []netip.Addr) {
	for i, resolver := range resolvers {
		prefix := ""
		if len(resolvers) > 1 {
			prefix = fmt.Sprintf("Resolver %d · ", i+1)
		}
		for _, method := range resolverMethods {
			label := prefix + method.label
			switch {
			case method.https() && httpsHost(resolver) == "":
				report.skip(label, "No known HTTPS service for this resolver.")
			case dial == nil:
				report.skip(label, "Requires a WireGuard handshake.")
			case ctx.Err() != nil:
				report.skip(label, "Test time limit reached or canceled.")
			default:
				start := time.Now()
				probe, stop := context.WithTimeout(ctx, 4*time.Second)
				err := method.check(probe, dial, resolver)
				report.record(label, start, explain(probe, err))
				stop()
			}
		}
	}
}

package diagnostics

import (
	"context"
	"golang.org/x/sys/windows"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

func pingWindows(ctx context.Context, ip string) *exec.Cmd {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, filepath.Join(system, "ping.exe"), "-n", "3", "-w", "1000", ip)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
func localNetwork() row {
	n := row{"transport": "unknown", "handover": "unknown"}
	size := uint32(16384)
	for i := 0; i < 3 && size >= uint32(unsafe.Sizeof(windows.IpAdapterAddresses{})) && size <= 1<<20; i++ {
		buf := make([]byte, size)
		head := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, head, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return n
		}
		best := ^uint32(0)
		for a := head; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || a.FirstGatewayAddress == nil || a.Ipv4Metric >= best {
				continue
			}
			best = a.Ipv4Metric
			t := map[uint32]string{6: "ethernet", 71: "wifi", 23: "vpn", 131: "vpn", 243: "cellular", 244: "cellular"}[a.IfType]
			if t == "" {
				t = "other"
			}
			v4, v6 := 0, 0
			for dns := a.FirstDnsServerAddress; dns != nil; dns = dns.Next {
				if ip := dns.Address.IP(); ip != nil {
					if ip.To4() != nil {
						v4++
					} else {
						v6++
					}
				}
			}
			n = row{"transport": t, "handover": "unknown", "mtu": int(a.Mtu), "dns_v4": v4, "dns_v6": v6}
		}
		break
	}
	return n
}

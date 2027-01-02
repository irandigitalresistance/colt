package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/irandigitalresistance/colt/internal/command"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/vpn"
)

func vpnCommand(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("colt-server vpn <methods|paths|init|enroll|enable-ech|pair-bale|unpair-bale|revoke|serve> [options]")
		return nil
	}
	flags := command.Flags("colt-server vpn " + args[0])
	root := flags.String("state", vpn.DefaultState, "private VPN gateway state directory")
	switch args[0] {
	case "methods":
		return command.Output("", multipath.Methods())
	case "paths":
		return command.Output("", multipath.PathMethods())
	case "enable-ech":
		label := flags.String("client", "", "existing enrolled client label")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		public, err := vpn.EnableECH(*root, *label)
		if err != nil {
			return err
		}
		_, err = fmt.Println(string(public))
		return err
	case "init":
		methods := flags.String("methods", "", "all or ordered comma-separated IDs for a v2 profile, empty for legacy WireGuard")
		allow := flags.String("allow", "", "permitted v2 destination IPv4 CIDRs, comma separated, empty for verification only")
		var settings vpn.Settings
		flags.StringVar(&settings.Endpoint, "endpoint", "", "gateway address and port, or IPv4 and first listener port with --methods")
		flags.StringVar(&settings.Interface, "interface", "coltvpn", "new WireGuard interface")
		flags.StringVar(&settings.Egress, "egress", "eth0", "Linux internet-facing interface")
		flags.StringVar(&settings.IPv4, "ipv4", "10.203.16.0/24", "private IPv4 VPN subnet")
		flags.StringVar(&settings.IPv6, "ipv6", "fd79:1d7f:c071::/64", "private IPv6 VPN subnet")
		flags.StringVar(&settings.DNS, "dns", "1.1.1.1", "DNS resolver reached through the VPN")
		flags.BoolVar(&settings.IPv6Relay, "ipv6-egress", false, "forward IPv6 on a gateway with working IPv6 internet access")
		port := flags.Uint("listen-port", 51820, "local WireGuard UDP port")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if *methods != "" {
			return vpn.InitMulti(*root, settings.Endpoint, settings.DNS, *methods, *allow)
		}
		if vpn.IsMulti(*root) || *allow != "" {
			return errors.New("use --methods for a multi-method gateway in a new directory")
		}
		if *port == 0 || *port > 65535 {
			return errors.New("choose a valid WireGuard listen port")
		}
		settings.Port = uint16(*port)
		return vpn.Init(ctx, *root, settings)
	case "enroll":
		label := flags.String("client", "phone", "unique client label")
		out := flags.String("output", "", "new .colt VPN profile file")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if vpn.IsMulti(*root) {
			return vpn.ChangeMulti(*root, *label, *out, false)
		}
		return vpn.Enroll(ctx, *root, *label, *out)
	case "pair-bale", "unpair-bale":
		client := flags.String("client", "", "enrolled client label")
		var grant string
		if args[0] == "pair-bale" {
			flags.StringVar(&grant, "grant", "", "private server meeting grant file")
		}
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if args[0] == "pair-bale" && grant == "" {
			return errors.New("pass a private server grant with --grant")
		}
		if err := vpn.PairMeeting(*root, *client, grant); err != nil {
			return err
		}
		fmt.Println("Updated the private BALE grant. Start or restart the gateway to apply it.")
		return nil
	case "revoke":
		label := flags.String("client", "", "client label to revoke")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if vpn.IsMulti(*root) {
			return vpn.ChangeMulti(*root, *label, "", true)
		}
		return vpn.Revoke(*root, *label)
	case "serve":
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if vpn.IsMulti(*root) {
			return vpn.ServeMulti(ctx, *root)
		}
		return vpn.Serve(ctx, *root, func() { fmt.Println("COLT WireGuard/UDP gateway ready") })
	default:
		return errors.New("choose vpn methods, init, enroll, pair-bale, unpair-bale, revoke or serve")
	}
}

func printVPN(s vpn.Snapshot) error {
	fmt.Printf("\nCOLT VPN %s  %s  %s :%d  IPv6 egress %t\n",
		s.State, s.UpdatedAt.Local().Format(time.RFC3339), s.Protocol, s.Port, s.IPv6Relay)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PEER\tRECEIVED BYTES\tSENT BYTES\tLATEST HANDSHAKE")
	for _, peer := range s.Peers {
		handshake := "-"
		if peer.LastExchange != nil {
			handshake = peer.LastExchange.Local().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", peer.Label, peer.Received, peer.Sent, handshake)
	}
	fmt.Fprintln(w, "\nFORWARDED PACKETS\tPACKETS\tBYTES")
	for _, counter := range s.Forwarded {
		fmt.Fprintf(w, "%s\t%d\t%d\n", counter.Name, counter.Packets, counter.Bytes)
	}
	return w.Flush()
}

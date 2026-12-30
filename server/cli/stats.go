package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/irandigitalresistance/colt/internal/command"
	"github.com/irandigitalresistance/colt/internal/transfer"
	"github.com/irandigitalresistance/colt/internal/vpn"
)

func stats(ctx context.Context, args []string) error {
	flags := command.Flags("colt-server stats")
	root := flags.String("state", "", "private server state directory")
	vpnMode := flags.Bool("vpn", false, "show VPN gateway metrics")
	watch := flags.Bool("watch", false, "show fresh snapshots as the server runs")
	interval := flags.Duration("interval", time.Second, "refresh interval")
	jsonOutput := flags.Bool("json", false, "write one JSON object per snapshot")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	if *interval < 250*time.Millisecond {
		return errors.New("choose a refresh interval of at least 250ms")
	}
	if *vpnMode {
		if *root == "" {
			*root = vpn.DefaultState
		}
		if vpn.IsMulti(*root) {
			return watchStats(ctx, *watch, *jsonOutput, *interval,
				func() (vpn.MultiSnapshot, error) { return vpn.ReadMultiStats(*root) },
				func(s vpn.MultiSnapshot) (time.Time, string) { return s.UpdatedAt, s.State }, printMulti)
		}
		return watchStats(ctx, *watch, *jsonOutput, *interval,
			func() (vpn.Snapshot, error) { return vpn.ReadStats(*root) },
			func(s vpn.Snapshot) (time.Time, string) { return s.UpdatedAt, s.State }, printVPN)
	}
	if *root == "" {
		*root = ".colt-server"
	}
	return watchStats(ctx, *watch, *jsonOutput, *interval,
		func() (transfer.ServerStats, error) { return transfer.ReadServerStats(*root) },
		func(s transfer.ServerStats) (time.Time, string) { return s.UpdatedAt, s.State }, printStats)
}

func printMulti(s vpn.MultiSnapshot) error {
	fmt.Printf("\nCOLT VPN  %s  %s\n", s.State, s.UpdatedAt.Local().Format(time.RFC3339))
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "CLIENT\tMETHOD\tTCP CHECKS\tUDP CHECKS\tTCP FLOWS\tUDP FLOWS")
	var clients []string
	for label := range s.Clients {
		clients = append(clients, label)
	}
	sort.Strings(clients)
	for _, label := range clients {
		for _, row := range s.Clients[label] {
			fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%d\t%d\n", label, row.Method, row.StreamChecks, row.PacketChecks, row.Streams, row.Packets)
		}
	}
	return table.Flush()
}

func watchStats[T any](ctx context.Context, watch, jsonOutput bool, interval time.Duration,
	read func() (T, error), identity func(T) (time.Time, string), display func(T) error) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	encoder := json.NewEncoder(os.Stdout)
	var last time.Time
	var lastState string
	for {
		snapshot, err := read()
		if err != nil && (!watch || !errors.Is(err, os.ErrNotExist)) {
			return err
		}
		updated, state := identity(snapshot)
		if err == nil && (!updated.Equal(last) || state != lastState) {
			if jsonOutput {
				err = encoder.Encode(snapshot)
			} else {
				err = display(snapshot)
			}
			if err != nil {
				return err
			}
			last, lastState = updated, state
		}
		if !watch {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func printStats(s transfer.ServerStats) error {
	fmt.Printf("\nCOLT server %s  %s  fixture %s (%s)  logs %.2f / %.2f MB\n",
		s.State, s.UpdatedAt.Local().Format(time.RFC3339), s.FaultMode, s.FaultPath,
		float64(s.Log.UsedBytes)/1e6, float64(s.Log.LimitBytes)/1e6)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "METHOD\tPORT\tPROTOCOLS\tREQUESTS\tACTIVE\tFAILED\tRETRIES\tUP BYTES\tDOWN BYTES\tDONE UP/DOWN")
	for _, row := range s.Methods {
		fmt.Fprintf(w, "%s\t%d\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d/%d\n",
			row.Method, row.Port, formatCounts(row.ObservedProtocols), row.Requests, row.InFlight,
			row.Failures, row.Retries, row.UploadBytes, row.DownloadBytes,
			row.CompletedUploads, row.CompletedDownloads)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, row := range s.Methods {
		fmt.Printf("%s  clients %s  HTTP %s  mean/max %.1f/%.1f ms  unavailable %d  integrity %d\n",
			row.Method, formatCounts(row.ClientKinds), formatCounts(row.Statuses),
			row.MeanMillis, row.MaxMillis, row.Unavailable, row.IntegrityFailures)
		fmt.Printf("  Operations %s\n", formatCounts(row.Operations))
	}
	return nil
}

func formatCounts(counts map[string]uint64) string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]string, 0, len(counts))
	for _, key := range keys {
		items = append(items, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ", ")
}

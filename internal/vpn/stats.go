package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
)

const snapshotFile = "vpn-stats.json"

var counterNames = []string{
	"all_up", "all_down", "ipv4_up", "ipv4_down", "ipv6_up", "ipv6_down",
	"tcp_up", "tcp_down", "udp_up", "udp_down", "tcp443_up", "tcp443_down", "udp443_up", "udp443_down",
}

type Counter struct {
	Name    string `json:"name"`
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

type PeerStats struct {
	Label        string     `json:"label"`
	Received     uint64     `json:"received_bytes"`
	Sent         uint64     `json:"sent_bytes"`
	LastExchange *time.Time `json:"latest_handshake,omitempty"`
}

type Snapshot struct {
	State     string      `json:"state"`
	StartedAt time.Time   `json:"started_at"`
	UpdatedAt time.Time   `json:"updated_at"`
	Protocol  string      `json:"protocol"`
	Port      uint16      `json:"port"`
	IPv6Relay bool        `json:"ipv6_relay"`
	Peers     []PeerStats `json:"peers"`
	Forwarded []Counter   `json:"forwarded"`
}

func ReadStats(root string) (Snapshot, error) {
	var s Snapshot
	err := disk.ReadJSON(filepath.Join(root, snapshotFile), &s)
	if err == nil && s.State != "stopped" && time.Since(s.UpdatedAt) > 5*time.Second {
		s.State = "stale"
	}
	return s, err
}

func storeSnapshot(root string, s Snapshot) error {
	return disk.WriteJSON(filepath.Join(root, snapshotFile), s)
}

func collect(ctx context.Context, cfg state, table string, started time.Time) (Snapshot, error) {
	stats := Snapshot{
		State: "running", StartedAt: started, UpdatedAt: time.Now().UTC(),
		Protocol: "WireGuard/UDP", Port: cfg.Port, IPv6Relay: cfg.IPv6Relay,
		Peers: make([]PeerStats, len(cfg.Peers)), Forwarded: make([]Counter, 0, len(counterNames)),
	}
	keys := make(map[string]*PeerStats, len(cfg.Peers))
	for i, p := range cfg.Peers {
		stats.Peers[i].Label = p.Label
		keys[p.Key] = &stats.Peers[i]
	}
	transfers, err := run(ctx, nil, "wg", "show", cfg.Interface, "transfer")
	if err != nil {
		return stats, err
	}
	for line := range strings.SplitSeq(string(transfers), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && keys[fields[0]] != nil {
			rx, rxErr := strconv.ParseUint(fields[1], 10, 64)
			tx, txErr := strconv.ParseUint(fields[2], 10, 64)
			if rxErr != nil || txErr != nil {
				return stats, errors.New("invalid WireGuard transfer counters")
			}
			keys[fields[0]].Received, keys[fields[0]].Sent = rx, tx
		}
	}
	handshakes, err := run(ctx, nil, "wg", "show", cfg.Interface, "latest-handshakes")
	if err != nil {
		return stats, err
	}
	for line := range strings.SplitSeq(string(handshakes), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && keys[fields[0]] != nil {
			unix, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return stats, errors.New("invalid WireGuard handshake time")
			}
			if unix != 0 {
				at := time.Unix(unix, 0).UTC()
				keys[fields[0]].LastExchange = &at
			}
		}
	}
	firewallData, err := run(ctx, nil, "nft", "-j", "list", "counters", "table", "inet", table)
	if err != nil {
		return stats, err
	}
	var rules struct {
		Entries []struct {
			Counter *Counter `json:"counter"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(firewallData, &rules); err != nil {
		return stats, err
	}
	counters := make(map[string]Counter, len(counterNames))
	for _, item := range rules.Entries {
		if item.Counter != nil {
			counters[item.Counter.Name] = *item.Counter
		}
	}
	for _, name := range counterNames {
		count, exists := counters[name]
		if !exists {
			return stats, errors.New("missing gateway traffic counter")
		}
		stats.Forwarded = append(stats.Forwarded, count)
	}
	return stats, nil
}

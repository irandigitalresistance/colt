package diagnostics

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/irandigitalresistance/colt/internal/multipath"
)

const MaxBytes = 2_000_000

var filename = regexp.MustCompile(`^COLT-Diagnostics-[0-9]{8}-[0-9]{6}-[a-f0-9]{32}\.zip$`)

func List(dir string) []string {
	files, _ := os.ReadDir(dir)
	var paths []string
	for _, f := range files {
		if filename.MatchString(f.Name()) && f.Type().IsRegular() {
			paths = append(paths, filepath.Join(dir, f.Name()))
		}
	}
	slices.Reverse(paths)
	return paths
}
func Delete(dir, path string) error {
	if !slices.Contains(List(dir), path) {
		return errors.New("select an existing diagnostics ZIP")
	}
	return os.Remove(path)
}

func stats(samples []multipath.Sample, end int64) row {
	first := samples[0]
	if first.Skipped() && len(samples) == 1 {
		return row{"method": first.Method, "protocol": first.Protocol, "mode": "unknown", "status": "skipped", "reason": first.Result, "checks": 1, "verified": 0, "failures": 0, "verified_reuses": 0, "sent_bytes": 0, "received_bytes": 0, "drops": 0, "recoveries": 0}
	}
	mode := "unknown"
	var rtt []int64
	var total, jitter, down, longest int64
	var failures, drops, recovered, reused, tx, rx int
	firstFailure, gap, firstDrop := int64(-1), int64(-1), int64(-1)
	var previous int64
	for _, s := range samples {
		tx += s.Sent
		rx += s.Received
		if s.Mode != "unknown" {
			mode = s.Mode
		}
		if s.Result != "ok" {
			failures++
			if firstFailure < 0 {
				firstFailure = s.Offset
			}
			if gap < 0 {
				gap = s.Offset
				if len(rtt) > 0 {
					drops++
					if firstDrop < 0 {
						firstDrop = gap
					}
				}
			}
			continue
		}
		if gap >= 0 {
			if len(rtt) > 0 {
				recovered++
			}
			delta := s.Offset + s.MS - gap
			down += delta
			longest = max(longest, delta)
			gap = -1
		}
		if s.Reused {
			reused++
		}
		if len(rtt) > 0 {
			jitter += max(s.MS-previous, previous-s.MS)
		}
		previous = s.MS
		total += s.MS
		rtt = append(rtt, s.MS)
	}
	if gap >= 0 {
		down += end - gap
		longest = max(longest, end-gap)
	}
	status := "stable"
	switch {
	case len(rtt) == 0:
		status = "unavailable"
	case gap >= 0:
		status = "ended-failing"
	case drops > 0:
		status = "recovered"
	case failures > 0:
		status = "late-start"
	case len(samples) < 2:
		status = "single-sample"
	}
	out := row{"method": first.Method, "protocol": first.Protocol, "mode": mode, "status": status, "checks": len(samples), "verified": len(rtt), "failures": failures, "verified_reuses": reused, "sent_bytes": tx, "received_bytes": rx, "drops": drops, "recoveries": recovered, "estimated_down_ms": down, "longest_gap_ms": longest, "observed_ms": samples[len(samples)-1].Offset - first.Offset}
	if firstFailure >= 0 {
		out["first_failure_ms"] = firstFailure
	}
	if firstDrop >= 0 {
		out["first_drop_ms"] = firstDrop
	}
	if len(rtt) > 0 {
		third := max(1, len(rtt)/3)
		mean := func(a []int64) int64 {
			var n int64
			for _, v := range a {
				n += v
			}
			return n / int64(len(a))
		}
		if len(rtt) >= 6 {
			out["early_mean_ms"] = mean(rtt[:third])
			out["late_mean_ms"] = mean(rtt[len(rtt)-third:])
		}
		slices.Sort(rtt)
		out["mean_ms"] = total / int64(len(rtt))
		out["p50_ms"] = rtt[(len(rtt)-1)/2]
		out["p95_ms"] = rtt[(len(rtt)*95+99)/100-1]
		if len(rtt) > 1 {
			out["mean_abs_change_ms"] = jitter / int64(len(rtt)-1)
		}
	}
	return out
}

func (r *run) build(elapsed int64, partial bool) (map[string][]byte, error) {
	start := r.start.UnixMilli()
	sort.SliceStable(r.samples, func(i, j int) bool { return r.samples[i].Offset < r.samples[j].Offset })
	var events, methods, traffic []row
	projectionTrimmed := false
	event := func(at int64, kind string, fields row) {
		fields["v"], fields["mono_ms"], fields["utc_ms"], fields["kind"] = 1, at, start+at, kind
		events = append(events, fields)
	}
	for _, s := range r.system {
		data := maps.Clone(s)
		delete(data, "offset_ms")
		event(s["offset_ms"].(int64), "system", data)
	}
	for _, n := range r.access {
		data := maps.Clone(n)
		delete(data, "offset_ms")
		event(n["offset_ms"].(int64), "network", data)
	}
	for _, v := range r.extra {
		data := row{}
		for _, k := range strings.Fields("asn isp sent echoes mean_ms assumed_ttl estimated_hops") {
			if x, ok := v[k]; ok {
				data[k] = x
			}
		}
		if len(data) > 0 {
			event(v["offset_ms"].(int64), "optional", data)
		}
	}
	grouped := map[string][]multipath.Sample{}
	var timeline, failures bytes.Buffer
	var tx, rx, outgoing, incoming, lastTx, lastRx, failed, skipped int
	var prev int64
	window := func(at int64) {
		length := max(int64(1), at-prev)
		counters := row{"tx": tx, "rx": rx, "sent": outgoing, "received": incoming, "window_ms": length, "duration_ms": at, "up_bps": int64(tx-lastTx) * 8000 / length, "down_bps": int64(rx-lastRx) * 8000 / length}
		event(at, "traffic", counters)
		traffic = append(traffic, counters)
		lastTx, lastRx, prev = tx, rx, at
	}
	for _, s := range r.samples {
		k := s.Method + "/" + s.Protocol
		grouped[k] = append(grouped[k], s)
		for s.Offset >= prev+10000 {
			window(prev + 10000)
		}
		tx += s.Sent
		rx += s.Received
		if s.Sent > 0 {
			outgoing++
		}
		if s.Received > 0 {
			incoming++
		}
		role := "candidate"
		if s.Reused {
			role = "active"
		} else if s.Session > 1 && s.Mode != "single-echo" {
			role = "retry"
		}
		// Keep the full record in timeline and health-checks. The older
		// simulator schema rejects unfamiliar IDs even on otherwise valid ZIPs.
		if strings.HasPrefix(s.Method, "ech-") || strings.HasPrefix(s.Method, "socks-") {
			projectionTrimmed = true
		} else {
			event(s.Offset, "health", row{"method": s.Method, "protocol": s.Protocol, "role": role, "count": 1, "result": s.Result, "mean_ms": s.MS, "max_ms": s.MS, "age_ms": 0})
		}
		json.NewEncoder(&timeline).Encode(s)
		if s.Skipped() {
			skipped++
		} else if s.Result != "ok" {
			failed++
			json.NewEncoder(&failures).Encode(s)
		}
	}
	window(elapsed)
	sort.SliceStable(events, func(i, j int) bool { return events[i]["utc_ms"].(int64) < events[j]["utc_ms"].(int64) })
	var summary strings.Builder
	fmt.Fprintf(&summary, "COLT diagnostics %s · %s UTC\n%d configured methods · %d paths · %d checks · %d failed · %d skipped · %d s · partial %t\n%d bytes sent · %d received (test payload only)\n\n", r.id, r.start.UTC().Format("2006-01-02 15:04:05"), len(r.methods), len(grouped), len(r.samples), failed, skipped, elapsed/1000, partial, tx, rx)
	summary.WriteString("Stream and datagram checks reuse a logical connection. Single-echo checks reconnect to an older gateway. A failed check is not evidence of intentional blocking.\n\n")
	for _, key := range slices.Sorted(maps.Keys(grouped)) {
		m := stats(grouped[key], elapsed)
		methods = append(methods, m)
		fmt.Fprintf(&summary, "%s · %s · %s · %v/%v verified · %v drops · %v recoveries", key, m["mode"], m["status"], m["verified"], m["checks"], m["drops"], m["recoveries"])
		if v, ok := m["reason"]; ok {
			fmt.Fprintf(&summary, " · %v", v)
		}
		if v, ok := m["first_drop_ms"]; ok {
			fmt.Fprintf(&summary, " · first drop at %v ms", v)
		}
		if v, ok := m["p95_ms"]; ok {
			fmt.Fprintf(&summary, " · p95 %v ms", v)
		}
		summary.WriteString("\n")
	}
	projection := row{"schema": "colt-live/v1", "report_id": r.id, "app_version": Version, "events": events, "generated_utc_ms": start + elapsed, "truncated": partial || projectionTrimmed}
	meta := row{"report_id": r.id, "app_version": Version, "started_utc_ms": start, "duration_ms": elapsed, "requested_ms": r.duration.Milliseconds(), "partial": partial, "checks": len(r.samples), "failed": failed, "skipped": skipped, "sent_bytes": tx, "received_bytes": rx, "configured": r.methods, "legacy": r.legacy}
	files := map[string][]byte{"summary.txt": []byte(summary.String()), "timeline.jsonl": timeline.Bytes(), "errors.jsonl": failures.Bytes()}
	for k, v := range map[string]any{
		"simulator-feedback": projection, "summary": meta, "methods": methods, "traffic": traffic,
		"connection": row{"measurements": r.extra, "isp_scope": "one optional ASN lookup of the access network", "hops": "estimated return path from consistent reply TTL only"},
		"network":    r.access, "health-checks": r.samples, "dns": row{"resolver_checks": r.dns, "configuration": "address-family counts in network.json"},
		"android-system": row{"collected": len(r.system) > 0, "observations": r.system},
		"manifest":       row{"mode": "active-stability", "schema": "colt-live/v1", "timing": "offset_ms is relative to start. elapsed_ms includes setup on new sessions. Gaps are estimates between samples.", "traffic": "Synthetic application payloads only. Legacy resolver checks have no byte counters. No device traffic, packet contents, addresses or credentials.", "legacy": "wg-resolvers is one WireGuard tunnel with repeated resolver rounds."},
	} {
		body, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		files[k+".json"] = body
	}
	return files, nil
}

func (r *run) save(dir string, elapsed int64, partial bool) (string, error) {
	files, err := r.build(elapsed, partial)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	size := 0
	for _, name := range slices.Sorted(maps.Keys(files)) {
		body := files[name]
		size += len(body)
		if size > 11_000_000 || len(body) > 2_500_000 {
			return "", errors.New("report exceeds simulator limit")
		}
		entry, err := z.Create(name)
		if err != nil {
			return "", err
		}
		if _, err = entry.Write(body); err != nil {
			return "", err
		}
	}
	if z.Close() != nil || buf.Len() > MaxBytes {
		return "", errors.New("report exceeds ZIP limit")
	}
	path := filepath.Join(dir, "COLT-Diagnostics-"+r.start.UTC().Format("20060102-150405")+"-"+r.id+".zip")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".report-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(buf.Bytes())
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return "", err
	}
	kept := 1
	for _, old := range List(dir) {
		if old == path {
			continue
		}
		if kept >= 3 {
			_ = os.Remove(old)
		} else {
			kept++
		}
	}
	return path, nil
}

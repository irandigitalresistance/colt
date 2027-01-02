package diagnostics

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/meettest"
	"github.com/irandigitalresistance/colt/internal/multipath"
)

func TestDropsAndRecovery(t *testing.T) {
	var rows []multipath.Sample
	for i, result := range []string{"timeout", "ok", "ok", "reset", "timeout", "ok", "timeout"} {
		rows = append(rows, multipath.Sample{Result: result, Offset: int64(i * 10000), MS: 20, Mode: "stream"})
	}
	got := stats(rows, 70000)
	if got["drops"] != 2 || got["recoveries"] != 1 || got["first_drop_ms"] != int64(30000) || got["status"] != "ended-failing" || got["longest_gap_ms"] != int64(20020) {
		t.Fatal(got)
	}
}
func TestNetworkAllowlist(t *testing.T) {
	n := sanitize(row{"transport": "wifi", "operator": "mci", "plmn": "43211", "ssid": "private", "gateway": "private", "private_dns": "strict", "dns_v4": 2, "mtu": 1280, "roaming": true})
	body, _ := json.Marshal(n)
	if len(n) != 5 || strings.Contains(string(body), "43211") || n["operator"] != nil {
		t.Fatal(n)
	}
	m := parseEcho("64 bytes from private ttl=55 time=13.2 ms\nReply time<1ms TTL=55")
	if m["estimated_hops"] != 9 || m["echoes"] != 2 {
		t.Fatal(m)
	}
	if parseEcho("ttl=54 time=2 ms\nttl=56 time=2 ms")["estimated_hops"] != nil {
		t.Fatal("mixed TTLs")
	}
}
func TestBoundedArchive(t *testing.T) {
	dir := t.TempDir()
	r := run{start: time.Now(), id: strings.Repeat("a", 32), duration: 10 * time.Minute}
	for _, m := range multipath.PathMethods() {
		r.methods = append(r.methods, m.ID)
		for _, n := range []string{"tcp", "udp"} {
			if n == "udp" && !m.UDP || n == "tcp" && strings.HasSuffix(m.ID, "connect-udp") {
				continue
			}
			for i := 1; i <= 61; i++ {
				r.samples = append(r.samples, multipath.Sample{Method: m.ID, Protocol: n, Seq: i, Offset: int64((i - 1) * 10000), MS: 4000, DialMS: 3000, Mode: "single-echo", Stage: "certificate", Result: "timeout", Session: i, Sent: 4096, Received: 4096})
			}
		}
	}
	if _, err := r.save(dir, 604000, false); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		r.samples = r.samples[:1]
		r.id = strings.Repeat(string(rune('a'+i)), 32)
		if _, err := r.save(dir, 4000, true); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, "other.zip")
	os.WriteFile(other, nil, 0600)
	paths := List(dir)
	if len(paths) != 3 || Delete(dir, other) == nil || Delete(dir, paths[0]) != nil || len(List(dir)) != 2 {
		t.Fatal(paths)
	}
}
func TestInvalid(t *testing.T) {
	for _, minutes := range []int{-1, 0, 1, 6, 9, 10, 12} {
		if _, err := Run(t.Context(), nil, t.TempDir(), Options{Minutes: minutes}); err == nil {
			t.Fatal(minutes)
		}
	}
}
func TestPackage(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	duration := 1200 * time.Millisecond
	dir := t.TempDir()
	ids := []string{"https-connect"}
	if output := os.Getenv("COLT_PACKAGE_TEST"); output != "" {
		duration = 5 * time.Minute
		dir = output
		ids = multipath.IDs()
		if !meettest.Enabled() {
			ids = slices.DeleteFunc(ids, func(id string) bool { return id == "bale" })
		}
	}
	p, cfg, err := multipath.Issue("private-fixture", addr, addr, 50635, ids, nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, sc := meettest.Pair(t, "private-fixture")
	server, err := multipath.Listen(sc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	raw, _ := json.Marshal(p)
	opt := Options{Network: func() string {
		return `{"transport":"cellular","operator":"mci","plmn":"43211","radio":"4G","system":{"power_save":false,"doze":false,"interactive":true,"exempt":false},"ssid":"secretvalue"}`
	}}
	path, err := generate(cc, raw, dir, opt, duration)
	if err != nil {
		t.Fatal(err)
	}
	file, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if len(file.File) != 13 {
		t.Fatal("incorrect ZIP structure")
	}
	for _, f := range file.File {
		member, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(member)
		member.Close()
		if e != nil {
			t.Fatal(e)
		}
		for _, value := range []string{"secretvalue", p.Label, p.Gateway.String(), p.Routes[0].Secret, "BEGIN CERTIFICATE"} {
			if bytes.Contains(b, []byte(value)) {
				t.Fatal("unexpected data in", f.Name)
			}
		}
		if f.Name == "methods.json" {
			var methods []row
			if json.Unmarshal(b, &methods) != nil || len(methods) < len(ids) {
				t.Fatal("missing methods")
			}
			for _, m := range methods {
				if m["status"] != "stable" || m["verified_reuses"].(float64) < 1 {
					t.Error(m)
				}
			}
			t.Log("verified", len(methods), "paths")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opt.Progress = func(v string) {
		if strings.Contains(v, "sampled") {
			cancel()
		}
	}
	partial, e := generate(ctx, raw, t.TempDir(), opt, time.Minute)
	if e != nil || partial == "" {
		t.Fatal(e)
	}
}

func TestMissingGrantIsSkipped(t *testing.T) {
	r := run{start: time.Now(), id: strings.Repeat("a", 32), duration: 5 * time.Minute, methods: []string{"bale"}}
	for _, network := range []string{"tcp", "udp"} {
		r.samples = append(r.samples, multipath.Sample{Method: "bale", Protocol: network, Mode: "unknown", Result: "meeting-required", Stage: "open", Session: 1, Seq: 1})
	}
	files, err := r.build(1000, false)
	if err != nil {
		t.Fatal(err)
	}
	var summary struct{ Failed, Skipped int }
	if json.Unmarshal(files["summary.json"], &summary) != nil || summary.Failed != 0 || summary.Skipped != 2 || !bytes.Contains(files["summary.txt"], []byte("meeting-required")) {
		t.Fatal("missing grant counted as a failure")
	}
}

func TestLegacyProjectionKeepsExtendedTimeline(t *testing.T) {
	r := run{start: time.Now(), id: strings.Repeat("a", 32), duration: 5 * time.Minute}
	for _, id := range []string{"https-connect", "ech-https-connect", "socks-https-connect"} {
		r.methods = append(r.methods, id)
		r.samples = append(r.samples, multipath.Sample{Method: id, Protocol: "tcp", Offset: 4, Seq: 1, Session: 1, Mode: "stream", Result: "ok", MS: 5, Sent: 512, Received: 512})
	}
	files, err := r.build(1000, false)
	if err != nil {
		t.Fatal(err)
	}
	var legacy struct {
		Truncated bool
		Events    []struct{ Method string }
	}
	if err = json.Unmarshal(files["simulator-feedback.json"], &legacy); err != nil || !legacy.Truncated {
		t.Fatalf("expected marked partial projection, got %v", err)
	}
	var ids []string
	for _, event := range legacy.Events {
		if event.Method != "" {
			ids = append(ids, event.Method)
		}
	}
	if !slices.Equal(ids, []string{"https-connect"}) {
		t.Fatalf("unexpected legacy methods %v", ids)
	}
	for _, id := range r.methods {
		if !bytes.Contains(files["timeline.jsonl"], []byte(id)) || !bytes.Contains(files["methods.json"], []byte(id)) {
			t.Fatalf("missing %s from full report", id)
		}
	}
}

//go:build with_gvisor

package multipath

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/meettest"
)

func TestRoundtrip(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	addr := netip.MustParseAddr("127.0.0.1")
	p, s, err := Issue("sample", addr, addr, 48020, integrationIDs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, sc := meettest.Pair(t, "sample")
	server, err := Listen(sc, s)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	c, err := open(cc, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, id := range integrationIDs() {
		item, _ := find(id)
		t.Run(item.ID, func(t *testing.T) {
			for _, n := range item.networks() {
				timeout := 2 * time.Second
				if item.ID == "bale" {
					timeout = 8 * time.Second
				}
				ctx, stop := context.WithTimeout(t.Context(), timeout)
				if err := c.check(ctx, item.ID, n); err != nil {
					t.Errorf("%s %s: %v", item.ID, n, err)
				}
				stop()
			}
		})
	}
	if !t.Failed() {
		for _, row := range server.Stats() {
			t.Run("counters-"+row.Method, func(t *testing.T) {
				spec, _ := find(row.Method)
				if (row.StreamChecks > 0) != slices.Contains(spec.networks(), "tcp") || (row.PacketChecks > 0) != spec.UDP || row.Packets != 0 || row.Streams != 0 {
					t.Errorf("incorrectly classified diagnostics: %+v", row)
				}
			})
		}
	}
}

func TestAllDoesNotHideFailure(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	ids := []string{"https-connect", "ssh", "connect-udp"}
	p, cfg, e := Issue("sample", addr, addr, 48100, ids, nil)
	if e != nil {
		t.Fatal(e)
	}
	srv, e := Listen(t.Context(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	p.Routes[0].Secret = p.Routes[1].Secret
	report, e := TestAll(t.Context(), p)
	if e != nil || report.Failed != 1 || report.Passed != 2 || report.Skipped != 0 || len(report.Results) != 3 || report.Results[0].Outcome != "failed" {
		t.Fatalf("incorrect diagnostic result: %v, %v", report, e)
	}
	data, _ := json.Marshal(report)
	for i, r := range p.Routes {
		if report.Results[i].Method != r.ID || bytes.Contains(data, []byte(r.Secret)) {
			t.Fatal("incorrect or unsafe result")
		}
		spec, _ := find(r.ID)
		row := report.Results[i]
		if len(row.Payloads) != len(spec.networks()) {
			t.Fatalf("missing payload observations for %s", r.ID)
		}
		for j, item := range row.Payloads {
			if item.Network != spec.networks()[j] || item.Millis < 0 || item.Millis > row.Millis ||
				(item.Outcome == "verified") != (row.Outcome == "passed") {
				t.Fatalf("unexpected payload result for %s: %+v", r.ID, item)
			}
		}
	}
	if bytes.Contains(data, []byte("127.0.0.1")) {
		t.Fatal("reported a private endpoint")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, _ := TestAll(ctx, p)
	if result.Skipped != len(ids) {
		t.Fatal("canceled methods must be explicitly marked")
	}
}

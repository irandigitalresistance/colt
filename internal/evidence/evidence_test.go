package evidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/irandigitalresistance/colt/internal/experiment"
)

func TestTimingBoundaryAndClockContinuity(t *testing.T) {
	a := Event{Attempt: 1, Source: "clock-a", Method: "https-h1", ClockNS: 1000000000}
	b := Event{Attempt: 2, Source: "clock-a", Method: "https-h2", ClockNS: a.ClockNS + 1999999999}
	if r := recovery(a, b, "path-loss", nil); r.Timing != "met" || *r.PauseMS != 1999 {
		t.Fatalf("under target got %+v", r)
	}
	b.ClockNS++
	if r := recovery(a, b, "path-loss", nil); r.Timing != "missed" || *r.PauseMS != 2000 {
		t.Fatalf("exactly two seconds got %+v", r)
	}
	if r := recovery(a, b, "shutdown", nil); r.Timing != "inconclusive" || r.PauseMS == nil || r.RestoredMaxMS != nil {
		t.Fatalf("shutdown used an unobserved restoration time: %+v", r)
	}
	b.Source = "other-clock"
	if r := recovery(a, b, "client-restart", nil); r.Timing != "inconclusive" || r.PauseMS != nil {
		t.Fatalf("restart used unrelated clocks: %+v", r)
	}
}

func TestBoundedRestorationTiming(t *testing.T) {
	a := Event{Attempt: 1, Source: "clock-a", Method: "https-h1", ClockNS: 1000000000, WallMS: 10000}
	b := Event{Attempt: 3, Source: "clock-a", Method: "https-h2", ClockNS: 5300000000, WallMS: 14300}
	w := &Restoration{EarliestMS: 13000, LatestMS: 13200}
	if r := recovery(a, b, "shutdown", w); r.Timing != "met" || *r.RestoredMinMS != 1095 || *r.RestoredMaxMS != 1305 {
		t.Fatalf("unexpected restoration timing: %+v", r)
	}
	w.EarliestMS = 12100
	if r := recovery(a, b, "shutdown", w); r.Timing != "inconclusive" {
		t.Fatalf("window crosses two seconds: %+v", r)
	}
	b.WallMS += 4000
	if r := recovery(a, b, "shutdown", w); r.Timing != "inconclusive" || r.RestoredMinMS != nil {
		t.Fatalf("wall clock changed: %+v", r)
	}
}

func TestReportRetainsRetriesAndExcludesPrivateFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	journal, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	out := json.NewEncoder(journal)
	base := Event{Experiment: "private-exp", Transfer: "private-fixture", Client: "private-client",
		Condition: "path-loss", Direction: "download", Method: "https-h1", Side: "client",
		Attempt: 1, Source: "private-clock", Kind: "confirmed", Verified: 65536, ClockNS: 100000000}
	out.Encode(base)
	fail := base
	fail.Kind, fail.Category = "error", "/tmp/do-not-share token=unsafe"
	out.Encode(fail)
	second := base
	second.Attempt, second.Verified, second.ClockNS, second.Method = 2, 131072, 900000000, "https-h2"
	out.Encode(second)
	out.Encode(second)
	finished := second
	finished.Kind, finished.Category = "finished", "ok"
	out.Encode(finished)
	journal.Close()
	manifest := &experiment.Plan{Experiment: "private-exp", Repetitions: 1, Trials: []experiment.Trial{
		{ID: "private-fixture", Client: "private-client", Direction: "download", Condition: "path-loss",
			Primary: "https-h1", Alternate: "https-h2"},
		{ID: "remaining", Client: "private-client", Direction: "download", Condition: "path-loss",
			Primary: "https-h1", Alternate: "https-h2"},
	}}
	report, err := BuildReport("private-exp", []string{path, path}, manifest, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, _ := json.Marshal(report)
	for _, values := range []string{"private-exp", "private-fixture", "private-client", "private-clock", "do-not-share", "token=unsafe"} {
		if bytes.Contains(result, []byte(values)) {
			t.Fatalf("unexpected private value %q in result", values)
		}
	}
	m := report.Metrics
	if m.Planned != 2 || m.Verified != 1 || m.Missing != 1 || m.RecoveryEvents != 1 ||
		m.TimingMet != 1 || len(report.Transfers[0].Timeline) != 4 {
		t.Fatalf("unexpected report: %s", result)
	}
}

func TestClientReportLimitsExportToSelectedTransferAndProfile(t *testing.T) {
	root := t.TempDir()
	journal, err := NewJournal(root, "client", 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := []Event{
		{Client: "current", Transfer: "selected", Kind: "finished", Verified: 100},
		{Client: "current", Transfer: "previous", Kind: "finished", Verified: 200},
		{Client: "current", Transfer: "probe", Kind: "probe"},
		{Client: "different", Transfer: "selected", Kind: "finished", Verified: 300},
		{Client: "different", Transfer: "probe", Kind: "probe"},
	}
	for _, row := range rows {
		row.Experiment = "android"
		row.Condition = "baseline"
		row.Method = "https-h1"
		row.Category = "ok"
		if err := journal.Emit(row); err != nil {
			t.Fatal(err)
		}
	}
	report, err := BuildClientReport("android", "current", "selected", filepath.Join(root, "events"))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Transfers) != 1 || report.Transfers[0].Verified != 100 || len(report.Checks) != 1 {
		t.Fatalf("report covered the wrong transfers or path checks: %+v", report)
	}
}

func TestArchiveVerificationAndBudget(t *testing.T) {
	file := filepath.Join(t.TempDir(), "recording.json")
	data := []byte("distinct synthetic recording")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	input := []ArchiveInput{{"report.json", file}}
	if _, err := Archive(dir, "full", input, 10); !errors.Is(err, ErrArchiveFull) {
		t.Fatalf("archive did not stop at quota: %v", err)
	}
	remaining, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(remaining, data) {
		t.Fatal("failed archive changed its source")
	}
	item, err := Archive(dir, "complete", input, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Archive(dir, "complete", input, 1<<20)
	if err != nil || item != second {
		t.Fatalf("archive retry failed: %v %v", second, err)
	}
	path := filepath.Join(dir, item.Archive)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(raw, data)
	if at < 0 {
		t.Fatal("test could not locate the stored content")
	}
	raw[at] ^= 0xff
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyArchive(path); err == nil {
		t.Fatal("archive verification accepted corrupt data")
	}
	if _, err := Archive(dir, "complete", input, 1<<20); err == nil {
		t.Fatal("archive retry accepted corrupt data")
	}
}

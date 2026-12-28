package evidence

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func testEvent(experiment, id string) Event {
	return Event{Experiment: experiment, Client: "test-client", Transfer: id, Condition: "baseline", Kind: "probe", Method: "https-h1"}
}

func TestRollingLogLimitAcrossClientsAndExperiments(t *testing.T) {
	root := t.TempDir()
	first, err := NewJournal(root, "client", 1900)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewJournal(root, "client", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Emit(testEvent("first", "old-event")); err != nil {
		t.Fatal(err)
	}
	var jobs sync.WaitGroup
	for i, writer := range []*Journal{first, second} {
		jobs.Go(func() {
			for n := range 40 {
				if err := writer.Emit(testEvent("active", fmt.Sprintf("event-%d-%d", i, n))); err != nil {
					t.Error(err)
					return
				}
				stat, err := JournalStatus(root)
				if err != nil || stat.UsedBytes > stat.LimitBytes || stat.LimitBytes != 1900 {
					t.Errorf("journal exceeded its budget: %+v, %v", stat, err)
					return
				}
			}
		})
	}
	jobs.Wait()
	if err := ConfigureLogs(root, 850); err != nil {
		t.Fatal(err)
	}
	if err := second.Emit(testEvent("last", "latest-event")); err != nil {
		t.Fatal(err)
	}
	stat, err := JournalStatus(root)
	if err != nil || stat.LimitBytes != 850 || stat.UsedBytes > 850 {
		t.Fatalf("reconfigured limit was not enforced: %+v %v", stat, err)
	}
	var out bytes.Buffer
	paths := []string{filepath.Join(root, "events")}
	if err := ExportEvents(&out, paths, ""); err != nil || bytes.Contains(out.Bytes(), []byte("old-event")) ||
		!bytes.Contains(out.Bytes(), []byte("latest-event")) {
		t.Fatalf("did not preserve recent events: %s (%v)", out.String(), err)
	}
	out.Reset()
	if err := ExportEvents(&out, paths, "last"); err != nil || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("did not filter the retained events: %s (%v)", out.String(), err)
	}
}

func TestRollingJournalRetainsLegacyTailAndRecoversPartialWrite(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "events")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "legacy.jsonl")
	if err := os.WriteFile(legacy, []byte(strings.Repeat("x\n", 800)+"newest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureLogs(root, 400); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(legacy)
	if err != nil || len(b) > 400 || !bytes.HasSuffix(b, []byte("newest\n")) {
		t.Fatalf("legacy tail was not preserved: %v %d", err, len(b))
	}
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	j, err := NewJournal(root, "client", 9000)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Emit(testEvent("case", "first")); err != nil {
		t.Fatal(err)
	}
	files, _, err := listLogs(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one segment: %v %v", files, err)
	}
	f, err := os.OpenFile(files[0].path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("{\"interrupted\":")
	f.Close()
	if err := j.Emit(testEvent("case", "second")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ExportEvents(&out, []string{dir}, "case"); err != nil || bytes.Count(out.Bytes(), []byte("\n")) != 2 {
		t.Fatalf("managed log was not repaired: %s (%v)", out.String(), err)
	}
}

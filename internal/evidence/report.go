package evidence

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/experiment"
	"github.com/irandigitalresistance/colt/methods"
)

const TargetMillis = 2000

type Observation struct {
	Side     string `json:"side"`
	Kind     string `json:"event"`
	Method   string `json:"method"`
	Attempt  int    `json:"attempt"`
	Sequence int    `json:"sequence"`
	Clock    int    `json:"clock_segment"`
	OffsetMS int64  `json:"clock_offset_ms"`
	Bytes    int64  `json:"verified_bytes,omitempty"`
	Category string `json:"category,omitempty"`
}

type Recovery struct {
	FromAttempt   int    `json:"from_attempt"`
	ToAttempt     int    `json:"to_attempt"`
	FromMethod    string `json:"from_method"`
	ToMethod      string `json:"to_method"`
	Timing        string `json:"timing"`
	PauseMS       *int64 `json:"pause_ms,omitempty"`
	RestoredMinMS *int64 `json:"from_restoration_min_ms,omitempty"`
	RestoredMaxMS *int64 `json:"from_restoration_max_ms,omitempty"`
}

// Restoration brackets when a controlled route could have become usable.
type Restoration struct {
	EarliestMS int64 `json:"earliest_ms"`
	LatestMS   int64 `json:"latest_ms"`
}

func (r Restoration) Valid() bool {
	return r.EarliestMS > 0 && r.LatestMS >= r.EarliestMS && r.LatestMS-r.EarliestMS < 30000
}

type Transfer struct {
	Client     string        `json:"client"`
	ID         string        `json:"transfer"`
	Direction  string        `json:"direction,omitempty"`
	Condition  string        `json:"condition,omitempty"`
	Provider   string        `json:"simulated_provider,omitempty"`
	Location   string        `json:"simulated_location,omitempty"`
	Primary    string        `json:"primary,omitempty"`
	Alternate  string        `json:"alternate,omitempty"`
	Attempts   int           `json:"attempts"`
	Outcome    string        `json:"outcome"`
	Verified   int64         `json:"verified_bytes"`
	Integrity  string        `json:"integrity"`
	Recoveries []Recovery    `json:"recoveries"`
	Timeline   []Observation `json:"timeline"`
}

type Metrics struct {
	Planned          int      `json:"trials"`
	Verified         int      `json:"verified"`
	Incomplete       int      `json:"incomplete"`
	Failed           int      `json:"failed"`
	Missing          int      `json:"missing"`
	IntegrityFailed  int      `json:"integrity_failed"`
	RecoveryEvents   int      `json:"recovery_events"`
	TimingMet        int      `json:"timing_met"`
	TimingMissed     int      `json:"timing_missed"`
	Inconclusive     int      `json:"timing_inconclusive"`
	ObservedPausesMS []int64  `json:"observed_pauses_ms"`
	MedianPauseMS    *float64 `json:"median_pause_ms,omitempty"`
	MinPauseMS       *int64   `json:"min_pause_ms,omitempty"`
	MaxPauseMS       *int64   `json:"max_pause_ms,omitempty"`
}

type Group struct {
	Condition string  `json:"condition"`
	Direction string  `json:"direction"`
	Provider  string  `json:"simulated_provider,omitempty"`
	Location  string  `json:"simulated_location,omitempty"`
	Primary   string  `json:"primary,omitempty"`
	Alternate string  `json:"alternate,omitempty"`
	Metrics   Metrics `json:"metrics"`
}

type Report struct {
	Version      int        `json:"version"`
	Experiment   string     `json:"experiment"`
	TargetMillis int        `json:"recovery_target_ms"`
	Evidence     string     `json:"evidence"`
	Metrics      Metrics    `json:"summary"`
	Groups       []Group    `json:"groups"`
	Transfers    []Transfer `json:"transfers"`
	Checks       []Transfer `json:"supporting_and_preflight_checks"`
}

type trialKey struct{ client, transfer string }

type collected struct {
	transfer TrialEvents
	checks   []Event
}

type TrialEvents struct {
	trial  experiment.Trial
	events []Event
}

func BuildReport(id string, logs []string, planned *experiment.Plan, restoration *Restoration) (Report, error) {
	return buildReport(id, logs, planned, restoration, nil)
}

// BuildClientReport limits a mobile export to one profile and transfer plus its path checks.
func BuildClientReport(id, client, transfer, log string) (Report, error) {
	if !disk.ValidLabel(client) || (transfer != "" && !disk.ValidLabel(transfer)) {
		return Report{}, errors.New("choose a valid client and transfer")
	}
	return buildReport(id, []string{log}, nil, nil, func(e Event) bool {
		return e.Client == client && (e.Transfer == transfer || e.Transfer == "probe")
	})
}

func buildReport(id string, logs []string, planned *experiment.Plan, restoration *Restoration, include func(Event) bool) (Report, error) {
	if !disk.ValidLabel(id) || (planned == nil && len(logs) == 0) || (planned != nil && planned.Experiment != id) {
		return Report{}, errors.New("choose an experiment and matching event logs or trial plan")
	}
	if restoration != nil && !restoration.Valid() {
		return Report{}, errors.New("invalid restoration window")
	}
	data := make(map[trialKey]*collected)
	if planned != nil {
		for _, trial := range planned.Trials {
			key := trialKey{trial.Client, trial.ID}
			if !disk.ValidLabel(key.client) || !disk.ValidLabel(key.transfer) || data[key] != nil {
				return Report{}, errors.New("invalid or duplicate planned transfer")
			}
			data[key] = &collected{transfer: TrialEvents{trial: trial}}
		}
	}
	err := readEvents(logs, func(e Event) error {
		if e.Experiment != id || (include != nil && !include(e)) {
			return nil
		}
		if err := validateEvent(e); err != nil {
			return err
		}
		key := trialKey{e.Client, e.Transfer}
		row := data[key]
		if row == nil {
			row = &collected{}
			data[key] = row
		}
		if e.Kind == "probe" || e.Transfer == "probe" {
			row.checks = append(row.checks, e)
		} else {
			row.transfer.events = append(row.transfer.events, e)
		}
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	var alias [8]byte
	if _, err := rand.Read(alias[:]); err != nil {
		return Report{}, err
	}
	report := Report{
		Version: 1, Experiment: "experiment-" + hex.EncodeToString(alias[:]),
		TargetMillis: TargetMillis, Evidence: "controlled-lab", Groups: []Group{},
		Transfers: []Transfer{}, Checks: []Transfer{},
	}
	type groupKey struct{ direction, condition, provider, location, from, to string }
	groups := make(map[groupKey]*Group)
	clients := make(map[string]string)
	keys := slices.Collect(maps.Keys(data))
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].client != keys[j].client {
			return keys[i].client < keys[j].client
		}
		return keys[i].transfer < keys[j].transfer
	})
	for _, key := range keys {
		client := clients[key.client]
		if client == "" {
			client = "C" + strconv.Itoa(len(clients)+1)
			clients[key.client] = client
		}
		current := data[key]
		if len(current.checks) > 0 {
			check := Transfer{
				Client: client, ID: "P" + strconv.Itoa(len(report.Checks)+1), Outcome: "observed",
				Integrity: "unmeasured", Timeline: timeline(current.checks), Recoveries: []Recovery{},
			}
			report.Checks = append(report.Checks, check)
		}
		if current.transfer.trial.ID == "" && len(current.transfer.events) == 0 {
			continue
		}
		t := current.transfer.summarize(restoration)
		t.Client, t.ID = client, "T"+strconv.Itoa(len(report.Transfers)+1)
		report.Transfers = append(report.Transfers, t)
		report.Metrics.add(t)
		gk := groupKey{t.Direction, t.Condition, t.Provider, t.Location, t.Primary, t.Alternate}
		g := groups[gk]
		if g == nil {
			g = &Group{Condition: t.Condition, Direction: t.Direction, Provider: t.Provider,
				Location: t.Location, Primary: t.Primary, Alternate: t.Alternate}
			groups[gk] = g
		}
		g.Metrics.add(t)
	}
	for _, g := range groups {
		g.Metrics.finish()
		report.Groups = append(report.Groups, *g)
	}
	sort.Slice(report.Groups, func(i, j int) bool {
		a, b := report.Groups[i], report.Groups[j]
		return a.Condition+a.Direction+a.Provider+a.Location+a.Primary+a.Alternate <
			b.Condition+b.Direction+b.Provider+b.Location+b.Primary+b.Alternate
	})
	report.Metrics.finish()
	return report, nil
}

func validateEvent(e Event) error {
	if !disk.ValidLabel(e.Client) || !disk.ValidLabel(e.Transfer) || !disk.ValidLabel(e.Source) ||
		!methods.ValidCondition(e.Condition) || (e.Side != "client" && e.Side != "server") ||
		(e.Direction != "" && e.Direction != "upload" && e.Direction != "download") ||
		e.Attempt < 0 || e.Attempt > 1000000 || e.Verified < 0 || e.Verified > 128*1024*1024 || e.ClockNS < 0 {
		return errors.New("invalid event fields")
	}
	if _, ok := methods.ByID(e.Method); !ok {
		return errors.New("unknown event method")
	}
	switch e.Kind {
	case "probe", "accepted", "attempt", "confirmed", "acknowledged", "duplicate",
		"sent", "finished", "error", "path-unavailable":
		return nil
	}
	return errors.New("unknown event type")
}

func category(value string) string {
	switch value {
	case "", "initial", "retry", "restart", "ok", "timeout", "unreachable", "unavailable",
		"certificate", "integrity", "conflict", "storage", "protocol-mismatch", "not-configured",
		"unexpected-answer", "lookup-failed", "invalid-response", "cancelled", "unauthorized", "missing":
		return value
	default:
		return "other-error"
	}
}

func timeline(events []Event) []Observation {
	result := make([]Observation, 0, len(events))
	type clock struct {
		sequence, number int
		start            int64
	}
	clocks := make(map[string]*clock)
	known := make(map[Event]bool)
	for _, e := range events {
		if known[e] {
			continue
		}
		known[e] = true
		key := e.Side + "/" + e.Source
		c := clocks[key]
		if c == nil {
			c = &clock{number: len(clocks) + 1, start: e.ClockNS}
			clocks[key] = c
		}
		c.sequence++
		result = append(result, Observation{
			e.Side, e.Kind, e.Method, e.Attempt, c.sequence, c.number,
			max(0, e.ClockNS-c.start) / 1000000, e.Verified, category(e.Category),
		})
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Attempt != result[j].Attempt {
			return result[i].Attempt < result[j].Attempt
		}
		return result[i].Side < result[j].Side
	})
	return result
}

func (input TrialEvents) summarize(restoration *Restoration) Transfer {
	events := input.events
	t := Transfer{Outcome: "missing", Integrity: "unmeasured", Recoveries: []Recovery{}, Timeline: timeline(events)}
	if input.trial.ID != "" {
		t.Provider, t.Location = experiment.PublicRosterLabels(input.trial.Provider, input.trial.Location)
		if input.trial.Direction == "upload" || input.trial.Direction == "download" {
			t.Direction = input.trial.Direction
		}
		if methods.ValidCondition(input.trial.Condition) {
			t.Condition = input.trial.Condition
		}
		if methods.IsPath(input.trial.Primary) {
			t.Primary = input.trial.Primary
		}
		if methods.IsPath(input.trial.Alternate) {
			t.Alternate = input.trial.Alternate
		}
	}
	var stages []Event
	finished, fatal, integrity := false, false, false
	for _, e := range events {
		if t.Direction == "" && e.Direction != "" {
			t.Direction, t.Condition = e.Direction, e.Condition
		}
		t.Attempts = max(t.Attempts, e.Attempt)
		if e.Kind == "attempt" && t.Primary == "" {
			t.Primary = e.Method
		}
		receiver := t.Direction == "download" && e.Side == "client" || t.Direction == "upload" && e.Side == "server"
		if e.Kind == "confirmed" && receiver {
			stages = append(stages, e)
		}
		if e.Kind == "finished" && e.Side == "client" && e.Category == "ok" {
			finished = true
			t.Verified = max(t.Verified, e.Verified)
		}
		if e.Kind == "error" {
			switch category(e.Category) {
			case "integrity":
				fatal, integrity = true, true
			case "storage", "unauthorized", "certificate", "invalid-response", "protocol-mismatch", "conflict":
				fatal = true
			}
		}
	}
	if len(events) > 0 {
		t.Outcome = "incomplete"
	}
	switch {
	case finished:
		t.Outcome, t.Integrity = "verified", "match"
	case integrity:
		t.Outcome, t.Integrity = "failed", "mismatch"
	case fatal:
		t.Outcome = "failed"
	}
	sort.SliceStable(stages, func(i, j int) bool {
		if stages[i].Attempt != stages[j].Attempt {
			return stages[i].Attempt < stages[j].Attempt
		}
		return stages[i].Verified < stages[j].Verified
	})
	var previous Event
	for _, current := range stages {
		if current.Verified <= previous.Verified {
			continue
		}
		t.Verified = max(t.Verified, current.Verified)
		if previous.Attempt > 0 && current.Attempt > previous.Attempt {
			t.Recoveries = append(t.Recoveries, recovery(previous, current, t.Condition, restoration))
			if t.Alternate == "" && current.Method != previous.Method {
				t.Alternate = current.Method
			}
		}
		previous = current
	}
	return t
}

func recovery(a, b Event, condition string, restoration *Restoration) Recovery {
	result := Recovery{FromAttempt: a.Attempt, ToAttempt: b.Attempt, FromMethod: a.Method,
		ToMethod: b.Method, Timing: "inconclusive"}
	if a.Source != b.Source || b.ClockNS < a.ClockNS {
		return result
	}
	ns := b.ClockNS - a.ClockNS
	ms := ns / 1000000
	result.PauseMS = &ms
	// A full pause can be measured without knowing when a route was restored.
	if condition == "shutdown" || condition == "regional" || condition == "ip" {
		return bracketedRecovery(result, a, b, restoration)
	}
	if ns < TargetMillis*1000000 {
		result.Timing = "met"
	} else {
		result.Timing = "missed"
	}
	return result
}

func bracketedRecovery(result Recovery, a, b Event, window *Restoration) Recovery {
	if window == nil || !window.Valid() {
		return result
	}
	// The controller and endpoints share the Docker VM clock. Allow for
	// millisecond rounding and compare it with receiver elapsed time.
	const tolerance = 5
	drift := (b.WallMS - a.WallMS) - (b.ClockNS-a.ClockNS)/1000000
	if drift < -tolerance || drift > tolerance ||
		a.WallMS+tolerance >= window.EarliestMS || b.WallMS+tolerance < window.EarliestMS {
		return result
	}
	minimum := max(0, b.WallMS-window.LatestMS-tolerance)
	maximum := max(0, b.WallMS-window.EarliestMS+tolerance)
	result.RestoredMinMS, result.RestoredMaxMS = &minimum, &maximum
	if maximum < TargetMillis {
		result.Timing = "met"
	} else if minimum >= TargetMillis {
		result.Timing = "missed"
	}
	return result
}

func (m *Metrics) add(t Transfer) {
	m.Planned++
	switch t.Outcome {
	case "verified":
		m.Verified++
	case "incomplete":
		m.Incomplete++
	case "failed":
		m.Failed++
	case "missing":
		m.Missing++
	}
	if t.Integrity == "mismatch" {
		m.IntegrityFailed++
	}
	for _, recovery := range t.Recoveries {
		m.RecoveryEvents++
		if recovery.PauseMS != nil {
			m.ObservedPausesMS = append(m.ObservedPausesMS, *recovery.PauseMS)
		}
		switch recovery.Timing {
		case "met":
			m.TimingMet++
		case "missed":
			m.TimingMissed++
		default:
			m.Inconclusive++
		}
	}
}

func (m *Metrics) finish() {
	if len(m.ObservedPausesMS) == 0 {
		m.ObservedPausesMS = []int64{}
		return
	}
	slices.Sort(m.ObservedPausesMS)
	n := len(m.ObservedPausesMS)
	minimum, maximum := m.ObservedPausesMS[0], m.ObservedPausesMS[n-1]
	median := (float64(m.ObservedPausesMS[n/2]) + float64(m.ObservedPausesMS[(n-1)/2])) / 2
	m.MinPauseMS, m.MaxPauseMS, m.MedianPauseMS = &minimum, &maximum, &median
}

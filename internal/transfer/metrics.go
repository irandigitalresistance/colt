package transfer

import (
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/methods"
)

const statsFile = "server-stats.json"

type ServerStats struct {
	StartedAt time.Time          `json:"started_at"`
	UpdatedAt time.Time          `json:"updated_at"`
	State     string             `json:"state"`
	Log       evidence.LogStatus `json:"event_log"`
	FaultMode string             `json:"fixture_mode"`
	FaultPath string             `json:"fixture_method"`
	Methods   []MethodStats      `json:"methods"`
}

type MethodStats struct {
	Method             string            `json:"method"`
	Port               uint16            `json:"port"`
	ExpectedProtocol   string            `json:"expected_protocol"`
	ObservedProtocols  map[string]uint64 `json:"observed_protocols"`
	Requests           uint64            `json:"requests"`
	InFlight           uint64            `json:"in_flight"`
	Failures           uint64            `json:"failures"`
	Statuses           map[string]uint64 `json:"http_statuses"`
	Operations         map[string]uint64 `json:"operations"`
	ClientKinds        map[string]uint64 `json:"client_kinds"`
	Attempts           uint64            `json:"accepted_attempts"`
	Retries            uint64            `json:"retry_attempts"`
	UploadBytes        uint64            `json:"verified_upload_bytes"`
	DownloadBytes      uint64            `json:"served_download_bytes"`
	CompletedUploads   uint64            `json:"completed_uploads"`
	CompletedDownloads uint64            `json:"completed_downloads"`
	Unavailable        uint64            `json:"fixture_unavailable"`
	IntegrityFailures  uint64            `json:"integrity_failures"`
	LastRequestAt      *time.Time        `json:"last_request_at,omitempty"`
	MeanMillis         float64           `json:"mean_request_ms"`
	MaxMillis          float64           `json:"max_request_ms"`
	elapsed            time.Duration
}

type serverMetrics struct {
	root    string
	start   time.Time
	mu      sync.Mutex
	methods map[string]*MethodStats
}

type requestMetrics struct {
	protocol, platform, operation, direction string
	upload, download                         uint64
	accepted, retry, completed               bool
	unavailable, integrity                   bool
}

func newServerMetrics(root string, endpoints []profile.Endpoint) *serverMetrics {
	m := &serverMetrics{root: root, start: time.Now(), methods: make(map[string]*MethodStats)}
	for _, path := range endpoints {
		method, _ := methods.ByID(path.Method)
		m.methods[path.Method] = &MethodStats{
			Method: path.Method, Port: path.Port, ExpectedProtocol: method.Protocol,
			ObservedProtocols: map[string]uint64{}, Statuses: map[string]uint64{},
			Operations: map[string]uint64{}, ClientKinds: map[string]uint64{},
		}
	}
	return m
}

func (m *serverMetrics) begin(method string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.methods[method].InFlight++
}

func (m *serverMetrics) end(method string, code int, elapsed time.Duration, r requestMetrics) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.methods[method]
	s.InFlight--
	s.Requests++
	s.ObservedProtocols[r.protocol]++
	s.Statuses[strconv.Itoa(code)]++
	s.Operations[r.operation]++
	s.ClientKinds[r.platform]++
	if code >= 400 {
		s.Failures++
	}
	if r.accepted {
		s.Attempts++
		if r.retry {
			s.Retries++
		}
	}
	s.UploadBytes += r.upload
	s.DownloadBytes += r.download
	if r.completed {
		if r.direction == "upload" {
			s.CompletedUploads++
		} else {
			s.CompletedDownloads++
		}
	}
	if r.unavailable {
		s.Unavailable++
	}
	if r.integrity {
		s.IntegrityFailures++
	}
	now := time.Now()
	s.LastRequestAt = &now
	s.elapsed += elapsed
	s.MeanMillis = float64(s.elapsed) / float64(s.Requests) / float64(time.Millisecond)
	s.MaxMillis = max(s.MaxMillis, float64(elapsed)/float64(time.Millisecond))
}

func (m *serverMetrics) write(state string) error {
	m.mu.Lock()
	rows := make([]MethodStats, 0, len(m.methods))
	for _, path := range m.methods {
		row := *path
		row.Statuses = cloneCounters(path.Statuses)
		row.Operations = cloneCounters(path.Operations)
		row.ObservedProtocols = cloneCounters(path.ObservedProtocols)
		row.ClientKinds = cloneCounters(path.ClientKinds)
		rows = append(rows, row)
	}
	m.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].Method < rows[j].Method })
	log, err := evidence.JournalStatus(m.root)
	if err != nil {
		return err
	}
	fault := Fault{Mode: "ready", Path: "all"}
	if err := disk.ReadJSON(filepath.Join(m.root, "fixture-condition.json"), &fault); err != nil || fault.validate() != nil {
		fault = Fault{Mode: "ready", Path: "all"}
	}
	snapshot := ServerStats{
		StartedAt: m.start, UpdatedAt: time.Now(), State: state,
		Log: log, FaultMode: fault.Mode, FaultPath: fault.Path, Methods: rows,
	}
	return disk.WriteJSON(filepath.Join(m.root, statsFile), snapshot)
}

func cloneCounters(in map[string]uint64) map[string]uint64 {
	out := make(map[string]uint64, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func (m *serverMetrics) publish(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			// The previous snapshot becomes stale until local storage recovers.
			_ = m.write("running")
		}
	}
}

func ReadServerStats(root string) (ServerStats, error) {
	var stats ServerStats
	if err := disk.ReadJSON(filepath.Join(root, statsFile), &stats); err != nil {
		return stats, err
	}
	if stats.State == "running" && time.Since(stats.UpdatedAt) > 5*time.Second {
		stats.State = "stale"
	}
	return stats, nil
}

// Package coltbridge shares the COLT fixture client with the Android application.
package coltbridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/methodtest"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/internal/transfer"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

type Session struct {
	root   string
	mu     sync.Mutex
	cancel context.CancelFunc
}

func NewSession(directory string) *Session {
	return &Session{root: directory}
}

func (s *Session) profilePath() string {
	return filepath.Join(s.root, "client.colt")
}

func (s *Session) ImportProfile(data []byte) (string, error) {
	p, err := profile.ParseClient(data)
	if err != nil {
		return "", err
	}
	if err := disk.WriteJSON(s.profilePath(), p); err != nil {
		return "", err
	}
	return publicProfile(p)
}

func (s *Session) Profile() (string, error) {
	p, err := profile.LoadClient(s.profilePath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return publicProfile(p)
}

func publicProfile(p profile.Client) (string, error) {
	return encode(struct {
		ID        string             `json:"client_id"`
		Address   string             `json:"address"`
		Endpoints []profile.Endpoint `json:"endpoints"`
	}{p.ClientID, p.Address, p.Endpoints})
}

func (s *Session) LogStatus() (string, error) {
	status, err := evidence.JournalStatus(s.root)
	if err != nil {
		return "", err
	}
	return encode(status)
}

func (s *Session) SetLogLimitMB(mb int64) (string, error) {
	size, err := evidence.LogBytes(mb)
	if err != nil || mb == 0 {
		return "", errors.New("choose a positive log limit")
	}
	if err := evidence.ConfigureLogs(s.root, size); err != nil {
		return "", err
	}
	return s.LogStatus()
}

func (s *Session) Diagnostic(experiment, transferID string) (string, error) {
	p, err := profile.LoadClient(s.profilePath())
	if err != nil {
		return "", err
	}
	result, err := evidence.BuildClientReport(experiment, p.ClientID, transferID, filepath.Join(s.root, "events"))
	if err != nil {
		return "", err
	}
	return encode(result)
}

func (s *Session) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *Session) start() (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return nil, nil, errors.New("a COLT operation is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
	}, nil
}

func (s *Session) client() (*transfer.Client, error) {
	p, err := profile.LoadClient(s.profilePath())
	if err != nil {
		return nil, err
	}
	return transfer.NewClientWithSettings(p, s.root, transfer.ClientSettings{Platform: "android"})
}

func (s *Session) Check(experiment string) (string, error) {
	ctx, finish, err := s.start()
	if err != nil {
		return "", err
	}
	defer finish()
	client, err := s.client()
	if err != nil {
		return "", err
	}
	defer client.Close()
	check, err := client.Check(ctx, experiment)
	if err != nil {
		return "", err
	}
	return encode(check)
}

// TestVPNDiagnostics runs the tests once. Only the local UI receives display text.
// The export has separate typed fields and contains no profile or endpoint.
func (s *Session) TestVPNDiagnostics(data []byte) (string, error) {
	ctx, finish, err := s.start()
	if err != nil {
		return "", err
	}
	defer finish()
	if multipath.IsV2(data) {
		p, err := multipath.Parse(data)
		if err != nil {
			return "", err
		}
		report, err := multipath.TestAll(s.meeting(ctx), p)
		if err != nil {
			return "", err
		}
		return vpnResults(report, 2)
	}
	cfg, err := vpnprofile.ParseCOLT(data)
	if err != nil {
		return "", errors.New("import a valid VPN profile before testing")
	}
	return vpnResults(methodtest.VPN(ctx, cfg), 1)
}

func vpnResults(report methodtest.Report, version int) (string, error) {
	text := report.Text()
	for i := range report.Results {
		report.Results[i].Detail = ""
	}
	return encode(struct {
		Text     string              `json:"text"`
		Date     string              `json:"date"`
		Duration int64               `json:"duration_ms"`
		Version  int                 `json:"version"`
		Methods  []methodtest.Result `json:"methods"`
	}{text, report.Started.UTC().Format(time.DateOnly), time.Since(report.Started).Milliseconds(), version, report.Results})
}

func (s *Session) TestTransfers(experiment string) (string, error) {
	ctx, finish, err := s.start()
	if err != nil {
		return "", err
	}
	defer finish()
	client, err := s.client()
	if err != nil {
		return "", err
	}
	defer client.Close()
	report, err := client.TestAllMethods(ctx, experiment)
	if err != nil {
		return "", err
	}
	return report.Text(), nil
}

func (s *Session) Run(experiment, id, direction string, size, paceMS int64) (string, error) {
	if paceMS < 0 || paceMS > 5000 {
		return "", errors.New("choose a pause from 0 to 5000 milliseconds")
	}
	ctx, finish, err := s.start()
	if err != nil {
		return "", err
	}
	defer finish()
	client, err := s.client()
	if err != nil {
		return "", err
	}
	defer client.Close()
	spec := transfer.Spec{
		Experiment: experiment, ID: id, Direction: direction,
		Condition: "baseline", Size: size,
	}
	result, err := client.Run(ctx, spec, transfer.Options{Pace: time.Duration(paceMS) * time.Millisecond})
	if err != nil {
		return "", err
	}
	return encode(result)
}

func (s *Session) Progress(experiment, id string) (string, error) {
	client, err := s.client()
	if err != nil {
		return "", err
	}
	defer client.Close()
	result, err := client.Progress(experiment, id)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return encode(result)
}

func encode(value any) (string, error) {
	raw, err := json.Marshal(value)
	return string(raw), err
}

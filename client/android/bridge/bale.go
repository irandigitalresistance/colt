package coltbridge

import (
	"context"
	"os"
	"path/filepath"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/multipath"
)

func (s *Session) meetingPath() string { return filepath.Join(s.root, "meeting.bale") }
func (s *Session) meeting(ctx context.Context) context.Context {
	return bale.WithFile(ctx, s.meetingPath())
}

func (s *Session) PairBale(profile, grant []byte) error {
	p, err := multipath.Parse(profile)
	if err != nil {
		return err
	}
	if err = multipath.ValidateMeetingGrant(p, grant, "client"); err != nil {
		return err
	}
	return disk.AtomicWrite(s.meetingPath(), grant)
}
func (s *Session) ForgetBale() error {
	err := os.Remove(s.meetingPath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (s *Session) PairedMethods(profile []byte) int {
	p, err := multipath.Parse(profile)
	if err != nil {
		return 0
	}
	ctx := s.meeting(context.Background())
	if bale.Status(ctx, p.Label, "client") != nil {
		return 0
	}
	return len(p.WithMeeting(ctx, "client").Paths())
}

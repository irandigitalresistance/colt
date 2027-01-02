package coltbridge

import "github.com/irandigitalresistance/colt/internal/multipath"

type Device interface {
	ProtectSocket(fd int) bool
	OpenDevice(dns string) (int, error)
	ActiveMethods(value string)
	Diagnostic(value string)
}

func (s *Session) RunDevice(data []byte, device Device) error {
	p, err := multipath.Parse(data)
	if err != nil {
		return err
	}
	ctx, finish, err := s.start()
	if err != nil {
		return err
	}
	defer finish()
	return multipath.ConnectPhone(s.meeting(ctx), p, device)
}

package coltbridge

import "github.com/irandigitalresistance/colt/internal/diagnostics"

type DiagnosticsObserver interface {
	Progress(message string)
	Network() string
}

func (s *Session) GenerateDiagnostics(data []byte, dir string, minutes int64, isp, echo bool, observer DiagnosticsObserver) (string, error) {
	ctx, finish, err := s.start()
	if err != nil {
		return "", err
	}
	defer finish()
	return diagnostics.Run(s.meeting(ctx), data, dir, diagnostics.Options{Minutes: int(minutes), ISP: isp, Echo: echo, Progress: observer.Progress, Network: observer.Network})
}

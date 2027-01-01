package diagnostics

import (
	"context"
	"time"

	"github.com/irandigitalresistance/colt/internal/methodtest"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

// Legacy peers have no echo verifier. Use the existing authenticated tunnel
// and its own configured resolvers. Do not invent packet counts or RTTs.
func (r *run) observeWG(ctx context.Context, cfg vpnprofile.Config, emit func(multipath.Sample)) error {
	timed, stop := context.WithTimeout(ctx, r.duration)
	defer stop()
	session, seq := 0, 0
	methodtest.WatchVPN(timed, cfg, func(rep methodtest.Report) {
		seq++
		offset := max(int64(0), rep.Started.Sub(r.start).Milliseconds())
		s := multipath.Sample{Method: "wireguard", Protocol: "udp", Seq: seq, Mode: "wg-resolvers", Reused: true, Offset: offset, Result: "transport", Stage: "dns"}
		for _, res := range rep.Results {
			if res.Method == "WireGuard / UDP handshake" {
				session++
				s.Reused = false
				if res.Outcome != "passed" {
					s.Stage = "handshake"
				}
			} else if res.Method != "Gateway DNS" && res.Outcome == "passed" {
				s.Result = "ok"
			}
			if len(r.dns) < 3000 {
				r.dns = append(r.dns, row{"offset_ms": offset, "check": res.Method, "outcome": res.Outcome, "elapsed_ms": res.Millis})
			}
		}
		s.Session = session
		s.MS = time.Since(r.start).Milliseconds() - offset
		emit(s)
	})
	return ctx.Err()
}

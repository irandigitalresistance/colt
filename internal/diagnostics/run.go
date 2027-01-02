// Package diagnostics records synthetic, per-path checks, never user traffic.
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

const Version = "0.0.29"

type row = map[string]any
type Options struct {
	Minutes   int
	ISP, Echo bool
	Network   func() string
	Progress  func(string)
}
type run struct {
	start                      time.Time
	id                         string
	duration                   time.Duration
	methods                    []string
	samples                    []multipath.Sample
	access, extra, dns, system []row
	legacy                     bool
}

func Run(ctx context.Context, data []byte, dir string, opt Options) (string, error) {
	if opt.Minutes != 5 && opt.Minutes != 10 {
		return "", errors.New("choose 5 or 10 minutes")
	}
	return generate(ctx, data, dir, opt, time.Duration(opt.Minutes)*time.Minute)
}

func Directory(path string) string { return filepath.Join(filepath.Dir(path), "Diagnostics") }

func Desktop(ctx context.Context, path string, opt Options) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > multipath.MaxProfile {
		return "", errors.New("import a valid VPN profile first")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("cannot read the saved VPN profile")
	}
	return Run(bale.WithFile(ctx, path+".bale"), data, Directory(path), opt)
}

func generate(ctx context.Context, data []byte, dir string, opt Options, duration time.Duration) (string, error) {
	var uid [16]byte
	rand.Read(uid[:])
	uid[6] = uid[6]&15 | 64
	uid[8] = uid[8]&63 | 128
	r := run{start: time.Now(), id: hex.EncodeToString(uid[:]), duration: duration}
	p, err := multipath.Parse(data)
	var wg vpnprofile.Config
	var gateway netip.Addr
	if err != nil {
		if wg, err = vpnprofile.ParseCOLT(data); err != nil {
			wg, err = vpnprofile.Parse(data)
		}
		if err != nil {
			return "", errors.New("import a valid .colt VPN profile first")
		}
		r.legacy = true
		r.methods = []string{"wireguard"}
		if addr, e := netip.ParseAddrPort(wg.Endpoint); e == nil {
			gateway = addr.Addr()
		}
	} else {
		p = p.WithMeeting(ctx, "client")
		gateway = p.Gateway
		for _, route := range p.Paths() {
			r.methods = append(r.methods, route.ID)
		}
	}
	if opt.Progress == nil {
		opt.Progress = func(string) {}
	}
	opt.Progress(fmt.Sprintf("Starting %d methods…", len(r.methods)))
	r.snapshot(opt)
	checks, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.extra = extras(checks, opt, gateway, r.access[0], r.start)
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-checks.Done():
				return
			case <-tick.C:
				if len(r.access) < 45 {
					r.snapshot(opt)
				}
			}
		}
	}()
	seen := map[string]bool{}
	failed := 0
	var next time.Time
	emit := func(s multipath.Sample) {
		seen[s.Method] = true
		r.samples = append(r.samples, s)
		if s.Result != "ok" && !s.Skipped() {
			failed++
		}
		if time.Now().After(next) {
			opt.Progress(fmt.Sprintf("%d/%d methods sampled · %d checks · %d failed", len(seen), len(r.methods), len(r.samples), failed))
			next = time.Now().Add(time.Second)
		}
	}
	if r.legacy {
		err = r.observeWG(ctx, wg, emit)
	} else {
		err = multipath.Watch(ctx, p, duration, emit)
	}
	stop()
	<-done
	if err != nil && !errors.Is(err, context.Canceled) {
		return "", errors.New("could not start diagnostics. Check the VPN profile and disconnect COLT")
	}
	if len(r.samples) == 0 {
		return "", errors.New("no completed checks to save")
	}
	r.snapshot(opt)
	opt.Progress(fmt.Sprintf("Saving %d checks · %d failed", len(r.samples), failed))
	return r.save(dir, time.Since(r.start).Milliseconds(), ctx.Err() != nil)
}

func (r *run) snapshot(opt Options) {
	var n row
	if opt.Network != nil {
		if raw := opt.Network(); len(raw) < 4096 {
			_ = json.Unmarshal([]byte(raw), &n)
		}
	} else {
		n = localNetwork()
	}
	if state, ok := n["system"].(row); ok {
		system := row{"offset_ms": time.Since(r.start).Milliseconds(), "data_saver": "unknown"}
		if mode := state["data_saver"]; mode == "on" || mode == "off" || mode == "exempt" {
			system["data_saver"] = mode
		}
		for _, k := range []string{"power_save", "doze", "interactive", "exempt", "restricted"} {
			if value, ok := state[k].(bool); ok {
				system[k] = value
			}
		}
		if len(system) >= 6 && system["exempt"] != nil && system["interactive"] != nil && system["doze"] != nil && system["power_save"] != nil {
			r.system = append(r.system, system)
		}
	}
	n = sanitize(n)
	if len(r.access) > 0 {
		prev := r.access[len(r.access)-1]
		for _, k := range []string{"transport", "operator", "plmn", "ipv4_default", "ipv6_default"} {
			if n[k] != prev[k] {
				n["handover"] = "changed"
			}
		}
	}
	n["offset_ms"] = time.Since(r.start).Milliseconds()
	r.access = append(r.access, n)
}

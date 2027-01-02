package desktopvpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/methodtest"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

func Import(path, source string) error {
	data, err := vpnprofile.Read(source)
	if err != nil {
		return errors.New("could not read profile")
	}
	if bale.IsGrant(data) {
		p, ok := Multi(path)
		if !ok {
			return errors.New("import a multi-method profile before pairing BALE")
		}
		if err := multipath.ValidateMeetingGrant(p, data, "client"); err != nil {
			return err
		}
		return storeBytes(path+".bale", data)
	}
	clearGrant := func() error {
		if err := os.Remove(path + ".bale"); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if multipath.IsV2(data) {
		p, err := multipath.Parse(data)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := clearGrant(); err != nil {
			return err
		}
		return storeBytes(path, encoded)
	}
	v1, err := vpnprofile.ParseCOLT(data)
	if err != nil {
		return err
	}
	if err := clearGrant(); err != nil {
		return err
	}
	return Store(path, v1)
}
func Multi(path string) (multipath.Profile, bool) {
	data, err := vpnprofile.Read(path)
	if err != nil || !multipath.IsV2(data) {
		return multipath.Profile{}, false
	}
	p, err := multipath.Parse(data)
	return p, err == nil
}
func Describe(state *State, path, dir string) {
	if p, ok := Multi(path); ok {
		ctx := bale.WithFile(context.Background(), path+".bale")
		p = p.WithMeeting(ctx, "client")
		state.Profile, state.Engine = true, true
		state.Endpoint = fmt.Sprintf("%d methods · %s", len(p.Paths()), p.Gateway)
		if p.ECH != "" {
			state.Endpoint += " · ECH"
		}
		if p.LocalSOCKS {
			state.Endpoint += " · optional local SOCKS5"
		}
		if bale.Status(ctx, p.Label, "client") == nil {
			state.Endpoint += " · BALE paired"
		}
	} else if cfg, err := vpnprofile.Load(path); err == nil {
		state.Profile = true
		state.Endpoint = cfg.Endpoint
	}
	if status := Current(dir); status != "" {
		state.Active = true
		state.Endpoint = status
	}
}
func Test(path string) (string, error) {
	if p, ok := Multi(path); ok {
		report, err := multipath.TestAll(bale.WithFile(context.Background(), path+".bale"), p)
		return report.Text(), err
	}
	cfg, err := vpnprofile.Load(path)
	if err != nil {
		return "", errors.New("import a valid VPN profile before testing")
	}
	return methodtest.VPN(context.Background(), cfg).Text(), nil
}

// Only fixed route names appear in this administrative status directory.
// A process running as the ordinary user can read but cannot signal a worker.
func Current(dir string) string {
	path := filepath.Join(dir, "methods.status")
	st, err := os.Stat(path)
	if err != nil || st.Size() > 256 || time.Since(st.ModTime()) > 6*time.Second {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
func Stop(dir string) error {
	if Current(dir) == "" {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, "methods.stop"), nil, 0600); err != nil {
		return err
	}
	for range 60 {
		if Current(dir) == "" {
			return nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return errors.New("COLT did not stop in time")
}
func Launch(dir, path string) error {
	if Current(dir) != "" {
		return errors.New("disconnect the current tunnel first")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, "methods.stop"))
	cmd := exec.Command(exe, "--multi-worker", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for range 200 {
		select {
		case <-done:
			return errors.New("the device tunnel could not start")
		case <-time.After(75 * time.Millisecond):
			if Current(dir) != "" {
				return nil
			}
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "methods.stop"), nil, 0600)
	return errors.New("timed out starting the device interface")
}
func Worker(dir, path string) error {
	p, ok := Multi(path)
	if !ok {
		return multipath.ErrProfile
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	status := filepath.Join(dir, "methods.status")
	stop := filepath.Join(dir, "methods.stop")
	updates := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- multipath.Connect(bale.WithFile(ctx, path+".bale"), p, 0, func(s multipath.Selection) {
			select {
			case updates <- s.String():
			case <-ctx.Done():
			}
		})
	}()
	defer os.Remove(status)
	defer os.Remove(stop)
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	value := ""
	for {
		select {
		case err := <-done:
			return err
		case value = <-updates:
			if err := os.WriteFile(status, []byte(value), 0644); err != nil {
				cancel()
				<-done
				return err
			}
		case <-ticker.C:
			if _, err := os.Stat(stop); err == nil {
				cancel()
				return <-done
			}
			if value != "" {
				now := time.Now()
				_ = os.Chtimes(status, now, now)
			}
		}
	}
}

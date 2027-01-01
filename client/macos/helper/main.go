//go:build darwin

// Command colt-macos connects the macOS app to the installed WireGuard tooling.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/irandigitalresistance/colt/internal/desktopvpn"
	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

const (
	privateDir = "/var/db/colt-vpn"
	runtimeDir = "/var/run/colt-vpn"
)

var utunName = regexp.MustCompile("^utun[0-9]+$")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "diagnostics" {
		return reports(args[1:])
	}
	if len(args) > 0 && args[0] == "updates" {
		return updates(args[1:])
	}
	if len(args) == 2 && args[0] == "--multi-worker" && os.Geteuid() == 0 {
		if err := ownedDir(runtimeDir, 0755); err != nil {
			return err
		}
		return desktopvpn.Worker(runtimeDir, args[1])
	}
	if len(args) == 1 && args[0] == "test-all-methods" {
		if active() {
			return errors.New("disconnect COLT before testing a fresh handshake")
		}
		path, err := desktopvpn.ProfilePath()
		if err != nil {
			return err
		}
		report, err := desktopvpn.Test(path)
		if err != nil {
			return err
		}
		fmt.Println(report)
		return nil
	}
	if len(args) == 1 && args[0] == "status" {
		result, err := status()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(args) == 2 && args[0] == "import" {
		if active() {
			return errors.New("disconnect the COLT VPN before changing its profile")
		}
		path, err := desktopvpn.ProfilePath()
		if err != nil {
			return err
		}
		return desktopvpn.Import(path, args[1])
	}
	if (len(args) == 2 && args[0] == "connect") || (len(args) == 1 && args[0] == "disconnect") {
		return change(args)
	}
	return errors.New("choose status, import, test-all-methods, diagnostics, updates, connect or disconnect")
}

func status() (desktopvpn.State, error) {
	out := desktopvpn.State{Engine: wireGuardBin() != "", Active: active()}
	path, err := desktopvpn.ProfilePath()
	if err != nil {
		return out, err
	}
	desktopvpn.Describe(&out, path, runtimeDir)
	return out, nil
}

func wireGuardBin() string {
	for _, path := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		found := true
		for _, name := range []string{"wg-quick", "wg", "wireguard-go"} {
			f, err := os.Stat(filepath.Join(path, name))
			if err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0111 == 0 {
				found = false
				break
			}
		}
		if found {
			return path
		}
	}
	return ""
}

func active() bool {
	if desktopvpn.Current(runtimeDir) != "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(runtimeDir, "interface"))
	if err != nil || !utunName.MatchString(strings.TrimSpace(string(data))) {
		return false
	}
	iface, err := net.InterfaceByName(strings.TrimSpace(string(data)))
	return err == nil && iface.Flags&net.FlagUp != 0
}

func change(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("macOS administrator approval is required for VPN routing")
	}
	if err := ownedDir(privateDir, 0700); err != nil {
		return err
	}
	if err := ownedDir(runtimeDir, 0755); err != nil {
		return err
	}
	unlock, err := disk.WaitLock(filepath.Join(privateDir, ".lock"), false)
	if err != nil {
		return err
	}
	defer unlock()
	if args[0] == "disconnect" && desktopvpn.Current(runtimeDir) != "" {
		return desktopvpn.Stop(runtimeDir)
	}
	if args[0] == "connect" {
		if active() {
			return errors.New("disconnect the current tunnel first")
		}
		if _, ok := desktopvpn.Multi(args[1]); ok {
			return desktopvpn.Launch(runtimeDir, args[1])
		}
	}
	bin := wireGuardBin()
	if bin == "" {
		return errors.New("install WireGuard tools with Homebrew before connecting")
	}
	rootProfile := filepath.Join(privateDir, desktopvpn.Tunnel+".conf")
	marker := filepath.Join(runtimeDir, "interface")
	if args[0] == "disconnect" {
		if active() {
			if err := quick(bin, "down", rootProfile); err != nil {
				return err
			}
		}
		_ = os.Remove(marker)
		_ = os.Remove(rootProfile)
		return nil
	}
	if active() {
		return nil
	}

	// Validate the profile again at the privilege boundary. wg-quick only sees
	// a root-owned copy generated from the allowed, non-executable options.
	config, err := vpnprofile.Load(args[1])
	if err != nil {
		return err
	}
	if err := desktopvpn.Store(rootProfile, config); err != nil {
		return err
	}
	if err := quick(bin, "up", rootProfile); err != nil {
		_ = os.Remove(rootProfile)
		return err
	}
	nameFile := filepath.Join("/var/run/wireguard", desktopvpn.Tunnel+".name")
	data, err := os.ReadFile(nameFile)
	name := strings.TrimSpace(string(data))
	if err != nil || !utunName.MatchString(name) {
		return undo(bin, rootProfile, errors.New("WireGuard did not report the COLT tunnel interface"))
	}
	if err := os.WriteFile(marker, []byte(name+"\n"), 0644); err != nil {
		return undo(bin, rootProfile, err)
	}
	if err := os.Chmod(marker, 0644); err != nil {
		_ = os.Remove(marker)
		return undo(bin, rootProfile, err)
	}
	return nil
}

func undo(bin, path string, reason error) error {
	if err := quick(bin, "down", path); err != nil {
		return errors.Join(reason, err)
	}
	_ = os.Remove(path)
	return reason
}

func ownedDir(path string, mode os.FileMode) error {
	if err := os.Mkdir(path, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&^mode != 0 {
		return errors.New("the COLT system directory needs root ownership and private write access")
	}
	return nil
}

func quick(bin, action, path string) error {
	cmd := exec.Command(filepath.Join(bin, "wg-quick"), action, path)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/root"}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("WireGuard could not finish %s. Check the tunnel and local network settings", action)
	}
	return nil
}

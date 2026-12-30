// Package desktopvpn stores a validated, private profile for the desktop clients.
package desktopvpn

import (
	"os"
	"path/filepath"

	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

const Tunnel = "COLT-Desktop"

type State struct {
	Profile  bool   `json:"profile"`
	Engine   bool   `json:"engine"`
	Active   bool   `json:"active"`
	Endpoint string `json:"endpoint,omitempty"`
}

func ProfilePath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "COLT", "VPN", Tunnel+".conf"), nil
}

// Store replaces the local profile atomically. The directory inherits per-user
// protection from the platform's configuration directory.
func Store(path string, config vpnprofile.Config) error {
	return storeBytes(path, config.Bytes())
}

func storeBytes(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".profile-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

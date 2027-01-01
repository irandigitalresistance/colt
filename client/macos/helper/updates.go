//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/irandigitalresistance/colt/internal/desktopupdate"
)

// One JSON object per line keeps the app responsive while a download runs.
type updateEvent struct {
	Releases []desktopupdate.Release `json:"releases,omitempty"`
	Progress *int                    `json:"progress,omitempty"`
	Filename string                  `json:"filename,omitempty"`
	Error    string                  `json:"error,omitempty"`
}

func updates(args []string) error {
	out := json.NewEncoder(os.Stdout)
	fail := func(message string) error {
		return out.Encode(updateEvent{Error: message})
	}
	if os.Geteuid() == 0 {
		return fail("Run updates as a regular user.")
	}
	list := len(args) == 1 && args[0] == "list"
	if !list && !(len(args) == 3 && args[0] == "download") {
		return errors.New("invalid update operation")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := desktopupdate.New(desktopupdate.MacUniversal)
	// Recheck the selected tag instead of accepting a download URL from a caller.
	versions, err := client.List(ctx)
	if err != nil {
		return fail(err.Error())
	}
	if list {
		return out.Encode(updateEvent{Releases: versions})
	}
	for _, release := range versions {
		if release.Version != args[1] {
			continue
		}
		name, err := client.Download(ctx, release, args[2], func(percent int) {
			if out.Encode(updateEvent{Progress: &percent}) != nil {
				cancel()
			}
		})
		if err != nil {
			return fail(err.Error())
		}
		return out.Encode(updateEvent{Filename: name})
	}
	return fail("This version is no longer available. Check for updates again.")
}

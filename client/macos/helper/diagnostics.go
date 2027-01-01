//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/irandigitalresistance/colt/internal/desktopvpn"
	"github.com/irandigitalresistance/colt/internal/diagnostics"
)

type reportEvent struct {
	Message string   `json:"message,omitempty"`
	Files   []string `json:"files,omitempty"`
	Done    bool     `json:"done,omitempty"`
}

func reports(args []string) error {
	output := json.NewEncoder(os.Stdout)
	path, err := desktopvpn.ProfilePath()
	if err != nil || os.Geteuid() == 0 {
		return output.Encode(reportEvent{Message: "Run diagnostics as a regular user.", Done: true})
	}
	dir := diagnostics.Directory(path)
	finish := func(msg string) error {
		return output.Encode(reportEvent{Message: msg, Files: diagnostics.List(dir), Done: true})
	}
	if len(args) == 1 && args[0] == "list" {
		return finish("")
	}
	if len(args) == 2 && args[0] == "delete" {
		if diagnostics.Delete(dir, args[1]) != nil {
			return finish("Could not remove this ZIP.")
		}
		return finish("ZIP deleted.")
	}
	if len(args) != 4 || args[0] != "run" {
		return finish("Select a duration before starting.")
	}
	if active() {
		return finish("Disconnect COLT before starting a new test.")
	}
	minutes, _ := strconv.Atoi(args[1])
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	progress := func(text string) {
		if output.Encode(reportEvent{Message: text}) != nil {
			cancel()
		}
	}
	_, err = diagnostics.Desktop(ctx, path, diagnostics.Options{Minutes: minutes, ISP: args[2] == "yes", Echo: args[3] == "yes", Progress: progress})
	if err != nil {
		return finish("No ZIP saved. Check your .colt profile and free space, and wait for a completed check before stopping.")
	}
	if ctx.Err() != nil {
		return finish("Diagnostics generated · partial run")
	}
	return finish("Diagnostics generated")
}

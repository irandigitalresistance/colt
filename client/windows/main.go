// Command COLT provides a native Windows client for COLT VPN profiles.
package main

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/desktopvpn"
	"github.com/lxn/walk"
	"github.com/lxn/walk/declarative"
)

func main() {
	runtime.LockOSThread()
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "--multi-worker" {
		if runWorker(args[1]) != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 {
		if args[0] == "--service" {
			var err error
			switch {
			case len(args) == 3 && args[1] == "connect":
				err = changeService(args[1], args[2])
			case len(args) == 2 && args[1] == "disconnect":
				err = changeService(args[1], "")
			default:
				os.Exit(2)
			}
			if err != nil {
				os.Exit(1)
			}
			return
		}
		os.Exit(2)
	}
	if err := window(); err != nil {
		walk.MsgBox(nil, "COLT", "The COLT window could not open.", walk.MsgBoxIconError)
		os.Exit(1)
	}
}

func window() error {
	var mainWindow *walk.MainWindow
	var stateLabel, profileLabel, feedback *walk.Label
	var pickerButton, testButton, connect, diagnosticsButton *walk.PushButton
	var results *walk.TextEdit
	var current desktopvpn.State
	var busy bool

	refresh := func() {
		diagnosticsButton.SetEnabled(!busy)
		state, err := status()
		if err != nil {
			stateLabel.SetText("VPN state unavailable")
			pickerButton.SetEnabled(false)
			testButton.SetEnabled(false)
			connect.SetEnabled(false)
			return
		}
		current = state
		if state.Active {
			stateLabel.SetText("Tunnel active")
			connect.SetText("Disconnect VPN")
		} else {
			stateLabel.SetText("Disconnected")
			connect.SetText("Connect VPN")
		}
		switch {
		case state.Profile && !state.Engine:
			profileLabel.SetText("Install WireGuard for Windows to use this version 1 profile.")
		case state.Profile:
			profileLabel.SetText(state.Endpoint)
		default:
			profileLabel.SetText("Import the .colt profile from your gateway.")
		}
		pickerButton.SetEnabled(!busy && !state.Active)
		testButton.SetEnabled(!busy && state.Profile && !state.Active)
		connect.SetEnabled(!busy && (state.Active || state.Profile && state.Engine))
	}

	do := func(progress string, action func() (string, error), success string) {
		if busy {
			return
		}
		busy = true
		results.SetVisible(false)
		feedback.SetText(progress)
		refresh()
		go func() {
			report, err := action()
			mainWindow.Synchronize(func() {
				busy = false
				if err != nil {
					feedback.SetText(err.Error())
				} else {
					feedback.SetText(success)
					if report != "" {
						results.SetText(strings.ReplaceAll(report, "\n", "\r\n"))
						results.SetVisible(true)
					}
				}
				refresh()
			})
		}()
	}

	err := (declarative.MainWindow{
		AssignTo: &mainWindow, Title: "COLT",
		Size: declarative.Size{Width: 550, Height: 370}, MinSize: declarative.Size{Width: 510, Height: 335},
		Layout: declarative.VBox{Margins: declarative.Margins{Left: 26, Top: 24, Right: 26, Bottom: 24}, Spacing: 13},
		Children: []declarative.Widget{
			declarative.Composite{
				Layout: declarative.HBox{MarginsZero: true},
				Children: []declarative.Widget{
					declarative.Label{Text: "COLT", Font: declarative.Font{Family: "Segoe UI", PointSize: 24, Bold: true}},
					declarative.HSpacer{},
					declarative.PushButton{AssignTo: &diagnosticsButton, Text: "Generate Diagnostics", OnClicked: func() {
						if err := showDiagnostics(mainWindow); err != nil {
							walk.MsgBox(mainWindow, "COLT", "The diagnostics window could not open.", walk.MsgBoxIconError)
						}
					}},
					declarative.PushButton{Text: "Check for updates", ToolTipText: "Check GitHub for COLT releases", OnClicked: func() {
						if err := showUpdates(mainWindow); err != nil {
							walk.MsgBox(mainWindow, "COLT", "The update window could not open.", walk.MsgBoxIconError)
						}
					}},
				},
			},
			declarative.Label{Text: "Device VPN · Automatic fallback with multi-method profiles"},
			declarative.VSpacer{Size: 8},
			declarative.Label{AssignTo: &stateLabel, Text: "Checking VPN state…", Font: declarative.Font{PointSize: 14, Bold: true}},
			declarative.Label{AssignTo: &profileLabel},
			declarative.VSpacer{Size: 8},
			declarative.Composite{
				Layout: declarative.HBox{MarginsZero: true, Spacing: 10},
				Children: []declarative.Widget{
					declarative.PushButton{AssignTo: &pickerButton, Text: "Import profile…", OnClicked: func() {
						dialog := walk.FileDialog{Title: "Import a COLT profile or private BALE grant (reimport profile to unpair)", Filter: "COLT profiles (*.colt)|*.colt"}
						ok, err := dialog.ShowOpen(mainWindow)
						if err != nil {
							feedback.SetText("The file picker could not open.")
						} else if ok {
							do("Importing profile…", func() (string, error) { return "", importProfile(dialog.FilePath) }, "Profile imported.")
						}
					}},
					declarative.PushButton{AssignTo: &testButton, Text: "Test All Methods", OnClicked: func() {
						do("Testing every configured method…", testMethods, "Method results")
					}},
					declarative.HSpacer{},
					declarative.PushButton{AssignTo: &connect, Text: "Connect VPN", OnClicked: func() {
						action, message, done := "connect", "Starting VPN…", "Disconnect COLT to test a fresh handshake."
						if current.Active {
							action, message, done = "disconnect", "Disconnecting…", "VPN disconnected."
						}
						do(message, func() (string, error) { return "", elevated(action) }, done)
					}},
				},
			},
			declarative.Label{AssignTo: &feedback},
			declarative.TextEdit{AssignTo: &results, ReadOnly: true, VScroll: true, Visible: false,
				MinSize: declarative.Size{Height: 160}},
			declarative.VSpacer{},
		},
	}).Create()
	if err != nil {
		return err
	}
	refresh()
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				mainWindow.Synchronize(func() {
					if !busy {
						refresh()
					}
				})
			}
		}
	}()
	mainWindow.Run()
	return nil
}

func testMethods() (string, error) {
	active, err := tunnelActive()
	if err != nil || active {
		return "", errors.New("disconnect COLT before testing a fresh handshake")
	}
	path, err := localProfilePath()
	if err != nil {
		return "", err
	}
	return desktopvpn.Test(path)
}

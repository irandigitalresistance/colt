package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/irandigitalresistance/colt/internal/diagnostics"
	"github.com/lxn/walk"
	d "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
)

type diagnosticsDialog struct {
	dialog               *walk.Dialog
	duration, files      *walk.ComboBox
	ping, isp            *walk.CheckBox
	text                 *walk.TextLabel
	bar                  *walk.ProgressBar
	start, share, remove *walk.PushButton
	paths                []string
	path, dir            string
	cancel               context.CancelFunc
}

func showDiagnostics(owner walk.Form) error {
	path, err := localProfilePath()
	if err != nil {
		return err
	}
	x := &diagnosticsDialog{path: path, dir: diagnostics.Directory(path)}
	var closeButton *walk.PushButton
	err = (d.Dialog{
		AssignTo: &x.dialog, Title: "COLT diagnostics", CancelButton: &closeButton,
		MinSize: d.Size{Width: 490, Height: 450},
		Layout:  d.VBox{Margins: d.Margins{Left: 22, Top: 20, Right: 22, Bottom: 20}, Spacing: 11},
		Children: []d.Widget{
			d.Label{Text: "Generate Diagnostics", Font: d.Font{Family: "Segoe UI", PointSize: 18, Bold: true}},
			d.TextLabel{Text: "Disconnect COLT first. Every method sends small test messages to your gateway. Keep the computer awake. Share timing, data sizes and network details only with someone you trust.", MinSize: d.Size{Width: 410, Height: 60}},
			d.ComboBox{AssignTo: &x.duration, Model: []string{"5 minutes", "10 minutes"}, CurrentIndex: 0},
			d.CheckBox{AssignTo: &x.isp, Text: "Identify ISP via ipwho.is (it sees your public IP)"},
			d.CheckBox{AssignTo: &x.ping, Text: "Ping my gateway 3 times to estimate return hops"},
			d.PushButton{AssignTo: &x.start, Text: "Start stability test", OnClicked: x.run},
			d.ProgressBar{AssignTo: &x.bar, MaxValue: 100},
			d.TextLabel{AssignTo: &x.text, MinSize: d.Size{Width: 410, Height: 36}},
			d.Label{Text: "Last three ZIPs · 2 MB each at most · Share opens File Explorer"},
			d.ComboBox{AssignTo: &x.files},
			d.Composite{Layout: d.HBox{MarginsZero: true, Spacing: 9}, Children: []d.Widget{
				d.PushButton{AssignTo: &x.share, Text: "Share", OnClicked: x.reveal},
				d.PushButton{AssignTo: &x.remove, Text: "Delete", OnClicked: x.delete},
				d.HSpacer{},
				d.PushButton{AssignTo: &closeButton, Text: "Close", OnClicked: func() { x.dialog.Cancel() }},
			}},
		},
	}).Create(owner)
	if err != nil {
		return err
	}
	x.dialog.Closing().Attach(func(stop *bool, _ walk.CloseReason) {
		if x.cancel != nil {
			*stop = true
			x.text.SetText("Choose Stop && save before closing.")
		}
	})
	x.dialog.Starting().Once(x.refresh)
	x.dialog.Run()
	return nil
}

func (x *diagnosticsDialog) refresh() {
	idle := x.cancel == nil
	if idle {
		x.paths = diagnostics.List(x.dir)
		names := []string{}
		for _, p := range x.paths {
			names = append(names, filepath.Base(p))
		}
		x.files.SetModel(names)
		if len(names) > 0 {
			x.files.SetCurrentIndex(0)
		}
	}
	for _, control := range []walk.Widget{x.duration, x.isp, x.ping} {
		control.SetEnabled(idle)
	}
	for _, control := range []walk.Widget{x.files, x.share, x.remove} {
		control.SetEnabled(idle && len(x.paths) > 0)
	}
}
func (x *diagnosticsDialog) selected() string {
	i := x.files.CurrentIndex()
	if i < 0 || i >= len(x.paths) {
		return ""
	}
	return x.paths[i]
}
func (x *diagnosticsDialog) reveal() {
	path := x.selected()
	if path == "" {
		return
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_Windows, windows.KF_FLAG_DEFAULT)
	if err == nil {
		err = exec.Command(filepath.Join(base, "explorer.exe"), "/select,", path).Start()
	}
	if err != nil {
		x.text.SetText("Could not open File Explorer.")
	}
}
func (x *diagnosticsDialog) delete() {
	path := x.selected()
	if path == "" || walk.MsgBox(x.dialog, "Delete this diagnostics ZIP?", "Copies shared or saved elsewhere will remain.", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
		return
	}
	if diagnostics.Delete(x.dir, path) != nil {
		x.text.SetText("Could not delete the ZIP.")
	} else {
		x.text.SetText("ZIP deleted.")
	}
	x.refresh()
}
func (x *diagnosticsDialog) run() {
	if x.cancel != nil {
		x.cancel()
		x.start.SetEnabled(false)
		x.text.SetText("Saving completed checks…")
		return
	}
	state, err := status()
	if err != nil || state.Active || !state.Profile {
		x.text.SetText("Import a .colt profile and disconnect COLT before testing.")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	x.cancel = cancel
	x.refresh()
	started := time.Now()
	minutes := 5
	if x.duration.CurrentIndex() == 1 {
		minutes = 10
	}
	x.start.SetText("Stop && save")
	x.bar.SetValue(0)
	opt := diagnostics.Options{Minutes: minutes, ISP: x.isp.Checked(), Echo: x.ping.Checked(), Progress: func(msg string) {
		x.dialog.Synchronize(func() {
			x.bar.SetValue(min(99, int(time.Since(started).Seconds())*100/(minutes*60)))
			x.text.SetText(msg)
		})
	}}
	go func() {
		_, err := diagnostics.Desktop(ctx, x.path, opt)
		partial := ctx.Err() != nil
		cancel()
		x.dialog.Synchronize(func() {
			x.cancel = nil
			x.start.SetText("Start stability test")
			x.start.SetEnabled(true)
			switch {
			case err != nil:
				x.text.SetText("No ZIP saved. Check your profile and storage and wait for a completed check before stopping.")
			case partial:
				x.text.SetText("Diagnostics generated · partial run. Share or delete the ZIP below.")
			default:
				x.bar.SetValue(100)
				x.text.SetText("Diagnostics generated. Share or delete the ZIP below.")
			}
			x.refresh()
		})
	}()
}

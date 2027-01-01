package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"

	"github.com/irandigitalresistance/colt/internal/desktopupdate"
	"github.com/lxn/walk"
	d "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
)

type updateDialog struct {
	dialog        *walk.Dialog
	versions      *walk.ComboBox
	status        *walk.TextLabel
	bar           *walk.ProgressBar
	notes, action *walk.PushButton

	client  *desktopupdate.Client
	list    []desktopupdate.Release
	cancel  context.CancelFunc
	closing bool
	saved   string
}

func showUpdates(owner walk.Form) error {
	target := desktopupdate.NativeWindows()
	arch := "x64"
	if target == desktopupdate.WindowsARM64 {
		arch = "ARM64"
	}
	u := &updateDialog{client: desktopupdate.New(target)}
	var closeButton *walk.PushButton
	err := (d.Dialog{
		AssignTo: &u.dialog, Title: "COLT updates", CancelButton: &closeButton,
		MinSize: d.Size{Width: 450, Height: 295},
		Layout:  d.VBox{Margins: d.Margins{Left: 22, Top: 20, Right: 22, Bottom: 20}, Spacing: 12},
		Children: []d.Widget{
			d.Label{Text: "COLT updates", Font: d.Font{Family: "Segoe UI", PointSize: 18, Bold: true}},
			d.Label{Text: "Installed " + desktopupdate.Version + " · Windows " + arch},
			d.Label{Text: "Version on GitHub"},
			d.ComboBox{AssignTo: &u.versions, Enabled: false, OnCurrentIndexChanged: u.selectionChanged},
			d.TextLabel{AssignTo: &u.status, MinSize: d.Size{Width: 380, Height: 46}},
			d.ProgressBar{AssignTo: &u.bar, MaxValue: 100},
			d.VSpacer{},
			d.Composite{
				Layout: d.HBox{MarginsZero: true, Spacing: 9},
				Children: []d.Widget{
					d.PushButton{AssignTo: &u.notes, Text: "Release notes", Enabled: false, OnClicked: u.openNotes},
					d.HSpacer{},
					d.PushButton{AssignTo: &u.action, Text: "Check again", OnClicked: u.click},
					d.PushButton{AssignTo: &closeButton, Text: "Close", OnClicked: func() { u.dialog.Cancel() }},
				},
			},
		},
	}).Create(owner)
	if err != nil {
		return err
	}
	// Keep the window alive until any in-flight operation has removed its partial file.
	u.dialog.Closing().Attach(func(stop *bool, _ walk.CloseReason) {
		if u.cancel != nil {
			*stop = true
			u.closing = true
			u.cancel()
		}
	})
	u.dialog.Starting().Once(u.click)
	u.dialog.Run()
	return nil
}

func (u *updateDialog) selected() *desktopupdate.Release {
	index := u.versions.CurrentIndex()
	if index < 0 || index >= len(u.list) {
		return nil
	}
	return &u.list[index]
}

func (u *updateDialog) selectionChanged() {
	if u.cancel != nil {
		return
	}
	u.saved = ""
	if r := u.selected(); r != nil {
		u.status.SetText(r.Status() + ". COLT verifies the SHA-256 checksum and saves the EXE to Downloads. Your installed app stays in place.")
		u.action.SetText("Download")
		u.notes.SetEnabled(true)
	}
}

func (u *updateDialog) openNotes() {
	if r := u.selected(); r != nil {
		url, err := windows.UTF16PtrFromString(r.Notes())
		if err != nil || windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL) != nil {
			u.status.SetText("Could not open GitHub in your browser.")
		}
	}
}

func (u *updateDialog) click() {
	if u.cancel != nil {
		u.cancel()
		u.action.SetEnabled(false)
		u.status.SetText("Canceling…")
		return
	}
	if u.saved != "" {
		base, err := windows.KnownFolderPath(windows.FOLDERID_Windows, windows.KF_FLAG_DEFAULT)
		if err == nil {
			err = exec.Command(filepath.Join(base, "explorer.exe"), "/select,", u.saved).Start()
		}
		if err != nil {
			u.status.SetText("Open Downloads to find " + filepath.Base(u.saved))
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	u.cancel = cancel
	r := u.selected()
	u.versions.SetEnabled(false)
	u.notes.SetEnabled(false)
	u.action.SetText("Cancel")
	u.bar.SetValue(0)
	u.bar.SetMarqueeMode(true)
	u.bar.SetVisible(true)
	if r == nil {
		u.status.SetText("Checking GitHub for compatible versions…")
		go func() {
			list, err := u.client.List(ctx)
			u.dialog.Synchronize(func() {
				if !u.finish(ctx, err) {
					return
				}
				u.list = list
				labels := make([]string, len(list))
				for i, item := range list {
					latest := ""
					if i == 0 {
						latest = " · Latest"
					}
					labels[i] = fmt.Sprintf("%s%s · %.1f MB", item.Version, latest, float64(item.Size)/1e6)
				}
				u.versions.SetModel(labels)
				u.versions.SetCurrentIndex(0)
				u.versions.SetEnabled(true)
				u.selectionChanged()
			})
		}()
		return
	}
	u.status.SetText("Preparing " + r.Filename() + "…")
	go func() {
		folder, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_CREATE)
		var filename string
		if err == nil {
			filename, err = u.client.Download(ctx, *r, folder, func(percent int) {
				u.dialog.Synchronize(func() {
					if ctx.Err() != nil {
						return
					}
					u.bar.SetMarqueeMode(false)
					u.bar.SetValue(percent)
					u.status.SetText(fmt.Sprintf("Downloading %s · %d%%", r.Filename(), percent))
					if percent == 100 {
						u.status.SetText("Verifying executable…")
					}
				})
			})
		} else {
			err = fmt.Errorf("Could not locate your Downloads folder.")
		}
		u.dialog.Synchronize(func() {
			if !u.finish(ctx, err) {
				return
			}
			u.saved = filepath.Join(folder, filename)
			u.action.SetText("Show in Explorer")
			u.status.SetText("Verified and saved to Downloads. " + filename)
		})
	}()
}

func (u *updateDialog) finish(ctx context.Context, err error) bool {
	canceled := ctx.Err() != nil
	u.cancel()
	u.cancel = nil
	if u.closing {
		u.dialog.Cancel()
		return false
	}
	u.action.SetEnabled(true)
	u.bar.SetMarqueeMode(false)
	u.bar.SetVisible(false)
	u.versions.SetEnabled(len(u.list) > 0)
	u.notes.SetEnabled(u.selected() != nil)
	if err == nil {
		return true
	}
	if canceled {
		u.status.SetText("Canceled.")
	} else {
		u.status.SetText(err.Error())
	}
	if len(u.list) > 0 {
		u.action.SetText("Retry download")
	} else {
		u.action.SetText("Check again")
	}
	return false
}

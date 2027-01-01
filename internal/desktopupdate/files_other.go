//go:build !darwin && !windows

package desktopupdate

import "os"

// Keep the shared download tests portable to Linux.
func markDownload(_, _ string) error      { return nil }
func moveExclusive(from, to string) error { return os.Link(from, to) }

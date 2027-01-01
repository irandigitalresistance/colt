package desktopupdate

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// Mark the ZIP as an internet download before exposing it in Finder.
func markDownload(path, _ string) error {
	value := fmt.Sprintf("0081;%x;COLT;", time.Now().Unix())
	return unix.Setxattr(path, "com.apple.quarantine", []byte(value), 0)
}

func moveExclusive(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}

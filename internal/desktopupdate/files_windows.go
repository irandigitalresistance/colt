package desktopupdate

import (
	"debug/pe"
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// An x64 build can run under emulation on an ARM64 computer.
func NativeWindows() Target {
	var process, native uint16
	if windows.IsWow64Process2(windows.CurrentProcess(), &process, &native) == nil {
		switch native {
		case pe.IMAGE_FILE_MACHINE_ARM64:
			return WindowsARM64
		case pe.IMAGE_FILE_MACHINE_AMD64:
			return WindowsX64
		}
	}
	if runtime.GOARCH == "arm64" {
		return WindowsARM64
	}
	return WindowsX64
}

func markDownload(path, url string) error {
	return os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\nHostUrl="+url+"\r\n"), 0600)
}

func moveExclusive(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(src, dst)
}

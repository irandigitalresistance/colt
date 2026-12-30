package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/irandigitalresistance/colt/internal/desktopvpn"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "WireGuardTunnel$" + desktopvpn.Tunnel

func programFiles() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, windows.KF_FLAG_DEFAULT)
}

func enginePath(base string) string { return filepath.Join(base, "WireGuard", "wireguard.exe") }

func localProfilePath() (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "COLT", "VPN", desktopvpn.Tunnel+".conf"), nil
}

func status() (desktopvpn.State, error) {
	var state desktopvpn.State
	base, err := programFiles()
	if err != nil {
		return state, err
	}
	if info, err := os.Stat(enginePath(base)); err == nil {
		state.Engine = info.Mode().IsRegular()
	}
	state.Active, err = tunnelActive()
	if err != nil {
		return state, err
	}
	path, err := localProfilePath()
	if err != nil {
		return state, err
	}
	desktopvpn.Describe(&state, path, filepath.Join(base, "COLTMethodStatus"))
	return state, nil
}

func importProfile(source string) error {
	active, err := tunnelActive()
	if err != nil {
		return err
	}
	if active {
		return errors.New("disconnect the COLT VPN before changing its profile")
	}
	path, err := localProfilePath()
	if err != nil {
		return err
	}
	return desktopvpn.Import(path, source)
}

func getService(access uint32) (*mgr.Service, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(manager)
	name := windows.StringToUTF16Ptr(serviceName)
	service, err := windows.OpenService(manager, name, access)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Handle: service, Name: serviceName}, nil
}

func tunnelActive() (bool, error) {
	if base, err := programFiles(); err == nil && desktopvpn.Current(filepath.Join(base, "COLTMethodStatus")) != "" {
		return true, nil
	}
	service, err := getService(windows.SERVICE_QUERY_STATUS)
	if err != nil || service == nil {
		return false, err
	}
	defer service.Close()
	state, err := service.Query()
	return state.State != svc.Stopped, err
}

func changeService(action, imported string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("Windows administrator approval is required for VPN routing")
	}
	base, err := programFiles()
	if err != nil {
		return err
	}
	engine := enginePath(base)
	dir := filepath.Join(base, "COLTDesktopVPN")
	profile := filepath.Join(dir, desktopvpn.Tunnel+".conf")
	if err := protectDir(dir); err != nil {
		return err
	}
	lockfile, err := windows.UTF16PtrFromString(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	lock, err := windows.CreateFile(lockfile, windows.GENERIC_READ|windows.GENERIC_WRITE, 0,
		nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)

	statusDir := filepath.Join(base, "COLTMethodStatus")
	if action == "disconnect" && desktopvpn.Current(statusDir) != "" {
		return desktopvpn.Stop(statusDir)
	}
	if action == "connect" {
		if _, ok := desktopvpn.Multi(imported); ok {
			if active, err := tunnelActive(); err != nil || active {
				return errors.New("disconnect the current tunnel first")
			}
			if err := os.Mkdir(statusDir, 0755); err != nil && !os.IsExist(err) {
				return err
			}
			attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(statusDir))
			if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
				return errors.New("invalid COLT status directory")
			}
			return desktopvpn.Launch(statusDir, imported)
		}
	}
	service, err := getService(windows.SERVICE_QUERY_STATUS | windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return err
	}
	if service != nil {
		settings, configErr := service.Config()
		state, stateErr := service.Query()
		service.Close()
		if err := errors.Join(configErr, stateErr); err != nil {
			return err
		}
		command, err := windows.DecomposeCommandLine(settings.BinaryPathName)
		if err != nil || len(command) != 3 || !strings.EqualFold(command[0], engine) ||
			command[1] != "/tunnelservice" || !strings.EqualFold(command[2], profile) {
			return errors.New("an existing WireGuard service already uses COLT's tunnel name")
		}
		if action == "connect" && state.State != svc.Stopped {
			return errors.New("disconnect the existing COLT service before starting a new one")
		}
	}
	if action == "disconnect" {
		if service != nil {
			if err := wireGuard(engine, "/uninstalltunnelservice", desktopvpn.Tunnel); err != nil {
				return err
			}
		}
		if err := os.Remove(profile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	config, err := vpnprofile.Load(imported)
	if err != nil {
		return err
	}
	if service != nil {
		if err := wireGuard(engine, "/uninstalltunnelservice", desktopvpn.Tunnel); err != nil {
			return err
		}
	}
	// Give the service a protected, validated copy without executable hooks.
	if err := desktopvpn.Store(profile, config); err != nil {
		return err
	}
	if err := wireGuard(engine, "/installtunnelservice", profile); err != nil {
		_ = wireGuard(engine, "/uninstalltunnelservice", desktopvpn.Tunnel)
		_ = os.Remove(profile)
		return err
	}
	return nil
}

func protectDir(dir string) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	if err := windows.CreateDirectory(path, &attrs); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	info, err := windows.GetFileAttributes(path)
	if err != nil {
		return err
	}
	if info&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("COLT's VPN directory must be a regular system directory")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

func wireGuard(engine string, arguments ...string) error {
	cmd := exec.Command(engine, arguments...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return errors.New("the installed WireGuard engine could not change the COLT tunnel service")
	}
	return nil
}

// Windows starts the service helper with its normal UAC consent dialog.
func elevated(action string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	arguments := []string{"--service", action}
	if action == "connect" {
		path, err := localProfilePath()
		if err != nil {
			return err
		}
		arguments = append(arguments, path)
	}
	info := shellExecuteInfo{
		mask:       0x40, // SEE_MASK_NOCLOSEPROCESS
		verb:       windows.StringToUTF16Ptr("runas"),
		file:       windows.StringToUTF16Ptr(exe),
		parameters: windows.StringToUTF16Ptr(windows.ComposeCommandLine(arguments)),
	}
	info.size = uint32(unsafe.Sizeof(info))
	call := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	ok, _, err := call.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	if ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New("administrator approval was canceled")
		}
		return errors.New("Windows could not start the VPN helper")
	}
	if info.process == 0 {
		return errors.New("Windows did not return the VPN helper process")
	}
	defer windows.CloseHandle(info.process)
	if _, err := windows.WaitForSingleObject(info.process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("the COLT VPN could not %s. Check the installed WireGuard engine", action)
	}
	return nil
}

type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	owner      windows.Handle
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instance   windows.Handle
	idList     uintptr
	class      *uint16
	classKey   windows.Handle
	hotkey     uint32
	icon       windows.Handle
	process    windows.Handle
}

func runWorker(path string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("administrator approval required")
	}
	base, err := programFiles()
	if err != nil {
		return err
	}
	return desktopvpn.Worker(filepath.Join(base, "COLTMethodStatus"), path)
}

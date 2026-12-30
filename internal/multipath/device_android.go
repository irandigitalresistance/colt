package multipath

import (
	"context"
	"errors"
	"net/netip"
	"os"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/common/logger"
	"github.com/sagernet/sing/common/x/list"
	"github.com/sagernet/sing/service"
	"golang.org/x/sys/unix"
)

// Android uses its own VPN consent and service lifecycle. Protect only the
// transport sockets, never exclude the whole application from device routing.
type Phone interface {
	ProtectSocket(fd int) bool
	OpenDevice(dns string) (int, error)
	ActiveMethods(value string)
	Diagnostic(value string)
}

func ConnectPhone(ctx context.Context, p Profile, phone Phone) error {
	platform := &androidPlatform{phone: phone, dns: p.DNS.String()}
	ctx = service.ContextWith[adapter.PlatformInterface](ctx, platform)
	ctx = WithDiagnostics(ctx, phone.Diagnostic)
	platform.stats, _ = ctx.Value(observerKey{}).(*liveStats)
	return Connect(ctx, p, 0, func(s Selection) { phone.ActiveMethods(s.String()) })
}

type androidPlatform struct {
	phone Phone
	stats *liveStats
	dns   string
}

func (a *androidPlatform) Initialize(adapter.NetworkManager) error     { return nil }
func (a *androidPlatform) UsePlatformAutoDetectInterfaceControl() bool { return true }
func (a *androidPlatform) AutoDetectInterfaceControl(fd int) error {
	if !a.phone.ProtectSocket(fd) {
		return errors.New("failed to protect VPN socket")
	}
	return nil
}
func (a *androidPlatform) UsePlatformInterface() bool { return true }
func (a *androidPlatform) OpenInterface(o *tun.Options, _ option.TunPlatformOptions) (tun.Tun, error) {
	fd, err := a.phone.OpenDevice(a.dns)
	if err != nil {
		return nil, err
	}
	dup, err := unix.Dup(fd)
	if err != nil {
		return nil, err
	}
	o.FileDescriptor = dup
	o.AutoRoute = false
	t, err := tun.New(*o)
	if err != nil {
		unix.Close(dup)
	}
	if err == nil && a.stats != nil {
		return wrapAndroidTun(t, a.stats), nil
	}
	return t, err
}
func (a *androidPlatform) ProcessPlatformOptions(option.TunPlatformOptions) error { return nil }
func (a *androidPlatform) UsePlatformDefaultInterfaceMonitor() bool               { return true }
func (a *androidPlatform) CreateDefaultInterfaceMonitor(logger.Logger) tun.DefaultInterfaceMonitor {
	return &phoneMonitor{}
}

// VpnService.protect selects the underlying Android network on each dial.
// The engine still needs a monitor lifecycle even without interface callbacks.
type phoneMonitor struct{}

func (*phoneMonitor) Start() error                         { return nil }
func (*phoneMonitor) Close() error                         { return nil }
func (*phoneMonitor) DefaultInterface() *control.Interface { return nil }
func (*phoneMonitor) OverrideAndroidVPN() bool             { return false }
func (*phoneMonitor) AndroidVPNEnabled() bool              { return false }
func (*phoneMonitor) RegisterCallback(tun.DefaultInterfaceUpdateCallback) *list.Element[tun.DefaultInterfaceUpdateCallback] {
	return nil
}
func (*phoneMonitor) UnregisterCallback(*list.Element[tun.DefaultInterfaceUpdateCallback]) {}
func (*phoneMonitor) RegisterMyInterface(string)                                           {}
func (*phoneMonitor) MyInterfaces() []string                                               { return nil }
func (a *androidPlatform) UsePlatformNetworkInterfaces() bool                              { return false }
func (a *androidPlatform) NetworkInterfaces() ([]adapter.NetworkInterface, error) {
	return nil, os.ErrInvalid
}
func (a *androidPlatform) UnderNetworkExtension() bool              { return false }
func (a *androidPlatform) UnderAppStore() bool                      { return false }
func (a *androidPlatform) NetworkExtensionIncludeAllNetworks() bool { return false }
func (a *androidPlatform) ClearDNSCache()                           {}
func (a *androidPlatform) RequestPermissionForWIFIState() error     { return os.ErrInvalid }
func (a *androidPlatform) ReadWIFIState(context.Context) adapter.WIFIState {
	return adapter.WIFIState{}
}
func (a *androidPlatform) UsePlatformConnectionOwnerFinder() bool { return false }
func (a *androidPlatform) FindConnectionOwner(*adapter.FindConnectionOwnerRequest) (*adapter.ConnectionOwner, error) {
	return nil, os.ErrInvalid
}
func (a *androidPlatform) UsePlatformWIFIMonitor() bool                 { return false }
func (a *androidPlatform) UsePlatformNotification() bool                { return false }
func (a *androidPlatform) SendNotification(*adapter.Notification) error { return os.ErrInvalid }
func (a *androidPlatform) CancelNotification(string, int32) error       { return os.ErrInvalid }
func (a *androidPlatform) MyInterfaceAddress() []netip.Addr             { return nil }
func (a *androidPlatform) UsePlatformNeighborResolver() bool            { return false }
func (a *androidPlatform) StartNeighborMonitor(adapter.NeighborUpdateListener) error {
	return os.ErrInvalid
}
func (a *androidPlatform) CloseNeighborMonitor(adapter.NeighborUpdateListener) error { return nil }
func (a *androidPlatform) UsePlatformShell() bool                                    { return false }
func (a *androidPlatform) CheckPlatformShell() error                                 { return os.ErrInvalid }
func (a *androidPlatform) OpenShellSession(*adapter.PlatformUser, string, []string, string, int32, int32) (adapter.ShellSession, error) {
	return nil, os.ErrInvalid
}
func (a *androidPlatform) LookupUser(string) (*adapter.PlatformUser, error) {
	return nil, os.ErrInvalid
}
func (a *androidPlatform) LookupSFTPServer() (string, error)     { return "", os.ErrInvalid }
func (a *androidPlatform) ReadSystemSSHHostKey() ([]byte, error) { return nil, os.ErrInvalid }
func (a *androidPlatform) TailscaleHostname() string             { return "" }
func (a *androidPlatform) UsePlatformBridge() bool               { return false }
func (a *androidPlatform) CreateBridge(adapter.BridgeOptions) (adapter.BridgeSession, error) {
	return nil, os.ErrInvalid
}

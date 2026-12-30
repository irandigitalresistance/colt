//go:build !with_gvisor

package multipath

import "github.com/sagernet/sing-tun"

func wrapAndroidTun(t tun.Tun, _ *liveStats) tun.Tun { return t }

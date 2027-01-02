// Package multipath uses a restricted set of registered protocol engines.
// Profiles carry credentials and IDs only. They never supply engine configuration.
package multipath

import (
	"context"
	"encoding/json"
	"fmt"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/block"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing-box/protocol/http"
	"github.com/sagernet/sing-box/protocol/hysteria"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/naive"
	_ "github.com/sagernet/sing-box/protocol/naive/quic"
	"github.com/sagernet/sing-box/protocol/openconnect"
	"github.com/sagernet/sing-box/protocol/openvpn"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	"github.com/sagernet/sing-box/protocol/socks"
	"github.com/sagernet/sing-box/protocol/trojan"
	"github.com/sagernet/sing-box/protocol/tuic"
	"github.com/sagernet/sing-box/protocol/tun"
	"github.com/sagernet/sing-box/protocol/vless"
	"github.com/sagernet/sing-box/protocol/vmess"
	"github.com/sagernet/sing-box/protocol/wireguard"
	_ "github.com/sagernet/sing-box/transport/v2rayquic"
	jsonx "github.com/sagernet/sing/common/json"
)

type obj = map[string]any

func registry(ctx context.Context) context.Context {
	i, o, e, d := inbound.NewRegistry(), outbound.NewRegistry(), endpoint.NewRegistry(), dns.NewTransportRegistry()
	local.RegisterTransport(d)
	block.RegisterOutbound(o)
	direct.RegisterOutbound(o)
	group.RegisterSelector(o)
	tun.RegisterInbound(i)
	socks.RegisterInbound(i)
	socks.RegisterOutbound(o)
	http.RegisterInbound(i)
	http.RegisterOutbound(o)
	shadowsocks.RegisterInbound(i)
	socks.RegisterOutbound(o)
	shadowsocks.RegisterOutbound(o)
	vmess.RegisterInbound(i)
	vmess.RegisterOutbound(o)
	vless.RegisterInbound(i)
	vless.RegisterOutbound(o)
	trojan.RegisterInbound(i)
	trojan.RegisterOutbound(o)
	hysteria.RegisterInbound(i)
	hysteria.RegisterOutbound(o)
	hysteria2.RegisterInbound(i)
	hysteria2.RegisterOutbound(o)
	tuic.RegisterInbound(i)
	tuic.RegisterOutbound(o)
	outbound.Register[struct{}](o, "bale", newBale)
	outbound.Register[sshOptions](o, "ssh", newSSH)
	wireguard.RegisterEndpoint(e)
	openvpn.RegisterEndpoint(e)
	openconnect.RegisterEndpoint(e)
	outbound.Register[awgOptions](o, "amneziawg-go", newAWG)
	outbound.Register[httpTunnelOptions](o, "masque", newHTTPTunnel)
	naive.RegisterInbound(i)
	outbound.Register[httpTunnelOptions](o, "naive", newHTTPTunnel)
	return box.Context(ctx, i, o, e, d, service.NewRegistry(), certificate.NewRegistry())
}

func startBox(ctx context.Context, data obj, stats metrics) (*box.Box, error) {
	ctx = registry(ctx)
	data["log"] = obj{"disabled": true}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var opt option.Options
	if err = jsonx.UnmarshalContext(ctx, raw, &opt); err != nil {
		return nil, fmt.Errorf("parse engine: %w", err)
	}
	instance, err := box.New(box.Options{Context: ctx, Options: opt})
	if err != nil {
		return nil, fmt.Errorf("prepare engine: %w", err)
	}
	if stats != nil {
		instance.Router().AppendTracker(stats)
	}
	if err = instance.Start(); err != nil {
		return nil, fmt.Errorf("start engine: %w", err)
	}
	return instance, nil
}

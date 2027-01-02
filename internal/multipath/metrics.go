package multipath

import (
	"context"
	"net"
	"sync/atomic"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-tun"
	N "github.com/sagernet/sing/common/network"
)

// Count authenticated, routed flows, separately from health checks.
// These counters have bounded cardinality. No addresses or payloads are kept.
type RouteStats struct {
	Meeting      string `json:"meeting,omitempty"`
	Method       string `json:"method"`
	StreamChecks uint64 `json:"tcp_checks"`
	PacketChecks uint64 `json:"udp_checks"`
	Streams      uint64 `json:"tcp_flows"`
	Packets      uint64 `json:"udp_flows"`
}
type routeCounter struct {
	streamChecks, packetChecks, streams, packets atomic.Uint64
}
type metrics map[string]*routeCounter

func newMetrics(p Profile) metrics {
	out := make(metrics, len(p.Routes))
	for _, r := range p.Routes {
		out[r.ID] = new(routeCounter)
	}
	return out
}
func (m metrics) record(id string, udp, check bool) {
	c := m[id]
	if c == nil {
		return
	}
	switch {
	case udp && check:
		c.packetChecks.Add(1)
	case check:
		c.streamChecks.Add(1)
	case udp:
		c.packets.Add(1)
	default:
		c.streams.Add(1)
	}
}
func (m metrics) track(meta adapter.InboundContext, udp bool) {
	check := meta.RouteOriginalDestination.Addr.String() == probeIP || meta.OriginDestination.Addr.String() == probeIP || meta.Destination.Addr.String() == probeIP
	m.record(meta.Inbound, udp, check)
}
func (m metrics) RoutedConnection(_ context.Context, c net.Conn, meta adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) net.Conn {
	m.track(meta, false)
	return c
}
func (m metrics) RoutedPacketConnection(_ context.Context, c N.PacketConn, meta adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) N.PacketConn {
	m.track(meta, true)
	return c
}
func (m metrics) RoutedFlow(_ context.Context, meta adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) tun.FlowTracker {
	m.track(meta, meta.Network == "udp")
	return nil
}
func (s *Server) Stats() []RouteStats {
	ids := IDs()
	result := make([]RouteStats, 0, len(s.metrics))
	for _, id := range ids {
		if c := s.metrics[id]; c != nil {
			row := RouteStats{Method: id, StreamChecks: c.streamChecks.Load(), PacketChecks: c.packetChecks.Load(), Streams: c.streams.Load(), Packets: c.packets.Load()}
			if id == "bale" && s.meeting != nil {
				row.Meeting = s.meeting.State()
			}
			result = append(result, row)
		}
	}
	return result
}

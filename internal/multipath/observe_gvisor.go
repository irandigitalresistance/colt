//go:build with_gvisor && linux

package multipath

import (
	"encoding/binary"
	"time"

	"github.com/sagernet/gvisor/pkg/buffer"
	"github.com/sagernet/gvisor/pkg/tcpip"
	"github.com/sagernet/gvisor/pkg/tcpip/stack"
	"github.com/sagernet/sing-tun"
)

// Fast-path WireGuard flows never pass through sing-box's stream tracker.
// Observe the TUN boundary once, before the dispatcher chooses the path.
type observedTun struct {
	*tun.NativeTun
	stats *liveStats
}

func wrapAndroidTun(t tun.Tun, stats *liveStats) tun.Tun {
	if native, ok := t.(*tun.NativeTun); ok {
		return &observedTun{native, stats}
	}
	return t
}
func (t *observedTun) NewEndpoint() (stack.LinkEndpoint, stack.NICOptions, error) {
	link, opt, err := t.NativeTun.NewEndpoint()
	if err != nil {
		return link, opt, err
	}
	return &observedEndpoint{link, t.stats}, opt, nil
}
func (t *observedTun) WritePacket(pkt *stack.PacketBuffer) (int, error) {
	n, err := t.NativeTun.WritePacket(pkt)
	if err == nil {
		t.stats.frame(pkt, true)
	}
	return n, err
}

type observedEndpoint struct {
	stack.LinkEndpoint
	stats *liveStats
}

func (e *observedEndpoint) Attach(dispatch stack.NetworkDispatcher) {
	if dispatch != nil {
		dispatch = &observedDispatch{dispatch, e.stats}
	}
	e.LinkEndpoint.Attach(dispatch)
}
func (e *observedEndpoint) WritePackets(packets stack.PacketBufferList) (int, tcpip.Error) {
	// The endpoint takes ownership. Count bytes offered, before handing it the list.
	for _, p := range packets.AsSlice() {
		e.stats.frame(p, true)
	}
	return e.LinkEndpoint.WritePackets(packets)
}

type observedDispatch struct {
	stack.NetworkDispatcher
	stats *liveStats
}

func (o *observedDispatch) DeliverNetworkPacket(n tcpip.NetworkProtocolNumber, p *stack.PacketBuffer) {
	o.stats.frame(p, false)
	o.NetworkDispatcher.DeliverNetworkPacket(n, p)
}

func (d *liveStats) frame(p *stack.PacketBuffer, reply bool) {
	n := p.Size()
	if reply {
		d.rx.Add(int64(n))
	} else {
		d.tx.Add(int64(n))
	}
	// Borrow the header only during this call. No buffering, identifiers or payload logs.
	views, offset := p.AsViewList()
	for view := views.Front(); view != nil; view = view.Next() {
		b := view.AsSlice()
		if offset >= len(b) {
			offset -= len(b)
			continue
		}
		d.transport(b[offset:], n, reply, view.Next())
		return
	}
}

func (d *liveStats) transport(b []byte, n int, reply bool, next *buffer.View) {
	if len(b) < 20 {
		return
	}
	var proto byte
	var offset int
	switch b[0] >> 4 {
	case 4:
		if binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
			return
		}
		offset = int(b[0]&15) * 4
		if offset < 20 {
			return
		}
		proto = b[9]
	case 6:
		offset = 40
		proto = b[6]
	default:
		return
	}
	if len(b) < offset+8 {
		return
	}
	transport := b[offset:]
	switch proto {
	case 6:
		if len(transport) < 20 {
			return
		}
		h := int(transport[12]>>4) * 4
		if reply && transport[13]&4 != 0 {
			d.resets.Add(1)
		}
		if h < 20 || n <= offset+h {
			return
		}
	case 17:
		if n <= offset+8 {
			return
		}
		source, destination := binary.BigEndian.Uint16(transport), binary.BigEndian.Uint16(transport[2:])
		if reply {
			source, destination = destination, source
		}
		if destination == 53 && n >= offset+20 {
			// gVisor can store the UDP header and DNS header in separate views.
			// Read at most the fixed 12 bytes, even across a view boundary.
			var fixed [12]byte
			copied := copy(fixed[:], transport[8:])
			for copied < len(fixed) && next != nil {
				copied += copy(fixed[copied:], next.AsSlice())
				next = next.Next()
			}
			if copied == len(fixed) {
				d.header(source, fixed[:], reply, time.Now())
			}
		}
	default:
		return
	}
	if reply {
		d.returned.Add(1)
	} else {
		d.demand.Add(1)
	}
}

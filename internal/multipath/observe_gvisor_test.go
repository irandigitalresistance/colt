//go:build with_gvisor && linux

package multipath

import (
	"encoding/binary"
	"github.com/sagernet/gvisor/pkg/buffer"
	"github.com/sagernet/gvisor/pkg/tcpip/stack"
	"testing"
)

func TestLiveFastPath(t *testing.T) {
	d := newLiveStats()
	for _, reply := range []bool{false, true} {
		raw := make([]byte, 40)
		raw[0] = 0x45
		raw[9] = 17
		if reply {
			binary.BigEndian.PutUint16(raw[20:], 53)
			binary.BigEndian.PutUint16(raw[22:], 1234)
			raw[30] = 129
			raw[35] = 1
		} else {
			binary.BigEndian.PutUint16(raw[20:], 1234)
			binary.BigEndian.PutUint16(raw[22:], 53)
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(raw)})
		d.frame(pkt, reply)
		pkt.DecRef()
	}
	if d.tx.Load() != 40 || d.rx.Load() != 40 || len(d.events) != 1 || (<-d.events)["result"] != "ok" {
		t.Fatal("missing TUN bytes or DNS evidence")
	}
	for n := 0; n < 60; n++ {
		d.transport(make([]byte, n), n, true, nil)
	}
	ack := make([]byte, 40)
	ack[0] = 0x45
	ack[9] = 6
	ack[32] = 0x50
	d.transport(ack, len(ack), true, nil)
	if d.returned.Load() != 1 {
		t.Fatal("control frames are not incoming application data")
	}
}

func TestSplitDNSReply(t *testing.T) {
	d := newLiveStats()
	raw := make([]byte, 40)
	raw[0], raw[9] = 0x45, 17
	binary.BigEndian.PutUint16(raw[20:], 1234)
	binary.BigEndian.PutUint16(raw[22:], 53)
	d.transport(raw, len(raw), false, nil)
	binary.BigEndian.PutUint16(raw[20:], 53)
	binary.BigEndian.PutUint16(raw[22:], 1234)
	raw[30], raw[35] = 129, 1
	view := buffer.NewViewWithData(raw[28:])
	defer view.Release()
	d.transport(raw[:28], len(raw), true, view)
	if len(d.events) != 1 || (<-d.events)["result"] != "ok" {
		t.Fatal("missed split UDP DNS reply")
	}
}

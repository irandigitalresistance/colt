package multipath

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLiveChecksAndRecovery(t *testing.T) {
	d := newLiveStats()
	d.selection("tcp", "", "wireguard")
	selection := <-d.events
	if selection["reason"] != "initial" {
		t.Fatal(selection)
	}
	d.check("tcp", "wireguard", "wireguard", time.Second, outcome(errors.New("credential private.example"), context.DeadlineExceeded))
	e := <-d.events
	if e["result"] != "timeout" || e["role"] != "active" {
		t.Fatal(e)
	}
	d.selection("tcp", "wireguard", "offline")
	if (<-d.events)["reason"] != "no_healthy_route" {
		t.Fatal("missing failure")
	}
	d.check("tcp", "wireguard", "offline", 13*time.Millisecond, "ok")
	if (<-d.events)["role"] != "retry" {
		t.Fatal("missing retry")
	}
	d.selection("tcp", "offline", "wireguard")
	if (<-d.events)["reason"] != "recovered" {
		t.Fatal("missing recovery")
	}
	if outcome(syscall.ECONNRESET, nil) != "reset" || outcome(syscall.ECONNREFUSED, nil) != "refused" ||
		outcome(errors.New("secret"), nil) != "transport" {
		t.Fatal("unsafe or wrong error categorization")
	}
}

func TestLiveWindowAndQueueBackpressure(t *testing.T) {
	d := newLiveStats()
	for _, ms := range []int{20, 10, 30, 20} {
		d.check("udp", "wireguard", "wireguard", time.Duration(ms)*time.Millisecond, "ok")
	}
	<-d.events
	d.sample(time.Now())
	w := <-d.events
	if w["count"] != int64(3) || w["mean_ms"] != int64(20) || w["jitter_ms"] != int64(15) {
		t.Fatal(w)
	}
	<-d.events
	for i := 0; i < cap(d.events)+1; i++ {
		d.send(obj{})
	}
	if d.lost.Load() != 1 {
		t.Fatal("queue must drop observations instead of waiting")
	}
}
func TestLiveDNSHeaderOnly(t *testing.T) {
	d := newLiveStats()
	query := append([]byte{22, 33, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}, []byte("private.example")...)
	begin := time.Now()
	d.header(12, query, false, begin)
	reply := append([]byte(nil), query...)
	reply[2] = 129
	reply[7] = 1
	d.header(19, reply, true, begin)
	d.header(12, reply, true, begin.Add(11*time.Millisecond))
	e := <-d.events
	b, _ := json.Marshal(e)
	if e["result"] != "ok" || e["mean_ms"] != int64(11) || strings.Contains(string(b), "private") {
		t.Fatal(e)
	}
	d.header(12, query, false, begin)
	reply[3] = 2
	d.header(12, reply, true, begin.Add(time.Second))
	if (<-d.events)["result"] != "servfail" {
		t.Fatal("wrong DNS failure")
	}
	for i := 0; i < 300; i++ {
		d.header(uint16(i), query, false, begin)
	}
	if len(d.pending) != 256 {
		t.Fatal("unbounded DNS matching")
	}
	d.sample(begin.Add(6 * time.Second))
	if len(d.pending) != 0 || (<-d.events)["result"] != "timeout" {
		t.Fatal("missing deadline")
	}
}

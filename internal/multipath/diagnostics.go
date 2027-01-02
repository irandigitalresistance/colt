package multipath

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
)

type observerKey struct{}

// WithDiagnostics observes existing operations only. The callback runs off the
// packet and selection paths. A slow sink drops observations, never traffic.
func WithDiagnostics(ctx context.Context, sink func(string)) context.Context {
	return context.WithValue(ctx, observerKey{}, observe(ctx, sink))
}

type series struct{ kind, network, method, role string }
type window struct {
	result                               string
	total, count, peak, jitter, previous int64
	end                                  time.Time
}
type question struct {
	port uint16
	id   uint16
}
type liveStats struct {
	tx, rx, lost, demand, returned, resets atomic.Int64
	events                                 chan obj
	mu                                     sync.Mutex
	pending                                map[question]time.Time
	windows                                map[series]*window
	started, sampled                       time.Time
	lastTx, lastRx                         int64
	quiet, unanswered                      int64
}

func observe(ctx context.Context, sink func(string)) *liveStats {
	if sink == nil {
		return nil
	}
	d := newLiveStats()
	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case e := <-d.events:
				if data, err := json.Marshal(e); err == nil {
					sink(string(data))
				}
			case <-ticker.C:
				d.sample(time.Now())
			case <-ctx.Done():
				d.sample(time.Now())
				for len(d.events) > 0 {
					if data, err := json.Marshal(<-d.events); err == nil {
						sink(string(data))
					}
				}
				return
			}
		}
	}()
	return d
}
func newLiveStats() *liveStats {
	now := time.Now()
	return &liveStats{started: now, sampled: now, events: make(chan obj, 256), pending: make(map[question]time.Time), windows: make(map[series]*window)}
}
func (d *liveStats) send(e obj) {
	select {
	case d.events <- e:
	default:
		d.lost.Add(1)
	}
}
func outcome(err, deadline error) string {
	if code := bale.Code(err); code != "" {
		return code
	}
	var ne net.Error
	switch {
	case err == nil:
		return "ok"
	case errors.Is(deadline, context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "unreachable"
	default:
		return "transport"
	}
}
func (d *liveStats) selection(n, old, id string) {
	reason := "active_check_failed"
	switch {
	case id == "offline":
		reason = "no_healthy_route"
	case old == "offline":
		reason = "recovered"
	case old == "":
		reason = "initial"
	}
	if old == "" {
		old = "none"
	}
	d.send(obj{"kind": "method", "protocol": n, "previous": old, "method": id, "reason": reason})
}
func (d *liveStats) check(n, id, current string, elapsed time.Duration, result string) {
	role := "candidate"
	if current == id {
		role = "active"
	} else if current == "offline" {
		role = "retry"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.add(series{"health", n, id, role}, result, elapsed, time.Now())
}

// Emit transitions immediately. Collapse repeated equal results into short,
// time-stamped windows. No errors, destination strings or profiles enter events.
func (d *liveStats) add(k series, result string, elapsed time.Duration, now time.Time) {
	w := d.windows[k]
	changed := w == nil || w.result != result
	if w == nil {
		w = &window{}
		d.windows[k] = w
	}
	if changed {
		d.flush(k, w)
		*w = window{result: result}
	}
	ms := elapsed.Milliseconds()
	if w.count > 0 {
		w.jitter += max(w.previous-ms, ms-w.previous)
	}
	w.count++
	w.previous = ms
	w.total += ms
	w.peak = max(ms, w.peak)
	w.end = now
	if changed {
		d.flush(k, w)
	}
}
func (d *liveStats) flush(k series, w *window) {
	if w.count == 0 {
		return
	}
	e := obj{"kind": k.kind, "result": w.result, "count": w.count, "mean_ms": w.total / w.count, "max_ms": w.peak, "age_ms": max(int64(0), time.Since(w.end).Milliseconds())}
	if w.count > 1 {
		e["jitter_ms"] = w.jitter / (w.count - 1)
	}
	if k.kind == "health" {
		e["protocol"] = k.network
		e["method"] = k.method
		e["role"] = k.role
	}
	d.send(e)
	*w = window{result: w.result}
}
func (d *liveStats) sample(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for key, start := range d.pending {
		if now.Sub(start) >= 5*time.Second {
			delete(d.pending, key)
			d.add(series{kind: "dns"}, "timeout", now.Sub(start), now)
		}
	}
	for k, w := range d.windows {
		d.flush(k, w)
	}
	tx, rx := d.tx.Load(), d.rx.Load()
	elapsed := max(int64(1), now.Sub(d.sampled).Milliseconds())
	up, down := d.demand.Swap(0), d.returned.Swap(0)
	if up > 0 && down == 0 {
		d.unanswered += elapsed
	} else if down > 0 || d.unanswered < 12_000 {
		// Once sustained demand has stalled, a quiet phone is not evidence of recovery.
		d.unanswered = 0
	}
	if tx == d.lastTx && rx == d.lastRx {
		d.quiet += elapsed
	} else {
		d.quiet = 0
	}
	d.send(obj{
		"kind": "traffic", "tx": tx, "rx": rx, "sent": tx - d.lastTx, "received": rx - d.lastRx,
		"window_ms": elapsed, "outgoing_data": up, "incoming_data": down, "resets": d.resets.Swap(0),
		"unanswered_ms": d.unanswered, "idle_ms": d.quiet,
		"up_bps": (tx - d.lastTx) * 1000 / elapsed, "down_bps": (rx - d.lastRx) * 1000 / elapsed,
		"duration_ms": now.Sub(d.started).Milliseconds(), "dropped": d.lost.Swap(0),
	})
	d.sampled, d.lastTx, d.lastRx = now, tx, rx
}

// Only read fixed UDP DNS header fields. Transaction IDs exist only in this
// short-lived matching table. No name, address or message is copied or saved.
func (d *liveStats) header(port uint16, h []byte, reply bool, now time.Time) {
	if len(h) < 12 || (h[2]&0x80 != 0) != reply || h[2]&0x78 != 0 {
		return
	}
	key := question{port, binary.BigEndian.Uint16(h)}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !reply {
		if len(d.pending) < 256 {
			d.pending[key] = now
		} else {
			d.lost.Add(1)
		}
		return
	}
	start, ok := d.pending[key]
	if !ok {
		return
	}
	delete(d.pending, key)
	result := "dns_error"
	switch h[3] & 15 {
	case 0:
		result = "no_answer"
		if binary.BigEndian.Uint16(h[6:]) > 0 {
			result = "ok"
		}
	case 2:
		result = "servfail"
	case 3:
		result = "nxdomain"
	case 5:
		result = "refused"
	}
	if h[2]&2 != 0 {
		result = "truncated"
	}
	d.add(series{kind: "dns"}, result, now.Sub(start), now)
}

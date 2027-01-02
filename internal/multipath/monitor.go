package multipath

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// Connect keeps one device interface alive as the selected outbounds change.
// A nonzero port requests a loopback-only SOCKS entry for isolated processes.
func Connect(ctx context.Context, p Profile, localPort uint16, update func(Selection)) error {
	p = p.WithMeeting(ctx, "client")
	inbound := tunOptions(p)
	if localPort != 0 {
		if p.LocalSOCKS && localPort == 9050 {
			return errors.New("choose a listener different from the local companion")
		}
		if localPort < 1024 {
			return errors.New("choose a local port above 1023")
		}
		inbound = obj{"type": "socks", "tag": "local", "listen": "127.0.0.1", "listen_port": localPort}
	}
	c, err := open(ctx, p, inbound)
	if err != nil {
		return errors.New("could not start the COLT network engine, check permissions and device availability")
	}
	defer c.Close()
	if update != nil {
		update(Selection{TCP: "checking", UDP: "checking"})
	}
	return c.monitor(ctx, update)
}

func (c *Client) monitor(ctx context.Context, update func(Selection)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type choice struct{ network, id string }
	changes := make(chan choice, 2)
	done := make(chan struct{}, 2)
	for _, network := range []string{"tcp", "udp"} {
		go func() {
			defer func() { done <- struct{}{} }()
			current := ""
			observer := &pathMonitor{client: c, network: network}
			defer observer.active.close()
			for ctx.Err() == nil {
				next := observer.next(ctx, current)
				if current != next {
					select {
					case changes <- choice{network, next}:
					case <-ctx.Done():
						return
					}
					current = next
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(450 * time.Millisecond):
				}
			}
		}()
	}
	defer func() { cancel(); <-done; <-done }()
	var active Selection
	for {
		select {
		case <-ctx.Done():
			return nil
		case change := <-changes:
			previous := active.TCP
			if change.network == "tcp" {
				if err := c.selectRoute("stream", change.id); err != nil {
					return err
				}
				active.TCP = change.id
			} else {
				previous = active.UDP
				if err := c.selectRoute("packet", change.id); err != nil {
					return err
				}
				active.UDP = change.id
			}
			if c.live != nil {
				c.live.selection(change.network, previous, change.id)
			}
			if active.TCP != "" && active.UDP != "" && update != nil {
				update(active)
			}
		}
	}
}

// Start the standby search immediately after the active route. When earlier
// listeners are still unavailable, checking the first one on every cycle
// would leave the next usable standby cold. Wrap once in profile order.
func (p Profile) alternatives(n, current string) []string {
	routes := p.Paths()
	start := 0
	for i, r := range routes {
		if r.ID == current {
			start = i + 1
			break
		}
	}
	var ids []string
	for i := range routes {
		r := routes[(start+i)%len(routes)]
		s, _ := find(r.ID)
		if r.ID != current && slices.Contains(s.networks(), n) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// A monitor belongs to one session and one payload type. Its standby history
// is deliberately in memory and expires with this session.
type pathMonitor struct {
	client  *Client
	network string
	active  streamCheck
	samples int
	standby string
	cursor  int
}

func (m *pathMonitor) probe(ctx context.Context, id, current string, timeout time.Duration) bool {
	sub, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var err error
	if id == current && m.network == "tcp" {
		// Test both continuity and the ability to open a new stream. A fresh
		// handshake alone misses sessions that stop carrying data after setup.
		if m.active.id != id || m.samples >= maxSamples-1 {
			m.active.close()
			m.active = streamCheck{client: m.client, id: id, network: m.network}
			m.samples = 0
		}
		if m.samples%5 == 4 {
			err = m.client.check(sub, id, m.network)
		} else {
			s := Sample{Reused: m.active.conn != nil}
			err = m.active.exchange(sub, &s)
		}
		m.samples++
		if err != nil || m.active.mode == "single-echo" {
			m.active.close()
		}
	} else {
		err = m.client.check(sub, id, m.network)
	}
	if m.client.live != nil && ctx.Err() == nil {
		m.client.live.check(m.network, id, current, time.Since(start), outcome(err, sub.Err()))
	}
	return err == nil && sub.Err() == nil
}

func (m *pathMonitor) next(ctx context.Context, current string) string {
	ids := m.client.p.alternatives(m.network, current)
	if current != "" && current != "offline" {
		timeout := 800 * time.Millisecond
		if strings.HasPrefix(current, socksPrefix) {
			timeout = 2500 * time.Millisecond
		}
		if len(ids) == 0 {
			if m.probe(ctx, current, current, timeout) {
				return current
			}
			return "offline"
		}
		// Prefer a previously verified standby. If it goes away, keep looking
		// even when the foreground path still works.
		idx := slices.Index(ids, m.standby)
		if idx < 0 {
			idx = m.cursor % len(ids)
		}
		next := ids[idx]
		ids = slices.Delete(ids, idx, idx+1)
		ready := make(chan bool, 1)
		go func() { ready <- m.probe(ctx, next, current, 800*time.Millisecond) }()
		active := m.probe(ctx, current, current, timeout)
		backup := <-ready
		if backup {
			m.standby = next
		} else {
			m.standby = ""
			m.cursor = idx + 1
		}
		if active {
			return current
		}
		m.active.close()
		m.standby = ""
		if backup {
			return next
		}
	}
	// Preserve at least one early attempt at a different family, including
	// ECH when explicitly configured. Results are accepted only after verify.
	order := diverse(ids)
	return racePaths(ctx, order, func(run context.Context, id string) bool {
		timeout := 1300 * time.Millisecond
		if current == "" || current == "offline" {
			timeout = 2500 * time.Millisecond
		}
		if strings.HasPrefix(id, socksPrefix) {
			timeout = 4 * time.Second
		}
		return m.probe(run, id, current, timeout)
	})
}

func diverse(ids []string) []string {
	var first, remaining []string
	seen := map[string]bool{}
	for _, id := range ids {
		s, _ := find(id)
		family := s.Protocol
		if strings.HasPrefix(id, echPrefix) {
			family = "ech"
		}
		if strings.HasPrefix(id, socksPrefix) {
			family = "socks"
		}
		if !seen[family] {
			seen[family] = true
			if family == "ech" || family == "socks" {
				first = append([]string{id}, first...)
			} else {
				first = append(first, id)
			}
		} else {
			remaining = append(remaining, id)
		}
	}
	return append(first, remaining...)
}

// Keep at most four candidate handshakes in flight per traffic class.
// Don't wait for a slow batch before starting the next eligible path.
func racePaths(ctx context.Context, ids []string, check func(context.Context, string) bool) string {
	if len(ids) == 0 || ctx.Err() != nil {
		return "offline"
	}
	sub, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	work := make(chan string, len(ids))
	for _, id := range ids {
		work <- id
	}
	close(work)
	results := make(chan string, len(ids))
	for range min(4, len(ids)) {
		workers.Go(func() {
			for id := range work {
				if sub.Err() != nil {
					return
				}
				if check(sub, id) {
					results <- id
					return
				}
				results <- ""
			}
		})
	}
	for range ids {
		select {
		case <-ctx.Done():
			return "offline"
		case result := <-results:
			if result != "" && ctx.Err() == nil {
				return result
			}
		}
	}
	return "offline"
}

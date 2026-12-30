package multipath

import (
	"context"
	"errors"
	"slices"
	"time"
)

// Connect keeps one device interface alive as the selected outbounds change.
// A nonzero port requests a loopback-only SOCKS entry for isolated processes.
func Connect(ctx context.Context, p Profile, localPort uint16, update func(Selection)) error {
	inbound := tunOptions(p)
	if localPort != 0 {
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
			for ctx.Err() == nil {
				next := c.healthy(ctx, network, current)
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
	start := 0
	for i, r := range p.Routes {
		if r.ID == current {
			start = i + 1
			break
		}
	}
	var ids []string
	for i := range p.Routes {
		r := p.Routes[(start+i)%len(p.Routes)]
		s, _ := find(r.ID)
		if r.ID != current && slices.Contains(s.networks(), n) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// Prefer a healthy current route to avoid flapping. When it fails, check
// alternatives in bounded batches. Never consider an unverified direct path.
func (c *Client) healthy(ctx context.Context, n, current string) string {
	probe := func(id string, timeout time.Duration) bool {
		sub, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		begin := time.Now()
		err := c.check(sub, id, n)
		if c.live != nil && ctx.Err() == nil {
			c.live.check(n, id, current, time.Since(begin), outcome(err, sub.Err()))
		}
		return err == nil
	}
	ids := c.p.alternatives(n, current)
	// Check a standby concurrently with the live route so a timeout on
	// the primary doesn't impose a second handshake delay on recovery.
	if current != "" && current != "offline" {
		var standby string
		ready := make(chan bool, 1)
		if len(ids) > 0 {
			standby = ids[0]
			ids = ids[1:]
			go func() { ready <- probe(standby, 800*time.Millisecond) }()
		} else {
			ready <- false
		}
		active := probe(current, 800*time.Millisecond)
		backup := <-ready
		if active {
			return current
		}
		if backup {
			return standby
		}
	} else if len(ids) > 0 {
		// Allow the initial tunnel handshake on a CPU-limited client.
		if probe(ids[0], 2500*time.Millisecond) {
			return ids[0]
		}
		ids = ids[1:]
	}
	for len(ids) > 0 && ctx.Err() == nil {
		batch := ids[:min(4, len(ids))]
		ids = ids[len(batch):]
		results := make([]chan bool, len(batch))
		for i, id := range batch {
			result := make(chan bool, 1)
			results[i] = result
			go func() { result <- probe(id, 1300*time.Millisecond) }()
		}
		selected := ""
		for i, ch := range results {
			if <-ch && selected == "" {
				selected = batch[i]
			}
		}
		if selected != "" {
			return selected
		}
	}
	return "offline"
}

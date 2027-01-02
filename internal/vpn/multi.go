package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
)

type multiState struct {
	Endpoint netip.AddrPort                    `json:"endpoint"`
	DNS      netip.Addr                        `json:"dns"`
	Methods  []string                          `json:"methods"`
	Allow    []netip.Prefix                    `json:"allow"`
	Clients  map[string]multipath.ServerConfig `json:"clients"`
}

type MultiSnapshot struct {
	UpdatedAt time.Time                         `json:"updated_at"`
	State     string                            `json:"state"`
	Clients   map[string][]multipath.RouteStats `json:"clients"`
}

func ReadMultiStats(root string) (MultiSnapshot, error) {
	var s MultiSnapshot
	err := disk.ReadJSON(filepath.Join(root, "methods-stats.json"), &s)
	if s.State == "running" && time.Since(s.UpdatedAt) > 5*time.Second {
		s.State = "stale"
	}
	return s, err
}

func IsMulti(root string) bool {
	_, err := os.Stat(filepath.Join(root, "multi.json"))
	return err == nil
}

func InitMulti(root, endpoint, dns, methods, allowed string) error {
	unlock, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Lstat(filepath.Join(root, "vpn.json")); !os.IsNotExist(err) || IsMulti(root) {
		return errors.New("use a new state directory for a multi-method gateway")
	}
	state := multiState{Clients: make(map[string]multipath.ServerConfig)}
	state.Endpoint, err = netip.ParseAddrPort(endpoint)
	if err != nil || !validAddr(state.Endpoint.Addr()) || state.Endpoint.Port() < 1024 {
		return errors.New("use a gateway IPv4 address and first listener port above 1023")
	}
	state.DNS, err = netip.ParseAddr(dns)
	if err != nil || !validAddr(state.DNS) {
		return errors.New("choose an IPv4 DNS server")
	}
	state.Methods = strings.Split(methods, ",")
	if methods == "all" {
		state.Methods = multipath.IDs()
	}
	if err := multipath.CheckIDs(state.Methods); err != nil {
		return err
	}
	if int(state.Endpoint.Port())+len(state.Methods) > 65536 {
		return errors.New("insufficient ports for the selected methods")
	}
	if allowed != "" {
		for _, cidr := range strings.Split(allowed, ",") {
			block, err := netip.ParsePrefix(cidr)
			if err != nil || block != block.Masked() || !block.Addr().Is4() || block.Bits() == 0 {
				return errors.New("use explicit IPv4 destination networks in --allow")
			}
			state.Allow = append(state.Allow, block)
		}
	}
	return disk.WriteJSON(filepath.Join(root, "multi.json"), state)
}

func validAddr(a netip.Addr) bool { return a.Is4() && (a.IsGlobalUnicast() || a.IsLoopback()) }

func readMulti(root string) (multiState, error) {
	var state multiState
	if err := disk.ReadJSON(filepath.Join(root, "multi.json"), &state); err != nil {
		return state, err
	}
	if state.Clients == nil || multipath.CheckIDs(state.Methods) != nil || !validAddr(state.Endpoint.Addr()) || !validAddr(state.DNS) || state.Endpoint.Port() < 1024 {
		return state, errors.New("invalid multi-method gateway state")
	}
	for name, c := range state.Clients {
		if !disk.ValidLabel(name) || c.Label != name || len(c.Routes) != len(state.Methods) {
			return state, errors.New("invalid gateway client state")
		}
		for i, r := range c.Routes {
			if r.ID != state.Methods[i] || r.Port < 1024 || int(r.Port) != int(c.Routes[0].Port)+i {
				return state, errors.New("invalid gateway listener state")
			}
		}
	}
	return state, nil
}

func ChangeMulti(root, label, out string, revoke bool) error {
	if !disk.ValidLabel(label) {
		return errors.New("choose a unique client label")
	}
	unlock, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer unlock()
	file := filepath.Join(root, "multi.json")
	state, err := readMulti(root)
	if err != nil {
		return err
	}
	_, exists := state.Clients[label]
	if revoke {
		if !exists {
			return errors.New("unknown client")
		}
		if err := os.Remove(filepath.Join(root, "bale", label+".colt")); err != nil && !os.IsNotExist(err) {
			return err
		}
		delete(state.Clients, label)
		return disk.WriteJSON(file, state)
	}
	if exists || filepath.Ext(out) != ".colt" {
		return errors.New("use a new client label and output .colt file")
	}
	used := map[int]bool{}
	for _, c := range state.Clients {
		used[int(c.Routes[0].Port)] = true
	}
	first := int(state.Endpoint.Port())
	for used[first] {
		first += len(state.Methods)
	}
	p, c, err := multipath.Issue(label, state.Endpoint.Addr(), state.DNS, first, state.Methods, state.Allow)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(p)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		os.Remove(out)
		return err
	}
	state.Clients[label] = c
	if err = disk.WriteJSON(file, state); err != nil {
		os.Remove(out)
		return err
	}
	fmt.Printf("Enrolled %d methods in slots %d–%d (BALE opens no listener)\n", len(p.Routes), first, first+len(p.Routes)-1)
	return nil
}

// PairMeeting changes the authorization for one enrollment on the next
// gateway start. It never writes the meeting grant to the shared profile.
func PairMeeting(root, label, source string) error {
	if !disk.ValidLabel(label) {
		return errors.New("invalid client label")
	}
	unlock, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := readMulti(root)
	if err != nil {
		return err
	}
	c, ok := state.Clients[label]
	if !ok {
		return errors.New("unknown client")
	}
	path := filepath.Join(root, "bale", label+".colt")
	if source == "" {
		if err = os.Remove(path); os.IsNotExist(err) {
			return nil
		}
		return err
	}
	data, err := vpnprofile.Read(source)
	if err != nil {
		return errors.New("could not read private server grant")
	}
	if err = multipath.ValidateMeetingGrant(c.Profile, data, "server"); err != nil {
		return err
	}
	return disk.AtomicWrite(path, data)
}

func ServeMulti(ctx context.Context, root string) error {
	release, err := disk.Lock(filepath.Join(root, ".gateway.lock"))
	if err != nil {
		return err
	}
	defer release()
	type live struct {
		server           *multipath.Server
		certificate, ech string
	}
	active := map[string]live{}
	writeStats := func(state string) error {
		s := MultiSnapshot{time.Now().UTC(), state, make(map[string][]multipath.RouteStats, len(active))}
		for label, l := range active {
			s.Clients[label] = l.server.Stats()
		}
		return disk.WriteJSON(filepath.Join(root, "methods-stats.json"), s)
	}
	defer func() {
		for _, l := range active {
			l.server.Close()
		}
		_ = writeStats("stopped")
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		state, err := readMulti(root)
		if err != nil {
			return err
		}
		for label, l := range active {
			if state.Clients[label].Certificate != l.certificate || state.Clients[label].ECH != l.ech {
				l.server.Close()
				delete(active, label)
			}
		}
		for label, cfg := range state.Clients {
			if _, ok := active[label]; ok {
				continue
			}
			grant := filepath.Join(root, "bale", label+".colt")
			srv, err := multipath.Listen(bale.WithFile(ctx, grant), cfg)
			if err != nil {
				return errors.New("could not start the configured gateway listeners, check build tags, credentials and available ports")
			}
			active[label] = live{srv, cfg.Certificate, cfg.ECH}
			fmt.Printf("Ready: %d configured methods for client %s\n", len(cfg.Routes), label)
		}
		if err := writeStats("running"); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// EnableECH adds a capability to an existing enrollment without rotating
// credentials or allocating ports. It returns only the public key material.
// Read this command's output over a trusted administrative channel.
func EnableECH(root, label string) ([]byte, error) {
	if !disk.ValidLabel(label) {
		return nil, errors.New("invalid client label")
	}
	unlock, err := disk.WaitLock(filepath.Join(root, ".config.lock"), false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, err := readMulti(root)
	if err != nil {
		return nil, err
	}
	cfg, ok := state.Clients[label]
	if !ok {
		return nil, errors.New("unknown client")
	}
	hadKey := cfg.ECHKey != ""
	public, err := cfg.EnableECH()
	if err != nil {
		return nil, err
	}
	if !hadKey {
		state.Clients[label] = cfg
		if err := disk.WriteJSON(filepath.Join(root, "multi.json"), state); err != nil {
			return nil, err
		}
	}
	return public, nil
}

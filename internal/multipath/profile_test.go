package multipath

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestStandbyOrder(t *testing.T) {
	p := Profile{Routes: []Route{{ID: "wireguard"}, {ID: "https-connect"}, {ID: "connect-udp"}, {ID: "openvpn-tcp"}}}
	for _, tt := range []struct {
		network, current string
		want             []string
	}{
		{"tcp", "", []string{"wireguard", "https-connect", "openvpn-tcp"}},
		{"udp", "offline", []string{"wireguard", "connect-udp", "openvpn-tcp"}},
		{"tcp", "https-connect", []string{"openvpn-tcp", "wireguard"}},
		{"udp", "connect-udp", []string{"openvpn-tcp", "wireguard"}},
		{"tcp", "openvpn-tcp", []string{"wireguard", "https-connect"}},
	} {
		if got := p.alternatives(tt.network, tt.current); !slices.Equal(got, tt.want) {
			t.Errorf("%s after %s: %v, want %v", tt.network, tt.current, got, tt.want)
		}
	}
}

func TestOneProfile(t *testing.T) {
	host := netip.MustParseAddr("127.0.0.1")
	p, s, err := Issue("sample", host, host, 40000, IDs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxProfile || bytes.Contains(raw, []byte("PRIVATE KEY")) || bytes.Contains(raw, []byte(s.Key)) {
		t.Fatal("unsafe export")
	}
	for i, row := range s.Routes {
		if row.Port != uint16(40000+i) {
			t.Fatal("nonconsecutive listener block")
		}
		if row.ID == "wireguard" || row.ID == "amneziawg-go" {
			if bytes.Contains(raw, []byte(row.Secret)) || p.Routes[i].Peer == row.Peer {
				t.Fatal("incorrect peer material")
			}
		}
	}
	got, e := Parse(raw)
	if e != nil || !reflect.DeepEqual(got, p) {
		t.Fatal("round trip failed")
	}
	for _, bad := range [][]byte{
		bytes.Replace(raw, []byte(`"version":2`), []byte(`"version":99`), 1),
		bytes.Replace(raw, []byte(`"gateway":`), []byte(`"hook":"invalid","gateway":`), 1),
		bytes.Replace(raw, []byte(`"wireguard"`), []byte(`"unknown-route"`), 1),
		bytes.Replace(raw, []byte(`"openvpn-tcp"`), []byte(`"wireguard"`), 1),
		bytes.Replace(raw, []byte(`"port":40001`), []byte(`"port":40000`), 1),
		bytes.Replace(raw, []byte(`"127.0.0.1"`), []byte(`"0.0.0.0"`), 1),
		append(slices.Clone(raw), []byte("{}")...),
		append(slices.Clone(raw), bytes.Repeat([]byte(" "), MaxProfile)...),
	} {
		if _, e := Parse(bad); e == nil {
			t.Fatal("invalid export was accepted")
		}
	}
	if _, _, e := Issue("sample", host, host, 65535, IDs(), nil); e == nil {
		t.Fatal("overflow accepted")
	}
}

func TestReviewCoverage(t *testing.T) {
	var catalog struct {
		Library []struct {
			Name, Status, Note, Source string
			Routes                     []string
		}
	}
	data, e := os.ReadFile("../../methods/catalog.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(data, &catalog); e != nil {
		t.Fatal(e)
	}
	if len(catalog.Library) != 66 {
		t.Fatal("review changed, recheck entries")
	}
	seen, covered := map[string]bool{}, map[string]bool{}
	for _, row := range catalog.Library {
		if row.Name == "" || seen[row.Name] || row.Status == "" || row.Source == "" || row.Note == "" || row.Routes == nil {
			t.Fatalf("missing or duplicate review for %q", row.Name)
		}
		seen[row.Name] = true
		if len(row.Routes) > 0 {
			if err := CheckIDs(row.Routes); err != nil {
				t.Fatalf("%s: %v", row.Name, err)
			}
			for _, id := range row.Routes {
				covered[id] = true
			}
		}
	}
	for _, id := range IDs() {
		if !covered[id] {
			t.Errorf("no reference for %s", id)
		}
	}
}

func TestCapabilitySelection(t *testing.T) {
	p := Profile{Routes: []Route{{ID: "ssh"}, {ID: "connect-udp"}, {ID: "connect-ip"}}}
	for i := range p.Routes {
		p.Routes[i].Secret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAE="
	}
	config := p.clientOptions(nil)
	selectors := map[string][]string{}
	for _, o := range config["outbounds"].([]obj) {
		if o["type"] == "selector" {
			selectors[o["tag"].(string)] = o["outbounds"].([]string)
		}
		if o["type"] == "direct" {
			t.Fatal("direct fallback present")
		}
	}
	if !slices.Equal(selectors["stream"], []string{"offline", "ssh", "connect-ip"}) ||
		!slices.Equal(selectors["packet"], []string{"offline", "connect-udp", "connect-ip"}) {
		t.Fatal(selectors)
	}
}

func TestServerDestinations(t *testing.T) {
	c := ServerConfig{Allow: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/28")}}
	for _, test := range []struct {
		addr    string
		allowed bool
	}{
		{"192.0.2.2:53", true}, {"192.0.2.16:53", false}, {"127.0.0.1:22", false},
		{probeAddr("connect-udp"), true}, {probeAddr("wireguard"), false},
	} {
		if _, allow := c.destination("connect-udp", netip.MustParseAddrPort(test.addr), "127.0.0.1:1"); allow != test.allowed {
			t.Fatal(test.addr)
		}
	}
}

func (c *Client) healthy(ctx context.Context, n, current string) string {
	monitor := pathMonitor{client: c, network: n}
	defer monitor.active.close()
	return monitor.next(ctx, current)
}

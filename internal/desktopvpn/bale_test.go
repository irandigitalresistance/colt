package desktopvpn

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/livekit/protocol/auth"
)

func TestPrivatePairing(t *testing.T) {
	temp := t.TempDir()
	path, source, sidecar := filepath.Join(temp, "stored.conf"), filepath.Join(temp, "profile.colt"), filepath.Join(temp, "room.colt")
	ip := netip.MustParseAddr("127.0.0.1")
	p, _, e := multipath.Issue("pair", ip, ip, 43410, multipath.IDs()[:34], nil)
	if e != nil {
		t.Fatal(e)
	}
	original, _ := json.Marshal(p)
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	token, e := auth.NewAccessToken("devkey", "secret").SetIdentity("local").SetValidFor(time.Hour).SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: "local"}).ToJWT()
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(map[string]any{"kind": "colt-bale", "version": 1, "label": "pair", "role": "client", "url": "ws://127.0.0.1:7880", "peer": "other", "token": token})
	if err := os.WriteFile(sidecar, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if Import(path, sidecar) == nil {
		t.Fatal("paired without enrollment")
	}
	if err := Import(path, source); err != nil {
		t.Fatal(err)
	}
	if err := Import(path, sidecar); err != nil {
		t.Fatal(err)
	}
	var state State
	Describe(&state, path, temp)
	if !strings.Contains(state.Endpoint, "35 methods") || !strings.Contains(state.Endpoint, "BALE paired") {
		t.Fatal(state)
	}
	saved, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(saved, original) || bytes.Contains(saved, []byte(token)) {
		t.Fatal("profile changed")
	}
	if err := Import(path, source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bale"); !os.IsNotExist(err) {
		t.Fatal("reimport retained grant")
	}
	Describe(&state, path, temp)
	if !strings.Contains(state.Endpoint, "34 methods") {
		t.Fatal("failed to restore original profile")
	}
}

package vpn

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/livekit/protocol/auth"
)

func TestMultiEnrollment(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "gateway")
	if err := InitMulti(root, "127.0.0.1:48900", "127.0.0.1", "all", "192.0.2.12/32"); err != nil {
		t.Fatal(err)
	}
	if err := InitMulti(root, "127.0.0.1:48900", "127.0.0.1", "all", ""); err == nil {
		t.Fatal("overwrote gateway")
	}
	enroll := func(label string) multipath.Profile {
		path := filepath.Join(dir, label+".colt")
		if err := ChangeMulti(root, label, path, false); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm()&0077 != 0 {
			t.Fatal("insecure profile permissions")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		p, err := multipath.Parse(raw)
		if err != nil || len(p.Routes) != len(multipath.IDs()) {
			t.Fatal("incomplete or invalid enrollment")
		}
		return p
	}
	a, b := enroll("alpha"), enroll("beta")
	if a.Certificate == b.Certificate || a.Routes[len(a.Routes)-1].Port >= b.Routes[0].Port {
		t.Fatal("credentials or ports overlap")
	}
	if ChangeMulti(root, "gamma", filepath.Join(dir, "beta.colt"), false) == nil {
		t.Fatal("overwrote an existing profile")
	}
	if err := ChangeMulti(root, "alpha", "", true); err != nil {
		t.Fatal(err)
	}
	c := enroll("gamma")
	if c.Routes[0].Port != a.Routes[0].Port || c.Certificate == a.Certificate {
		t.Fatal("revocation did not release ports and rotate credentials")
	}
	state, err := readMulti(root)
	if err != nil || len(state.Clients) != 2 || state.Clients["beta"].Certificate != b.Certificate {
		t.Fatal("unrelated enrollment changed")
	}
}

func TestRejectInvalidMultiState(t *testing.T) {
	for _, in := range [][3]string{
		{"127.0.0.1:65535", "all", ""},
		{"127.0.0.1:49001", "ssh,ssh", ""},
		{"127.0.0.1:49001", "unknown", ""},
		{"127.0.0.1:49001", "all", "0.0.0.0/0"},
		{"127.0.0.1:49001", "all", "192.0.2.3/24"},
		{"0.0.0.0:49001", "all", ""},
	} {
		if InitMulti(t.TempDir(), in[0], "127.0.0.1", in[1], in[2]) == nil {
			t.Fatal(in)
		}
	}
}

func TestPairMeeting(t *testing.T) {
	root := t.TempDir()
	if err := InitMulti(root, "127.0.0.1:48900", "192.0.2.53", "bale", ""); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile.colt")
	if err := ChangeMulti(root, "trial", profile, false); err != nil {
		t.Fatal(err)
	}
	initial, _ := os.ReadFile(profile)
	source := filepath.Join(root, "server.colt")
	if err := PairMeeting(root, "trial", profile); err == nil {
		t.Fatal("accepted a VPN profile as a meeting grant")
	}
	token, err := auth.NewAccessToken("devkey", "secret").SetIdentity("server").SetValidFor(time.Hour).SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: "local"}).ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"kind": "colt-bale", "version": 1, "label": "trial", "role": "server", "url": "ws://127.0.0.1:7880", "peer": "client", "token": token})
	if err = os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "bale", "trial.colt")
	for _, action := range []string{"forget", "revoke"} {
		if err := PairMeeting(root, "trial", source); err != nil {
			t.Fatal(err)
		}
		saved, _ := os.ReadFile(dest)
		current, _ := os.ReadFile(profile)
		state, _ := os.ReadFile(filepath.Join(root, "multi.json"))
		if !bytes.Equal(saved, data) || !bytes.Equal(current, initial) || bytes.Contains(state, []byte(token)) {
			t.Fatal("incorrect grant storage")
		}
		if action == "forget" {
			err = PairMeeting(root, "trial", "")
		} else {
			err = ChangeMulti(root, "trial", "", true)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("stale authorization")
		}
	}
}

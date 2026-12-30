package vpn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/irandigitalresistance/colt/internal/multipath"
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

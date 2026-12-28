package transfer

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/profile"
)

func TestVerifiedOffsetSurvivesWriterReplacement(t *testing.T) {
	root := t.TempDir()
	spec := Spec{"demo", "file", "upload", "baseline", ChunkSize*2 + 7}
	store := NewStore(root)
	if _, err := store.Begin("c1", spec); err != nil {
		t.Fatal(err)
	}
	first, _ := spec.Fixture(0, nil)
	if _, _, err := store.WriteChunk("c1", "demo", "file", ChunkSize, first); !errors.Is(err, ErrOffset) {
		t.Fatalf("expected a rejected gap, got %v", err)
	}
	if _, _, err := store.WriteChunk("c1", "demo", "file", 0, first); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "c1", "demo", "file", "fixture.bin")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("unconfirmed after writer stopped"))
	f.Close()

	store = NewStore(root)
	r, err := store.Begin("c1", spec)
	if err != nil || r.Verified != ChunkSize {
		t.Fatalf("restored position = %d, error = %v", r.Verified, err)
	}
	if prior, changed, err := store.WriteChunk("c1", "demo", "file", 0, first); err != nil || changed || prior.Verified != ChunkSize {
		t.Fatalf("duplicate acknowledgement wrote extra data: %v %v %v", prior, changed, err)
	}
	for offset := int64(ChunkSize); offset < spec.Size; offset += ChunkSize {
		block, _ := spec.Fixture(offset, nil)
		if _, _, err := store.WriteChunk("c1", "demo", "file", offset, block); err != nil {
			t.Fatal(err)
		}
	}
	r, _, err = store.Verify("c1", "demo", "file")
	digest, _ := spec.Digest()
	if err != nil || !r.Completed || r.Digest != digest {
		t.Fatalf("verification mismatch: %v %v", r, err)
	}
	f, err = os.OpenFile(file, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 1)
	f.ReadAt(part, 7)
	part[0] ^= 0xff
	f.WriteAt(part, 7)
	f.Close()
	if _, _, err := store.Verify("c1", "demo", "file"); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("modified file was accepted: %v", err)
	}
}

func ports(t *testing.T) []profile.Endpoint {
	t.Helper()
	var listeners []net.Listener
	defer func() {
		for _, listener := range listeners {
			listener.Close()
		}
	}()
	var endpoints []profile.Endpoint
	for _, name := range []string{"https-h1", "https-h2"} {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, l)
		endpoints = append(endpoints, profile.Endpoint{Method: name, Port: uint16(l.Addr().(*net.TCPAddr).Port)})
	}
	return endpoints
}

func TestHTTPSChecksAndBothTransferDirections(t *testing.T) {
	state, out := t.TempDir(), t.TempDir()
	if err := profile.Init(state, "127.0.0.1", "", ports(t), profile.Defaults{RequestMillis: 350, RetryMillis: 50}); err != nil {
		t.Fatal(err)
	}
	if err := profile.Issue(state, out, []string{"alpha", "beta"}); err != nil {
		t.Fatal(err)
	}
	p, err := profile.LoadClient(filepath.Join(out, "alpha.colt"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Token == "" || profile.Authorized(state, "beta", p.Token) {
		t.Fatal("client credentials are not independent")
	}
	if err := profile.Issue(state, out, []string{"alpha", "gamma"}); err != nil {
		t.Fatal(err)
	}
	reissued, err := profile.LoadClient(filepath.Join(out, "alpha.colt"))
	if err != nil || reissued.Token != p.Token {
		t.Fatal("adding identities changed a saved profile")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	ready, ended := make(chan struct{}), make(chan error, 1)
	go func() { ended <- Serve(ctx, state, func() { close(ready) }) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ended:
		case <-time.After(4 * time.Second):
			t.Error("server did not stop")
		}
	})
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("server did not start")
	}
	c, err := NewClientWithSettings(p, t.TempDir(), ClientSettings{Platform: "android"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := SetFault(state, Fault{Path: "https-h1", Mode: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	checks, err := c.Check(ctx, "lab")
	if err != nil || len(checks) != 3 || checks[0].Outcome != "failed" ||
		checks[1].Outcome != "passed" || checks[2].Outcome != "unsupported" {
		t.Fatalf("path checks did not cover all methods: %v %v", checks, err)
	}
	for _, direction := range []string{"upload", "download"} {
		spec := Spec{"lab", direction, direction, "path-loss", 3*ChunkSize + 1}
		result, err := c.Run(ctx, spec, Options{})
		expected, _ := spec.Digest()
		if err != nil || result.Digest != expected || result.Attempts != 2 || !result.Completed {
			t.Fatalf("%s: %v %v", direction, result, err)
		}
	}

	cutoff := time.Now().Add(3 * time.Second)
	for {
		stats, err := ReadServerStats(state)
		if err != nil || len(stats.Methods) != 2 {
			t.Fatalf("invalid server stats: %+v %v", stats, err)
		}
		h1, h2 := stats.Methods[0], stats.Methods[1]
		if h1.Unavailable > 0 && h2.CompletedUploads == 1 && h2.CompletedDownloads == 1 {
			if h1.ObservedProtocols["HTTP/1.1"] == 0 || h2.ObservedProtocols["HTTP/2.0"] == 0 ||
				h2.ClientKinds["android"] == 0 || h2.UploadBytes != 3*ChunkSize+1 ||
				h2.DownloadBytes != 3*ChunkSize+1 || h2.Retries != 2 || stats.Log.LimitBytes != 50_000_000 {
				t.Fatalf("incorrect live metrics: %+v", stats)
			}
			break
		}
		if time.Now().After(cutoff) {
			t.Fatalf("live metrics were not updated: %+v", stats)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

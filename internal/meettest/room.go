// Package meettest supplies temporary loopback-only grants for integration tests.
// It is not imported by the applications.
package meettest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/livekit/protocol/auth"
)

func Enabled() bool { return os.Getenv("COLT_LIVEKIT_TEST_PORT") != "" }

func Pair(t *testing.T, label string) (client, server context.Context) {
	t.Helper()
	if !Enabled() {
		return t.Context(), t.Context()
	}
	port, err := strconv.ParseUint(os.Getenv("COLT_LIVEKIT_TEST_PORT"), 10, 16)
	if err != nil || port == 0 {
		t.Fatal("expected a local LiveKit dev server port")
	}
	var nonce [12]byte
	rand.Read(nonce[:])
	room := fmt.Sprintf("test-%x", nonce)
	grant := func(role, peer string) context.Context {
		yes, no := true, false
		video := &auth.VideoGrant{Room: room, RoomJoin: true, CanPublishData: &yes, CanPublish: &no, CanSubscribe: &yes}
		tok, err := auth.NewAccessToken("devkey", "secret").SetIdentity(role).SetVideoGrant(video).SetValidFor(20 * time.Minute).ToJWT()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(map[string]any{"kind": "colt-bale", "version": 1, "label": label, "role": role, "url": fmt.Sprintf("ws://127.0.0.1:%d", port), "peer": peer, "token": tok})
		if err := bale.Validate(data, label, role); err != nil {
			t.Fatal(err)
		}
		return bale.WithGrant(t.Context(), data)
	}
	return grant("client", "server"), grant("server", "client")
}

package bale

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
)

func TestPrivateGrantScope(t *testing.T) {
	token := func(d time.Duration, allowed bool) string {
		jwt, err := auth.NewAccessToken("devkey", "secret").SetIdentity("client").SetValidFor(d).SetVideoGrant(&auth.VideoGrant{Room: "private-room", RoomJoin: true, CanPublishData: &allowed}).ToJWT()
		if err != nil {
			t.Fatal(err)
		}
		return jwt
	}
	g := grant{Kind: "colt-bale", Version: 1, Label: "fixture", Role: "client", URL: "ws://127.0.0.1:7880", Peer: "server", Token: token(time.Minute, true)}
	encode := func(v grant) []byte { data, _ := json.Marshal(v); return data }
	if err := Validate(encode(g), "fixture", "client"); err != nil {
		t.Fatal(err)
	}
	if Validate(encode(g), "other", "client") == nil || Validate(encode(g), "fixture", "server") == nil {
		t.Fatal("cross-profile or wrong role accepted")
	}
	for _, bad := range []string{"ws://example.invalid", "https://example.invalid", "wss://u@example.invalid", "wss://example.invalid?access_token=X", "wss://example.invalid/login", "wss://example.invalid#secret"} {
		m := g
		m.URL = bad
		if !errors.Is(Validate(encode(m), "fixture", "client"), ErrInvalid) {
			t.Error("accepted invalid URL")
		}
	}
	g.Peer = "client"
	if Validate(encode(g), "fixture", "client") == nil {
		t.Fatal("same identity")
	}
	g.Peer = "server"
	for tok, want := range map[string]error{"wtc1:legacy": ErrInvalid, token(time.Minute, false): ErrDisabled, token(time.Nanosecond, true): ErrExpired, token(25*time.Hour, true): ErrInvalid} {
		g.Token = tok
		ctx := WithGrant(t.Context(), encode(g))
		if got := Status(ctx, "fixture", "client"); !errors.Is(got, want) || Code(got) == "" {
			t.Fatal(got, want)
		}
		link := New(ctx, "fixture", "unused", nil, nil)
		if c, err := link.Open(context.Background()); err != want || c != nil {
			t.Fatal("invalid grant attempted to connect")
		}
	}
}

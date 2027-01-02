// Package bale carries COLT streams over an explicitly authorized Meet data
// session. Account sign-in and call creation are outside the transport.
package bale

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

var (
	ErrMissing  = errors.New("BALE needs a private meeting grant")
	ErrInvalid  = errors.New("invalid or mismatched BALE meeting grant")
	ErrExpired  = errors.New("BALE meeting grant expired")
	ErrDisabled = errors.New("BALE data publishing disabled")
	ErrJoin     = errors.New("BALE room unavailable")
	ErrPeer     = errors.New("BALE peer unavailable")
	ErrAuth     = errors.New("BALE gateway authentication failed")
)

// Only fixed codes leave this package. SDK errors can include the room URL.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrMissing):
		return "meeting-required"
	case errors.Is(err, ErrInvalid):
		return "meeting-invalid"
	case errors.Is(err, ErrExpired):
		return "meeting-expired"
	case errors.Is(err, ErrDisabled):
		return "data-disabled"
	case errors.Is(err, ErrJoin):
		return "meeting-unavailable"
	case errors.Is(err, ErrPeer):
		return "peer-unavailable"
	case errors.Is(err, ErrAuth):
		return "gateway-auth"
	}
	return ""
}

const maxGrant = 16 << 10

type grant struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Label   string `json:"label"`
	Role    string `json:"role"`
	URL     string `json:"url"`
	Token   string `json:"token"`
	Peer    string `json:"peer"`
	expires time.Time
}
type key struct{}
type pairing struct {
	g   grant
	err error
}

func IsGrant(data []byte) bool {
	var header struct{ Kind string }
	return json.Unmarshal(data, &header) == nil && header.Kind == "colt-bale"
}

// The local JWT check is a guard against accidentally importing a login
// session. Only the room server can verify its signature and current grants.
func parse(data []byte) (grant, error) {
	var g grant
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if len(data) > maxGrant || d.Decode(&g) != nil || d.Decode(new(any)) != io.EOF || g.Kind != "colt-bale" || g.Version != 1 || g.Label == "" || (g.Role != "server" && g.Role != "client") || strings.TrimSpace(g.Peer) == "" || len(g.Peer) > 128 {
		return grant{}, ErrInvalid
	}
	u, err := url.Parse(g.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return grant{}, ErrInvalid
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "wss" && !(u.Scheme == "ws" && ip.IsLoopback()) {
		return grant{}, ErrInvalid
	}
	parts := strings.Split(g.Token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return grant{}, ErrInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Sub   string
		Exp   int64
		Video struct {
			Room           string
			RoomJoin       bool
			CanPublishData *bool
			RoomAdmin      bool
			RoomCreate     bool
			RoomRecord     bool
		}
	}
	if err != nil || json.Unmarshal(body, &claims) != nil || claims.Sub == "" || claims.Sub == g.Peer || claims.Exp <= 0 || !claims.Video.RoomJoin || claims.Video.Room == "" || claims.Video.RoomAdmin || claims.Video.RoomCreate || claims.Video.RoomRecord {
		return grant{}, ErrInvalid
	}
	g.expires = time.Unix(claims.Exp, 0)
	if !g.expires.After(time.Now()) {
		return grant{}, ErrExpired
	}
	if time.Until(g.expires) > 24*time.Hour {
		return grant{}, ErrInvalid
	}
	if v := claims.Video.CanPublishData; v != nil && !*v {
		return grant{}, ErrDisabled
	}
	return g, nil
}

func Validate(data []byte, label, role string) error {
	g, err := parse(data)
	if err != nil {
		return err
	}
	if g.Label != label || g.Role != role {
		return ErrInvalid
	}
	return nil
}

func WithGrant(ctx context.Context, data []byte) context.Context {
	g, err := parse(data)
	return context.WithValue(ctx, key{}, pairing{g, err})
}

func WithFile(ctx context.Context, path string) context.Context {
	if path == "" {
		return ctx
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return ctx
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGrant {
		return WithGrant(ctx, nil)
	}
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		if fi, e := f.Stat(); e == nil && fi.Mode().IsRegular() {
			if data, e := io.ReadAll(io.LimitReader(f, maxGrant+1)); e == nil {
				return WithGrant(ctx, data)
			}
		}
	}
	return WithGrant(ctx, nil)
}

func configured(ctx context.Context, label, role string) (grant, error) {
	p, ok := ctx.Value(key{}).(pairing)
	if !ok {
		return grant{}, ErrMissing
	}
	if p.err != nil {
		return grant{}, p.err
	}
	if p.g.Label != label || p.g.Role != role {
		return grant{}, ErrInvalid
	}
	if time.Now().After(p.g.expires) {
		return grant{}, ErrExpired
	}
	return p.g, nil
}
func Status(ctx context.Context, label, role string) error {
	_, err := configured(ctx, label, role)
	return err
}

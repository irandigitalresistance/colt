package multipath

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"

	"github.com/irandigitalresistance/colt/internal/bale"
)

// Pairing never mutates the input file or the gateway's enrollment. A full
// pre-BALE v2 pair already shares an independent 256-bit Shadowsocks key.
// Derive a separate credential, bound to this enrollment, only if both ends
// opt in with local grants. A narrower method policy stays narrow.
func (p Profile) WithMeeting(ctx context.Context, role string) Profile {
	if len(p.Routes) != 34 || errors.Is(bale.Status(ctx, p.Label, role), bale.ErrMissing) {
		return p
	}
	var shared string
	ports := map[uint16]bool{}
	for _, r := range p.Routes {
		if r.ID == "bale" {
			return p
		}
		if r.ID == "shadowsocks" {
			shared = r.Secret
		}
		ports[r.Port] = true
	}
	if !validKey(shared) {
		return p
	}
	raw, _ := base64.StdEncoding.DecodeString(shared)
	key, err := hkdf.Key(sha256.New, raw, []byte(p.Certificate), "COLT v2 BALE Meet route v1", 32)
	if err != nil {
		return p
	}
	// V2 requires a unique slot even for a route without a network listener.
	slot := uint16(65535)
	for ports[slot] {
		slot--
	}
	p.Routes = append(slices.Clone(p.Routes), Route{ID: "bale", Port: slot, Secret: base64.StdEncoding.EncodeToString(key)})
	return p
}

// ValidateMeetingGrant checks the local sidecar against the enrollment.
func ValidateMeetingGrant(p Profile, data []byte, role string) error {
	if err := bale.Validate(data, p.Label, role); err != nil {
		return err
	}
	ctx := bale.WithGrant(context.Background(), data)
	for _, r := range p.WithMeeting(ctx, role).Routes {
		if r.ID == "bale" {
			return nil
		}
	}
	return errors.New("BALE needs a full 34-method profile or an explicit bale route")
}

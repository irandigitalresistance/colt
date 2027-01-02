package coltbridge

import "github.com/irandigitalresistance/colt/internal/multipath"

// Validate the complete profile before the app replaces a working enrollment.
func PathCount(data []byte) (int, error) {
	p, err := multipath.Parse(data)
	if err != nil {
		return 0, err
	}
	return len(p.Paths()), nil
}

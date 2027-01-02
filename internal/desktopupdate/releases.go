// Package desktopupdate discovers and downloads official desktop builds.
// It has no access to the VPN profile or service and never executes a download.
package desktopupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

type Target string

const (
	MacUniversal Target = "macOS-universal.zip"
	WindowsX64   Target = "Windows-x64.exe"
	WindowsARM64 Target = "Windows-ARM64.exe"

	Version     = "0.0.29"
	releases    = "https://github.com/irandigitalresistance/colt/releases"
	api         = "https://api.github.com/repos/irandigitalresistance/colt/releases"
	pageSize    = 30
	maxMetadata = 4 << 20
	maxAsset    = 256 << 20
)

var (
	stable      = regexp.MustCompile("^v(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})$")
	checksum    = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
	errNetwork  = errors.New("Could not reach GitHub. Check your connection and retry.")
	errMetadata = errors.New("GitHub returned an invalid release list.")
)

type Release struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
	digest  string
	target  Target
}

func (r Release) Filename() string { return "COLT-" + r.Version + "-" + string(r.target) }
func (r Release) Notes() string    { return releases + "/tag/v" + r.Version }
func (r Release) downloadURL() string {
	return releases + "/download/v" + r.Version + "/" + r.Filename()
}

func (r Release) Status() string {
	switch semver.Compare("v"+r.Version, "v"+Version) {
	case 1:
		return "Update available"
	case -1:
		return "Older than your installed version"
	default:
		return "Installed version"
	}
}

type releaseRow struct {
	Tag        string `json:"tag_name"`
	Draft      *bool  `json:"draft"`
	Prerelease *bool  `json:"prerelease"`
	Assets     []struct {
		Name, State, Digest string
		Size                int64
		URL                 string `json:"browser_download_url"`
	}
}

func (row releaseRow) match(target Target) (Release, bool) {
	if row.Draft == nil || *row.Draft || row.Prerelease == nil || *row.Prerelease || !stable.MatchString(row.Tag) {
		return Release{}, false
	}
	r := Release{Version: strings.TrimPrefix(row.Tag, "v"), target: target}
	for _, asset := range row.Assets {
		if asset.Name != r.Filename() {
			continue
		}
		if r.Size != 0 || asset.State != "uploaded" || asset.URL != r.downloadURL() ||
			asset.Size <= 0 || asset.Size > maxAsset || !checksum.MatchString(asset.Digest) {
			return Release{}, false
		}
		r.Size, r.digest = asset.Size, strings.TrimPrefix(asset.Digest, "sha256:")
	}
	return r, r.Size != 0
}

// Follow redirects only for a release asset, and only to GitHub's HTTPS asset hosts.
func redirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) > 0 && len(via) <= 3 && via[0].URL.Host == "github.com" && u.Scheme == "https" && u.User == nil && u.Fragment == "" {
		switch u.Host {
		case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
			return nil
		}
	}
	return errors.New("untrusted release redirect")
}

type Client struct {
	target Target
	http   *http.Client
}

func New(target Target) *Client {
	return &Client{target: target, http: &http.Client{CheckRedirect: redirect, Timeout: 15 * time.Minute}}
}

func (c *Client) get(ctx context.Context, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errMetadata
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "COLT-Desktop")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errNetwork
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	resp.Body.Close()
	if resp.StatusCode == 403 || resp.StatusCode == 429 {
		return nil, errors.New("GitHub limited this request. Try again later.")
	}
	return nil, fmt.Errorf("GitHub returned HTTP %d. Please retry.", resp.StatusCode)
}

func (c *Client) page(ctx context.Context, n int) ([]releaseRow, error) {
	address := fmt.Sprintf("%s?per_page=%d&page=%d", api, pageSize, n)
	resp, err := c.get(ctx, address, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadata+1))
	if err != nil {
		return nil, errNetwork
	}
	var rows []releaseRow
	if len(data) > maxMetadata || json.Unmarshal(data, &rows) != nil || rows == nil || len(rows) > pageSize {
		return nil, errMetadata
	}
	return rows, nil
}

// The repository's latest tag may be for Android only. Page through the stable
// builds for this machine and sort version numbers, not publication dates.
func (c *Client) List(ctx context.Context) ([]Release, error) {
	switch c.target {
	case WindowsX64, WindowsARM64, MacUniversal:
	default:
		return nil, errors.New("Unsupported desktop platform.")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	var list []Release
	seen := map[string]bool{}
	for page := 1; ; page++ {
		rows, err := c.page(ctx, page)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if r, ok := row.match(c.target); ok && !seen[r.Version] {
				list = append(list, r)
				seen[r.Version] = true
			}
		}
		if len(rows) < pageSize {
			break
		}
		if page >= 50 {
			return nil, errMetadata
		}
	}
	if len(list) == 0 {
		return nil, errors.New("No compatible stable releases with checksums were found.")
	}
	sort.Slice(list, func(i, j int) bool { return semver.Compare("v"+list[i].Version, "v"+list[j].Version) > 0 })
	return list, nil
}

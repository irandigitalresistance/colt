package desktopupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func response(data []byte) *http.Response {
	return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
}
func sample(tgt Target, ver string, data []byte) Release {
	return Release{Version: ver, target: tgt, Size: int64(len(data)), digest: fmt.Sprintf("%x", sha256.Sum256(data))}
}

type object = map[string]any

func fixture(tgt Target, ver string) object {
	r := sample(tgt, ver, []byte("sample"))
	return object{"tag_name": "v" + ver, "draft": false, "prerelease": false,
		"assets": []object{{"name": r.Filename(), "size": r.Size, "digest": "sha256:" + r.digest, "state": "uploaded", "browser_download_url": r.downloadURL()}}}
}

func TestPlatformListSkipsAndroidAndSortsNumerically(t *testing.T) {
	for _, platform := range []Target{MacUniversal, WindowsARM64, WindowsX64} {
		t.Run(string(platform), func(t *testing.T) {
			c := New(platform)
			requests := 0
			c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.String() != fmt.Sprintf("%s?per_page=30&page=%d", api, requests) || req.Header.Get("Authorization") != "" {
					t.Fatal("unexpected request")
				}
				var rows []object
				switch requests {
				case 1:
					for range pageSize {
						rows = append(rows, fixture("Android.apk", "9.0.0"))
					}
				case 2:
					for _, version := range []string{"0.0.9", "0.1.0", "0.0.9", "0.0.10", "0.2.0-rc.2"} {
						row := fixture(platform, version)
						row["assets"] = append(row["assets"].([]object), fixture("Android.apk", version)["assets"].([]object)[0])
						rows = append(rows, row)
					}
				default:
					t.Fatal("unexpected page")
				}
				data, _ := json.Marshal(rows)
				return response(data), nil
			})
			got, err := c.List(context.Background())
			if err != nil || len(got) != 3 || requests != 2 {
				t.Fatalf("got %v, %v", got, err)
			}
			for i, version := range []string{"0.1.0", "0.0.10", "0.0.9"} {
				if got[i].Filename() != "COLT-"+version+"-"+string(platform) || got[i].Notes() != releases+"/tag/v"+version {
					t.Fatal(got[i])
				}
			}
		})
	}
}

func TestRejectInvalidReleaseMetadata(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
	}{
		{"draft", true}, {"prerelease", true}, {"draft", nil}, {"tag_name", "v0.0.25/../other"}, {"tag_name", "v0.00.25"},
		{"state", "new"}, {"digest", "sha256:abcd"}, {"digest", nil}, {"size", 0}, {"size", maxAsset + 1},
		{"browser_download_url", "https://example.com/fake.exe"}, {"name", "COLT-0.0.25-Windows-ARM64.exe"}, {"duplicate", true},
	} {
		row := fixture(WindowsX64, "0.0.25")
		assets := row["assets"].([]object)
		if tc.field == "duplicate" {
			row["assets"] = append(assets, assets[0])
		} else if _, ok := row[tc.field]; ok {
			row[tc.field] = tc.value
		} else {
			assets[0][tc.field] = tc.value
		}
		data, _ := json.Marshal(row)
		var parsed releaseRow
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatal(err)
		}
		if _, ok := parsed.match(WindowsX64); ok {
			t.Errorf("accepted %s=%v", tc.field, tc.value)
		}
	}
}

func TestRedirectPolicy(t *testing.T) {
	req := func(address string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	asset := req(releases + "/download/v0.0.25/COLT-0.0.25-Windows-x64.exe")
	good := req("https://release-assets.githubusercontent.com/asset?temporary=value")
	if err := redirect(good, []*http.Request{asset}); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"http://release-assets.githubusercontent.com/file", "https://release-assets.githubusercontent.com.invalid/file", "https://user@objects.githubusercontent.com/file", "https://objects.githubusercontent.com:8888/file", "https://example.com/file"} {
		if redirect(req(url), []*http.Request{asset}) == nil {
			t.Errorf("accepted %s", url)
		}
	}
	if redirect(good, []*http.Request{req(api)}) == nil || redirect(good, []*http.Request{asset, good, good, good}) == nil {
		t.Fatal("unsafe redirects")
	}
}

func TestRejectRateLimitsAndBadResponses(t *testing.T) {
	for _, tc := range []struct {
		code int
		data string
	}{
		{403, ""}, {429, ""}, {500, ""}, {200, "{}"}, {200, "null"}, {200, "[]"}, {200, strings.Repeat(" ", maxMetadata) + "[]"},
	} {
		c := New(MacUniversal)
		c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			r := response([]byte(tc.data))
			r.StatusCode = tc.code
			return r, nil
		})
		if _, err := c.List(context.Background()); err == nil {
			t.Fatal("invalid API response accepted")
		}
	}
}

func TestVersionAndPackageMetadata(t *testing.T) {
	if (Release{Version: Version}).Status() != "Installed version" || (Release{Version: "0.0.1"}).Status() != "Older than your installed version" || (Release{Version: "2.0.0"}).Status() != "Update available" {
		t.Fatal("version comparison")
	}
	for _, name := range []string{"macos/app/Info.plist", "windows/COLT.exe.manifest", "windows/versioninfo.json"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "client", name))
		if err != nil || !bytes.Contains(b, []byte(Version)) {
			t.Errorf("update %s to %s", name, Version)
		}
	}
}

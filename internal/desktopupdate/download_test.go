package desktopupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Minimal file headers without any executable code.
func peHeader(machine uint16) []byte {
	var b bytes.Buffer
	size := binary.Size(pe.OptionalHeader64{})
	binary.Write(&b, binary.LittleEndian, pe.FileHeader{Machine: machine, SizeOfOptionalHeader: uint16(size), Characteristics: pe.IMAGE_FILE_EXECUTABLE_IMAGE})
	binary.Write(&b, binary.LittleEndian, pe.OptionalHeader64{Magic: 0x20b, NumberOfRvaAndSizes: 16})
	return b.Bytes()
}
func zipHeader(version string, cpus ...macho.Cpu) []byte {
	var b, app bytes.Buffer
	binary.Write(&app, binary.BigEndian, []uint32{macho.MagicFat, uint32(len(cpus))})
	for i, cpu := range cpus {
		binary.Write(&app, binary.BigEndian, macho.FatArchHeader{Cpu: cpu, Offset: uint32(8 + 20*len(cpus) + 32*i), Size: 32})
	}
	for _, cpu := range cpus {
		binary.Write(&app, binary.LittleEndian, macho.FileHeader{Magic: macho.Magic64, Cpu: cpu, Type: macho.TypeExec})
		app.Write(make([]byte, 4))
	}
	w := zip.NewWriter(&b)
	file, _ := w.Create("COLT.app/Contents/MacOS/COLT")
	file.Write(app.Bytes())
	plist, _ := w.Create("COLT.app/Contents/Info.plist")
	plist.Write([]byte("<plist><dict><key>CFBundleExecutable</key><string>COLT</string><key>CFBundleIdentifier</key><string>org.irandigitalresistance.colt.macos</string><key>CFBundleShortVersionString</key><string>" + version + "</string></dict></plist>"))
	w.Close()
	return b.Bytes()
}
func mockAsset(t *testing.T, r Release, contents []byte) *Client {
	c := New(r.target)
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != r.downloadURL() || req.Method != "GET" || req.Header.Get("Authorization") != "" {
			t.Fatal("incorrect asset request")
		}
		res := response(contents)
		res.ContentLength = -1
		return res, nil
	})
	return c
}

func TestDownloadVerifiesAndDoesNotOverwrite(t *testing.T) {
	for platform, contents := range map[Target][]byte{
		WindowsX64:   peHeader(pe.IMAGE_FILE_MACHINE_AMD64),
		WindowsARM64: peHeader(pe.IMAGE_FILE_MACHINE_ARM64),
		MacUniversal: zipHeader(Version, macho.CpuAmd64, macho.CpuArm64),
	} {
		t.Run(string(platform), func(t *testing.T) {
			dir := t.TempDir()
			r := sample(platform, Version, contents)
			c := mockAsset(t, r, contents)
			existing := filepath.Join(dir, r.Filename())
			if err := os.WriteFile(existing, []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			last := -1
			saved, err := c.Download(context.Background(), r, dir, func(p int) {
				if p <= last || p > 100 {
					t.Fatal("bad progress")
				}
				last = p
			})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(saved, " (2)"+filepath.Ext(existing)) || last != 100 {
				t.Fatal(saved, last)
			}
			if original, _ := os.ReadFile(existing); string(original) != "existing" {
				t.Fatal("existing file overwritten")
			}
			if b, err := os.ReadFile(filepath.Join(dir, saved)); err != nil || !bytes.Equal(b, contents) {
				t.Fatalf("saved file differs: %v", err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 2 {
				t.Fatal("partial file remains")
			}
		})
	}
}

func TestBadDownloadNeverPublished(t *testing.T) {
	data := peHeader(pe.IMAGE_FILE_MACHINE_AMD64)
	r := sample(WindowsX64, Version, data)
	oneCPU := zipHeader(Version, macho.CpuAmd64)
	wrongVersion := zipHeader("1.2.3", macho.CpuArm64, macho.CpuAmd64)
	for _, tc := range []struct {
		name     string
		release  Release
		contents []byte
		want     error
	}{
		{"truncated", r, data[:5], errSize},
		{"oversized", r, append(bytes.Clone(data), 1), errSize},
		{"corrupt", r, make([]byte, len(data)), errDigest},
		{"wrong machine", sample(WindowsARM64, Version, data), data, errFormat},
		{"not universal", sample(MacUniversal, Version, oneCPU), oneCPU, errFormat},
		{"incorrect version", sample(MacUniversal, Version, wrongVersion), wrongVersion, errFormat},
		{"not a zip", sample(MacUniversal, Version, data), data, errFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := mockAsset(t, tc.release, tc.contents)
			if _, err := c.Download(context.Background(), tc.release, dir, nil); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatal("partial file remains")
			}
		})
	}
}

func TestCancelRemovesPartialFile(t *testing.T) {
	data := make([]byte, 256<<10)
	r := sample(WindowsX64, Version, data)
	c := mockAsset(t, r, data)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	_, err := c.Download(ctx, r, dir, func(p int) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("partial file remains")
	}
}

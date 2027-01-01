package desktopupdate

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"debug/pe"
	"encoding/xml"
	"io"
	"os"
)

// SHA-256 binds the bytes to the release. Also reject an accidentally
// mislabeled executable or a ZIP for another application.
func validPackage(f *os.File, r Release) bool {
	switch r.target {
	case WindowsX64, WindowsARM64:
		exe, err := pe.NewFile(f)
		if err != nil {
			return false
		}
		defer exe.Close()
		_, is64 := exe.OptionalHeader.(*pe.OptionalHeader64)
		return is64 && exe.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE != 0 && exe.Characteristics&pe.IMAGE_FILE_DLL == 0 &&
			((r.target == WindowsX64 && exe.Machine == pe.IMAGE_FILE_MACHINE_AMD64) ||
				(r.target == WindowsARM64 && exe.Machine == pe.IMAGE_FILE_MACHINE_ARM64))
	case MacUniversal:
		z, err := zip.NewReader(f, r.Size)
		if err != nil {
			return false
		}
		plist, ok := member(z, "Info.plist", 128<<10)
		if !ok || !validPlist(plist, r.Version) {
			return false
		}
		app, ok := member(z, "MacOS/COLT", 24<<20)
		if !ok {
			return false
		}
		universal, err := macho.NewFatFile(bytes.NewReader(app))
		if err != nil {
			return false
		}
		defer universal.Close()
		var arm, intel bool
		for _, arch := range universal.Arches {
			if arch.Type != macho.TypeExec {
				return false
			}
			switch arch.Cpu {
			case macho.CpuArm64:
				arm = true
			case macho.CpuAmd64:
				intel = true
			}
		}
		return arm && intel
	}
	return false
}

func member(z *zip.Reader, path string, limit int64) ([]byte, bool) {
	var picked *zip.File
	for _, entry := range z.File {
		if entry.Name == "COLT.app/Contents/"+path {
			if picked != nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(limit) {
				return nil, false
			}
			picked = entry
		}
	}
	if picked == nil {
		return nil, false
	}
	reader, err := picked.Open()
	if err != nil {
		return nil, false
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	return data, err == nil && int64(len(data)) <= limit
}

func validPlist(data []byte, version string) bool {
	var plist struct {
		Dict struct {
			Elements []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if xml.Unmarshal(data, &plist) != nil {
		return false
	}
	fields := map[string]string{}
	items := plist.Dict.Elements
	for i := 0; i+1 < len(items); i += 2 {
		if items[i].XMLName.Local == "key" && items[i+1].XMLName.Local == "string" {
			fields[items[i].Value] = items[i+1].Value
		}
	}
	return fields["CFBundleIdentifier"] == "org.irandigitalresistance.colt.macos" &&
		fields["CFBundleShortVersionString"] == version && fields["CFBundleExecutable"] == "COLT"
}

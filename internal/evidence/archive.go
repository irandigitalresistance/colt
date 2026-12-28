package evidence

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/irandigitalresistance/colt/internal/disk"
)

var ErrArchiveFull = errors.New("archive budget would be exceeded")

type ArchiveEntry struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"sha256"`
}

type ArchiveManifest struct {
	Version    int            `json:"version"`
	Experiment string         `json:"experiment"`
	Entries    []ArchiveEntry `json:"entries"`
}

type ArchiveIndex struct {
	Experiment string `json:"experiment"`
	Archive    string `json:"archive"`
	Bytes      int64  `json:"bytes"`
}

type ArchiveInput struct {
	Name string
	Path string
}

func validEntry(name string) bool {
	switch name {
	case "report.json", "simulator.zip", "trials.json", "resources.json", "restoration.json":
		return true
	}
	base := strings.TrimPrefix(name, "logs/")
	return base != name && strings.HasSuffix(base, ".jsonl") && disk.ValidLabel(strings.TrimSuffix(base, ".jsonl"))
}

// Archive verifies a complete copy before updating the index. The caller owns
// the live recording and can release it only after this operation succeeds.
func Archive(dir, id string, inputs []ArchiveInput, quota int64) (ArchiveIndex, error) {
	if !disk.ValidLabel(id) || quota <= 0 || len(inputs) == 0 || len(inputs) > 400 {
		return ArchiveIndex{}, errors.New("invalid archive experiment, budget or file count")
	}
	release, err := disk.Lock(filepath.Join(dir, ".archive.lock"))
	if err != nil {
		return ArchiveIndex{}, err
	}
	defer release()
	name := id + ".zip"
	path := filepath.Join(dir, name)
	existing, err := ListArchives(dir)
	if err != nil {
		return ArchiveIndex{}, err
	}
	for _, entry := range existing {
		if entry.Experiment == id {
			current, err := VerifyArchive(path)
			if err != nil {
				return ArchiveIndex{}, err
			}
			if err := sameArchive(current, inputs); err != nil {
				return ArchiveIndex{}, err
			}
			return entry, nil
		}
	}
	info, err := os.Stat(path)
	if err == nil {
		current, err := VerifyArchive(path)
		if err != nil {
			return ArchiveIndex{}, err
		}
		if current.Experiment != id {
			return ArchiveIndex{}, errors.New("unindexed archive has a different experiment")
		}
		if err := sameArchive(current, inputs); err != nil {
			return ArchiveIndex{}, err
		}
		return indexArchive(dir, existing, ArchiveIndex{id, name, info.Size()})
	}
	if !errors.Is(err, os.ErrNotExist) {
		return ArchiveIndex{}, err
	}
	free, err := availableBudget(dir, quota)
	if err != nil {
		return ArchiveIndex{}, err
	}
	size, err := createArchive(dir, path, id, inputs, free)
	if err != nil {
		return ArchiveIndex{}, err
	}
	return indexArchive(dir, existing, ArchiveIndex{id, name, size})
}

func indexArchive(dir string, existing []ArchiveIndex, entry ArchiveIndex) (ArchiveIndex, error) {
	items := append(existing, entry)
	sort.Slice(items, func(i, j int) bool { return items[i].Experiment < items[j].Experiment })
	return entry, disk.WriteJSON(filepath.Join(dir, "index.json"), items)
}

func ListArchives(dir string) ([]ArchiveIndex, error) {
	items := []ArchiveIndex{}
	err := disk.ReadJSON(filepath.Join(dir, "index.json"), &items)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	return items, err
}

func sameArchive(manifest ArchiveManifest, inputs []ArchiveInput) error {
	entries := make(map[string]ArchiveEntry)
	for _, entry := range manifest.Entries {
		entries[entry.Name] = entry
	}
	if len(entries) != len(inputs) {
		return errors.New("existing archive contains a different set of files")
	}
	for _, input := range inputs {
		entry, err := measure(input, io.Discard)
		expected, ok := entries[entry.Name]
		if err != nil {
			return err
		}
		if !ok || entry != expected {
			return errors.New("existing archive differs from supplied recording")
		}
		delete(entries, entry.Name)
	}
	return nil
}

func availableBudget(dir string, quota int64) (int64, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".zip") || strings.HasPrefix(file.Name(), ".archive-writing-") {
			info, err := file.Info()
			if err != nil {
				return 0, err
			}
			quota -= info.Size()
		}
	}
	if quota <= 0 {
		return 0, ErrArchiveFull
	}
	return quota, nil
}

type limitedWriter struct {
	writer io.Writer
	limit  int64
}

func (w *limitedWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.limit {
		return 0, ErrArchiveFull
	}
	n, err := w.writer.Write(b)
	w.limit -= int64(n)
	return n, err
}

func createArchive(dir, path, id string, inputs []ArchiveInput, free int64) (int64, error) {
	tmp, err := os.CreateTemp(dir, ".archive-writing-")
	if err != nil {
		return 0, err
	}
	defer tmp.Close()
	defer os.Remove(tmp.Name())
	manifest, err := writeArchive(&limitedWriter{tmp, free}, id, inputs)
	if err != nil {
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	actual, err := VerifyArchive(tmp.Name())
	if err != nil || actual.Experiment != manifest.Experiment {
		return 0, errors.Join(err, errors.New("archive verification failed"))
	}
	info, err := os.Stat(tmp.Name())
	if err != nil {
		return 0, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return 0, err
	}
	return info.Size(), disk.SyncDir(dir)
}

func writeArchive(dst io.Writer, id string, inputs []ArchiveInput) (ArchiveManifest, error) {
	manifest := ArchiveManifest{Version: 1, Experiment: id}
	z := zip.NewWriter(dst)
	seen := map[string]bool{}
	for _, input := range inputs {
		if !validEntry(input.Name) || seen[input.Name] {
			return manifest, errors.New("invalid or duplicate archive entry")
		}
		seen[input.Name] = true
		out, err := z.CreateHeader(&zip.FileHeader{Name: input.Name, Method: zip.Store})
		if err != nil {
			return manifest, err
		}
		entry, err := measure(input, out)
		if err != nil {
			return manifest, err
		}
		manifest.Entries = append(manifest.Entries, entry)
	}
	header, err := z.Create("manifest.json")
	if err != nil {
		return manifest, err
	}
	if err := json.NewEncoder(header).Encode(manifest); err != nil {
		return manifest, err
	}
	return manifest, z.Close()
}

func measure(input ArchiveInput, dst io.Writer) (ArchiveEntry, error) {
	entry := ArchiveEntry{Name: input.Name}
	if !validEntry(input.Name) {
		return entry, errors.New("invalid archive entry")
	}
	f, err := os.Open(input.Path)
	if err != nil {
		return entry, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return entry, errors.Join(err, errors.New("expected a closed regular recording file"))
	}
	h := sha256.New()
	entry.Bytes, err = io.Copy(io.MultiWriter(dst, h), f)
	entry.Digest = hex.EncodeToString(h.Sum(nil))
	if err == nil {
		after, statErr := f.Stat()
		if statErr != nil || info.Size() != entry.Bytes || (after != nil && !after.ModTime().Equal(info.ModTime())) {
			err = errors.New("recording changed while archiving")
		}
	}
	return entry, err
}

func VerifyArchive(path string) (ArchiveManifest, error) {
	var manifest ArchiveManifest
	z, err := zip.OpenReader(path)
	if err != nil {
		return manifest, err
	}
	defer z.Close()
	files := make(map[string]*zip.File)
	for _, file := range z.File {
		if files[file.Name] != nil || (file.Name != "manifest.json" && !validEntry(file.Name)) {
			return manifest, errors.New("archive contains an invalid entry")
		}
		files[file.Name] = file
	}
	meta := files["manifest.json"]
	if meta == nil || meta.UncompressedSize64 > 1<<20 {
		return manifest, errors.New("archive manifest missing or too large")
	}
	r, err := meta.Open()
	if err != nil {
		return manifest, err
	}
	err = disk.Decode(r, &manifest)
	r.Close()
	delete(files, "manifest.json")
	if err != nil || manifest.Version != 1 || !disk.ValidLabel(manifest.Experiment) ||
		len(files) == 0 || len(files) != len(manifest.Entries) {
		return manifest, errors.New("archive manifest is invalid")
	}
	for _, entry := range manifest.Entries {
		file := files[entry.Name]
		if file == nil || entry.Bytes < 0 || uint64(entry.Bytes) != file.UncompressedSize64 {
			return manifest, errors.New("archive entry missing or length mismatch")
		}
		if err := verifyEntry(file, entry); err != nil {
			return manifest, fmt.Errorf("archive verification failed for %s: %w", entry.Name, err)
		}
		delete(files, entry.Name)
	}
	return manifest, nil
}

func verifyEntry(file *zip.File, entry ArchiveEntry) error {
	r, err := file.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(r, entry.Bytes+1))
	if err != nil {
		return err
	}
	if n != entry.Bytes || hex.EncodeToString(hash.Sum(nil)) != entry.Digest {
		return errors.New("recorded digest does not match")
	}
	return nil
}

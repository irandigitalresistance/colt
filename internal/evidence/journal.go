// Package evidence records observations without logging connection credentials.
package evidence

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/profile"
)

const (
	DefaultLogMB = 50
	maxLogLine   = 16 * 1024
	segmentHead  = ".segment-"
	bytesPerMB   = 1000000
)

type Event struct {
	Experiment string `json:"experiment"`
	Client     string `json:"client"`
	Transfer   string `json:"transfer"`
	Attempt    int    `json:"attempt"`
	Method     string `json:"method"`
	Direction  string `json:"direction,omitempty"`
	Condition  string `json:"condition"`
	Side       string `json:"side"`
	Kind       string `json:"kind"`
	Category   string `json:"category,omitempty"`
	Source     string `json:"clock"`
	ClockNS    int64  `json:"elapsed_ns"`
	WallMS     int64  `json:"wall_ms"`
	Verified   int64  `json:"verified_bytes,omitempty"`
}

type Journal struct {
	root, side, source string
	start              time.Time
}

type LogStatus struct {
	LimitBytes int64 `json:"limit_bytes"`
	UsedBytes  int64 `json:"used_bytes"`
	Files      int   `json:"files"`
}

type logConfig struct {
	MaxBytes int64 `json:"max_bytes"`
}

type logFile struct {
	path     string
	size     int64
	sequence uint64
	modified time.Time
}

func LogBytes(mb int64) (int64, error) {
	if mb < 0 || mb > math.MaxInt64/bytesPerMB {
		return 0, errors.New("log size must be a positive number of MB")
	}
	return mb * bytesPerMB, nil
}

func logLimit(root string) (int64, error) {
	var c logConfig
	err := disk.ReadJSON(filepath.Join(root, "event-retention.json"), &c)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultLogMB * bytesPerMB, nil
	}
	if err != nil {
		return 0, err
	}
	if c.MaxBytes <= 0 {
		return 0, errors.New("invalid event retention limit")
	}
	return c.MaxBytes, nil
}

func ConfigureLogs(root string, bytes int64) error {
	if bytes < 0 {
		return errors.New("invalid event retention limit")
	}
	release, err := disk.WaitLock(filepath.Join(root, ".events.lock"), false)
	if err != nil {
		return err
	}
	defer release()
	dir := filepath.Join(root, "events")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if bytes == 0 {
		bytes, err = logLimit(root)
		if err != nil {
			return err
		}
	}
	// Commit a smaller policy only after the retained data fits it.
	files, used, err := listLogs(dir)
	if err != nil {
		return err
	}
	for used > bytes && len(files) > 1 {
		if err := os.Remove(files[0].path); err != nil {
			return err
		}
		used -= files[0].size
		files = files[1:]
	}
	if used > bytes {
		if err := retainTail(files[0], bytes); err != nil {
			return err
		}
	}
	var current logConfig
	path := filepath.Join(root, "event-retention.json")
	if err := disk.ReadJSON(path, &current); err == nil && current.MaxBytes == bytes {
		return nil
	}
	return disk.WriteJSON(path, logConfig{MaxBytes: bytes})
}

func JournalStatus(root string) (LogStatus, error) {
	release, err := disk.WaitLock(filepath.Join(root, ".events.lock"), true)
	if err != nil {
		return LogStatus{}, err
	}
	defer release()
	bytes, err := logLimit(root)
	if err != nil {
		return LogStatus{}, err
	}
	files, used, err := listLogs(filepath.Join(root, "events"))
	return LogStatus{LimitBytes: bytes, UsedBytes: used, Files: len(files)}, err
}

func NewJournal(root, side string, bytes int64) (*Journal, error) {
	source, err := profile.Token()
	if err != nil {
		return nil, err
	}
	if err := ConfigureLogs(root, bytes); err != nil {
		return nil, err
	}
	return &Journal{root: root, side: side, source: source[:24], start: time.Now()}, nil
}

func (j *Journal) Emit(event Event) error {
	if !disk.ValidLabel(event.Experiment) {
		return errors.New("invalid experiment ID")
	}
	release, err := disk.WaitLock(filepath.Join(j.root, ".events.lock"), false)
	if err != nil {
		return err
	}
	defer release()
	event.Side, event.Source = j.side, j.source
	event.ClockNS, event.WallMS = time.Since(j.start).Nanoseconds(), time.Now().UnixMilli()
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	line := append(data, '\n')
	limit, err := logLimit(j.root)
	if err != nil {
		return err
	}
	if len(line) > maxLogLine {
		return errors.New("event entry is too large")
	}
	if int64(len(line)) > limit {
		return nil
	}
	return appendLog(filepath.Join(j.root, "events"), limit, line)
}

func appendLog(dir string, limit int64, line []byte) error {
	files, used, err := listLogs(dir)
	if err != nil {
		return err
	}
	size := int64(len(line))
	target := logFile{sequence: 1}
	if len(files) != 0 {
		newest := files[len(files)-1]
		if newest.sequence != 0 {
			target.sequence = newest.sequence + 1
			if newest.size+size <= max(limit/24, size) {
				target = newest
			}
		}
	}
	if target.path == "" {
		target.path = filepath.Join(dir, fmt.Sprintf("%s%020d.jsonl", segmentHead, target.sequence))
	}
	for used > limit-size && len(files) != 0 {
		if files[0].path == target.path {
			return errors.New("active event segment exceeds the log limit")
		}
		if err := os.Remove(files[0].path); err != nil {
			return err
		}
		used -= files[0].size
		files = files[1:]
	}
	f, err := os.OpenFile(target.path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	offset, err := completeTail(f, target.size)
	if err != nil {
		return err
	}
	if _, err := f.WriteAt(line, offset); err != nil {
		return errors.Join(err, f.Truncate(offset))
	}
	return nil
}

func completeTail(f *os.File, size int64) (int64, error) {
	if size == 0 {
		return 0, nil
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], size-1); err != nil {
		return 0, err
	}
	if last[0] == '\n' {
		return size, nil
	}
	start := max(0, size-maxLogLine)
	probe := make([]byte, int(size-start))
	if _, err := f.ReadAt(probe, start); err != nil {
		return 0, err
	}
	end := start + int64(bytes.LastIndexByte(probe, '\n')+1)
	if end == size {
		return size, nil
	}
	if end == start {
		end = 0
	}
	return end, f.Truncate(end)
}

func listLogs(dir string) ([]logFile, int64, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	files := make([]logFile, 0, len(entries))
	var used int64
	for _, entry := range entries {
		base, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if !ok {
			continue
		}
		var sequence uint64
		if suffix, managed := strings.CutPrefix(base, segmentHead); managed {
			sequence, err = strconv.ParseUint(suffix, 10, 64)
			if err != nil || len(suffix) != 20 || sequence == 0 {
				continue
			}
		} else if !disk.ValidLabel(base) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, 0, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		files = append(files, logFile{filepath.Join(dir, entry.Name()), info.Size(), sequence, info.ModTime()})
		used += info.Size()
	}
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if a.sequence != b.sequence {
			return a.sequence < b.sequence
		}
		if !a.modified.Equal(b.modified) {
			return a.modified.Before(b.modified)
		}
		return a.path < b.path
	})
	return files, used, nil
}

func retainTail(entry logFile, keep int64) error {
	f, err := os.OpenFile(entry.path, os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	start := entry.size - keep
	r := bufio.NewReader(io.NewSectionReader(f, start-1, keep+1))
	for {
		b, err := r.ReadByte()
		if errors.Is(err, io.EOF) {
			return f.Truncate(0)
		}
		if err != nil {
			return err
		}
		if b == '\n' {
			break
		}
		start++
	}
	n, err := io.Copy(f, io.NewSectionReader(f, start, entry.size-start))
	if err != nil {
		return err
	}
	return f.Truncate(n)
}

// ExportEvents writes retained events as JSON lines, optionally scoped to one experiment.
func ExportEvents(w io.Writer, paths []string, experiment string) error {
	if experiment != "" && !disk.ValidLabel(experiment) {
		return errors.New("choose a valid experiment label")
	}
	enc := json.NewEncoder(w)
	return readEvents(paths, func(event Event) error {
		if experiment == "" || experiment == event.Experiment {
			return enc.Encode(event)
		}
		return nil
	})
}

func readEvents(paths []string, consume func(Event) error) error {
	for i, path := range paths {
		if err := readLogPath(path, consume); err != nil {
			return fmt.Errorf("event log %d: %w", i+1, err)
		}
	}
	return nil
}

func readLogPath(path string, consume func(Event) error) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return readLog(path, false, consume)
	}
	release, err := disk.WaitLock(filepath.Join(filepath.Dir(filepath.Clean(path)), ".events.lock"), true)
	if err != nil {
		return err
	}
	defer release()
	files, _, err := listLogs(path)
	if err != nil {
		return err
	}
	for _, log := range files {
		if err := readLog(log.path, log.sequence != 0, consume); err != nil {
			return err
		}
	}
	return nil
}

func readLog(path string, managed bool, consume func(Event) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), maxLogLine+1)
	if managed {
		scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
			if atEOF && bytes.IndexByte(data, '\n') < 0 {
				return len(data), nil, nil
			}
			return bufio.ScanLines(data, atEOF)
		})
	}
	for n := 1; scanner.Scan(); n++ {
		var event Event
		if err := disk.Decode(bytes.NewReader(scanner.Bytes()), &event); err != nil {
			return fmt.Errorf("invalid event at line %d", n)
		}
		if err := consume(event); err != nil {
			return err
		}
	}
	return scanner.Err()
}

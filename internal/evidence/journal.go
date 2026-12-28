// Package evidence records observations without logging connection credentials.
package evidence

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/profile"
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
	path, side, source string
	start              time.Time
	mu                 sync.Mutex
}

func NewJournal(root, side string) (*Journal, error) {
	source, err := profile.Token()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "events"), 0700); err != nil {
		return nil, err
	}
	return &Journal{path: root, side: side, source: source[:24], start: time.Now()}, nil
}

func (j *Journal) Emit(event Event) error {
	if !disk.ValidLabel(event.Experiment) {
		return errors.New("invalid experiment ID")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	event.Side, event.Source = j.side, j.source
	event.ClockNS, event.WallMS = time.Since(j.start).Nanoseconds(), time.Now().UnixMilli()
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	path := filepath.Join(j.path, "events", event.Experiment+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}

func readEvents(paths []string, consume func(Event) error) error {
	for i, path := range paths {
		if err := readLog(path, consume); err != nil {
			return fmt.Errorf("event log %d: %w", i+1, err)
		}
	}
	return nil
}

func readLog(path string, consume func(Event) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 16384)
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

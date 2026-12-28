package transfer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/irandigitalresistance/colt/internal/disk"
)

var (
	ErrOffset    = errors.New("invalid or unconfirmed offset")
	ErrIntegrity = errors.New("fixture bytes failed verification")
	ErrConflict  = errors.New("existing transfer has different settings")
)

type Record struct {
	Spec      Spec   `json:"spec"`
	Verified  int64  `json:"verified"`
	Digest    string `json:"digest,omitempty"`
	Completed bool   `json:"completed"`
}

type Store struct {
	root  string
	locks [64]sync.Mutex
}

func NewStore(root string) *Store { return &Store{root: root} }

func (s *Store) location(client, experiment, id string) (string, func(), error) {
	if !disk.ValidLabel(client) || !disk.ValidLabel(experiment) || !disk.ValidLabel(id) {
		return "", nil, ErrConflict
	}
	path := filepath.Join(s.root, client, experiment, id)
	h := fnv.New32a()
	h.Write([]byte(path))
	lock := &s.locks[h.Sum32()%uint32(len(s.locks))]
	lock.Lock()
	return path, lock.Unlock, nil
}

func readRecord(path string) (Record, error) {
	var r Record
	err := disk.ReadJSON(filepath.Join(path, "record.json"), &r)
	if err != nil {
		return r, err
	}
	if err := r.Spec.Validate(); err != nil {
		return r, err
	}
	if r.Verified < 0 || r.Verified > r.Spec.Size ||
		(r.Verified != r.Spec.Size && r.Verified%ChunkSize != 0) ||
		(r.Completed && (r.Verified != r.Spec.Size || len(r.Digest) != 64)) {
		return r, ErrIntegrity
	}
	return r, nil
}

func (s *Store) Begin(client string, spec Spec) (Record, error) {
	if err := spec.Validate(); err != nil {
		return Record{}, err
	}
	path, unlock, err := s.location(client, spec.Experiment, spec.ID)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	r, err := readRecord(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r = Record{Spec: spec}
		return r, disk.WriteJSON(filepath.Join(path, "record.json"), r)
	case err != nil:
		return r, err
	case r.Spec != spec:
		return r, ErrConflict
	default:
		return r, nil
	}
}

func (s *Store) Read(client, experiment, id string) (Record, error) {
	path, unlock, err := s.location(client, experiment, id)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	return readRecord(path)
}

func (s *Store) WriteChunk(client, experiment, id string, offset int64, data []byte) (Record, bool, error) {
	path, unlock, err := s.location(client, experiment, id)
	if err != nil {
		return Record{}, false, err
	}
	defer unlock()
	r, err := readRecord(path)
	if err != nil {
		return r, false, err
	}
	if offset > r.Verified {
		return r, false, ErrOffset
	}
	want, err := r.Spec.Fixture(offset, nil)
	if err != nil {
		return r, false, err
	}
	if !bytes.Equal(data, want) {
		return r, false, ErrIntegrity
	}
	f, err := os.OpenFile(filepath.Join(path, "fixture.bin"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return r, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return r, false, err
	}
	if info.Size() < r.Verified {
		return r, false, ErrIntegrity
	}
	if offset < r.Verified {
		// A repeated acknowledgement can follow a lost response.
		if offset+int64(len(data)) > r.Verified {
			return r, false, ErrOffset
		}
		if _, err := f.ReadAt(want, offset); err != nil || !bytes.Equal(data, want) {
			return r, false, ErrIntegrity
		}
		return r, false, nil
	}
	if info.Size() > r.Verified {
		// The bytes may have arrived before an interruption of the metadata write.
		if err := f.Truncate(r.Verified); err != nil {
			return r, false, err
		}
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return r, false, err
	}
	if err := f.Sync(); err != nil {
		return r, false, err
	}
	r.Verified += int64(len(data))
	err = disk.WriteJSON(filepath.Join(path, "record.json"), r)
	return r, err == nil, err
}

func (s *Store) Verify(client, experiment, id string) (Record, bool, error) {
	path, unlock, err := s.location(client, experiment, id)
	if err != nil {
		return Record{}, false, err
	}
	defer unlock()
	r, err := readRecord(path)
	if err != nil {
		return r, false, err
	}
	if r.Verified != r.Spec.Size {
		return r, false, ErrOffset
	}
	received, err := hashFile(filepath.Join(path, "fixture.bin"), r.Spec.Size)
	if err != nil {
		return r, false, err
	}
	expected, err := r.Spec.Digest()
	if err != nil {
		return r, false, err
	}
	if received != expected || (r.Completed && r.Digest != received) {
		return r, false, ErrIntegrity
	}
	return complete(path, r, received)
}

// Confirm records a download receipt at the sending endpoint.
func (s *Store) Confirm(client, experiment, id, digest string) (Record, bool, error) {
	path, unlock, err := s.location(client, experiment, id)
	if err != nil {
		return Record{}, false, err
	}
	defer unlock()
	r, err := readRecord(path)
	if err != nil {
		return r, false, err
	}
	if r.Completed && r.Digest == digest {
		return r, false, nil
	}
	expected, err := r.Spec.Digest()
	if err != nil {
		return r, false, err
	}
	if digest != expected {
		return r, false, ErrIntegrity
	}
	r.Verified = r.Spec.Size
	return complete(path, r, digest)
}

func complete(path string, r Record, digest string) (Record, bool, error) {
	if r.Completed {
		return r, false, nil
	}
	r.Completed, r.Digest = true, digest
	err := disk.WriteJSON(filepath.Join(path, "record.json"), r)
	return r, err == nil, err
}

func hashFile(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", ErrIntegrity
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

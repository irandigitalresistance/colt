package transfer

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/methods"
)

const (
	ChunkSize = 64 * 1024
	MaxSize   = 128 * 1024 * 1024
)

type Spec struct {
	Experiment string `json:"experiment"`
	ID         string `json:"id"`
	Direction  string `json:"direction"`
	Condition  string `json:"condition"`
	Size       int64  `json:"size"`
}

func (s Spec) Validate() error {
	if !disk.ValidLabel(s.Experiment) || !disk.ValidLabel(s.ID) || s.ID == "probe" ||
		(s.Direction != "upload" && s.Direction != "download") ||
		!methods.ValidCondition(s.Condition) || s.Size < 1 || s.Size > MaxSize {
		return errors.New("invalid synthetic transfer specification")
	}
	return nil
}

func (s Spec) chunkLength(offset int64) (int, error) {
	if offset < 0 || offset >= s.Size || offset%ChunkSize != 0 {
		return 0, ErrOffset
	}
	return int(min(int64(ChunkSize), s.Size-offset)), nil
}

// Fixture fills a position-dependent block of synthetic data.
func (s Spec) Fixture(offset int64, dst []byte) ([]byte, error) {
	size, err := s.chunkLength(offset)
	if err != nil {
		return nil, err
	}
	var location [8]byte
	binary.LittleEndian.PutUint64(location[:], uint64(offset))
	input := append([]byte("colt-fixture-v1\n"+s.Experiment+"\n"+s.ID+"\n"+s.Direction+"\n"), location[:]...)
	seed := sha256.Sum256(input)
	if cap(dst) < size {
		dst = make([]byte, size)
	}
	dst = dst[:size]
	rand.NewChaCha8(seed).Read(dst)
	return dst, nil
}

func (s Spec) Digest() (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	hash := sha256.New()
	var buf [ChunkSize]byte
	for offset := int64(0); offset < s.Size; offset += ChunkSize {
		chunk, err := s.Fixture(offset, buf[:])
		if err != nil {
			return "", err
		}
		hash.Write(chunk)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

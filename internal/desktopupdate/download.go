package desktopupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	errStorage = errors.New("Cannot save the update. Check your Downloads folder and free space.")
	errSize    = errors.New("The download size differs from GitHub. Nothing was saved.")
	errDigest  = errors.New("SHA-256 verification failed. Nothing was saved.")
	errFormat  = errors.New("The file does not match the selected platform. Nothing was saved.")
)

// Download accepts a release obtained from List, never an arbitrary URL or
// filename. Publish only verified files, without replacing an earlier copy.
func (c *Client) Download(ctx context.Context, r Release, folder string, progress func(int)) (string, error) {
	if r.target != c.target || !stable.MatchString("v"+r.Version) || r.Size <= 0 || r.Size > maxAsset || !checksum.MatchString("sha256:"+r.digest) {
		return "", errMetadata
	}
	if !filepath.IsAbs(folder) {
		return "", errStorage
	}
	resp, err := c.get(ctx, r.downloadURL(), "application/octet-stream")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != r.Size {
		return "", errSize
	}
	f, err := os.CreateTemp(folder, ".COLT-*.partial")
	if err != nil {
		return "", errStorage
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err = receive(ctx, r, resp.Body, f, progress); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", errStorage
	}
	if !validPackage(f, r) {
		return "", errFormat
	}
	if f.Close() != nil {
		return "", errStorage
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if markDownload(tmp, r.downloadURL()) != nil {
		return "", errStorage
	}
	ext := filepath.Ext(r.Filename())
	for n := 1; n <= 999; n++ {
		name := r.Filename()
		if n > 1 {
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err = moveExclusive(tmp, filepath.Join(folder, name))
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", errStorage
		}
	}
	return "", errStorage
}

func receive(ctx context.Context, r Release, src io.Reader, dst io.Writer, progress func(int)) error {
	digest := sha256.New()
	out := io.MultiWriter(dst, digest)
	var written int64
	last := -1
	buf := make([]byte, 64*1024)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := src.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > r.Size {
				return errSize
			}
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				return errStorage
			}
			percent := int(written * 100 / r.Size)
			if percent != last && progress != nil {
				progress(percent)
			}
			last = percent
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return errNetwork
		}
	}
	if written != r.Size {
		return errSize
	}
	if hex.EncodeToString(digest.Sum(nil)) != r.digest {
		return errDigest
	}
	return nil
}

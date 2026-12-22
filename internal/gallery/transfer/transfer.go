// Package transfer implements streaming copies, digests, atomic no-overwrite commits,
// retries and destination locking.
package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

// ErrExists is returned when a commit target already exists.
var ErrExists = errors.New("target already exists")

// HashFile returns size and SHA-256 of a file.
func HashFile(p string) (int64, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return n, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// SafeTarget validates rel and returns the absolute target path. With mkdir, missing
// parent directories are created. Existing components must be real directories
// (no symlinks), so writes can never escape dest.
func SafeTarget(dest, rel string, mkdir bool) (string, error) {
	if !source.ValidRel(rel) {
		return "", fmt.Errorf("unsafe relative path %q", rel)
	}
	segs := strings.Split(rel, "/")
	cur := dest
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		last := i == len(segs)-1
		fi, err := os.Lstat(cur)
		switch {
		case err == nil && fi.Mode()&fs.ModeSymlink != 0:
			return "", fmt.Errorf("%s: path contains a symlink", rel)
		case err == nil && !last && !fi.IsDir():
			return "", fmt.Errorf("%s: %s is not a directory", rel, seg)
		case err != nil && os.IsNotExist(err) && !last && mkdir:
			if err := os.Mkdir(cur, 0o755); err != nil && !os.IsExist(err) {
				return "", err
			}
		case err != nil && !os.IsNotExist(err):
			return "", err
		}
	}
	return cur, nil
}

// CommitNoReplace moves tmp to final without ever overwriting an existing file.
func CommitNoReplace(tmp, final string) error {
	err := os.Link(tmp, final)
	if err == nil {
		// The target is committed; a leftover temp file should not report a failed commit.
		_ = os.Remove(tmp)
		return nil
	}
	if os.IsExist(err) {
		return ErrExists
	}
	// File systems without hard links (some NAS/exFAT): check then rename under the destination lock.
	if _, serr := os.Lstat(final); serr == nil {
		return ErrExists
	} else if !os.IsNotExist(serr) {
		return serr
	}
	return os.Rename(tmp, final)
}

// Temporary marks errors worth retrying. RetryAfter may be set by network sources.
type Temporary interface {
	Temporary() bool
}

// RetryAfter lets an error request a specific delay.
type RetryAfter interface {
	RetryAfter() time.Duration
}

// FetchResult describes a completed download into a temp file.
type FetchResult struct {
	Size   int64
	SHA256 string
}

// Fetch streams res into tmp, resuming from an existing partial file when allowed.
// It retries temporary errors with exponential backoff and returns login errors immediately.
func Fetch(ctx context.Context, src cloud.Downloader, res model.Resource, tmp string, resume bool, retries int) (*FetchResult, error) {
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			d := time.Duration(1<<min(attempt, 7))*200*time.Millisecond + time.Duration(rand.Intn(200))*time.Millisecond
			var ra RetryAfter
			if errors.As(lastErr, &ra) && ra.RetryAfter() > 0 {
				d = ra.RetryAfter()
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(d):
			}
		}
		r, err := fetchOnce(ctx, src, res, tmp, resume)
		if err == nil {
			return r, nil
		}
		lastErr = err
		var t Temporary
		if apperr.Code(err) == apperr.Login || ctx.Err() != nil || !(errors.As(err, &t) && t.Temporary()) {
			return nil, err
		}
	}
	return nil, lastErr
}

func fetchOnce(ctx context.Context, src cloud.Downloader, res model.Resource, tmp string, resume bool) (*FetchResult, error) {
	h := sha256.New()
	var offset int64
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if resume {
		if fi, err := os.Stat(tmp); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 && (res.Size < 0 || fi.Size() <= res.Size) {
			f, err := os.Open(tmp)
			if err == nil {
				n, cerr := io.Copy(h, f)
				f.Close()
				if cerr == nil {
					offset = n
					flags = os.O_WRONLY | os.O_APPEND
				} else {
					h.Reset()
				}
			}
		}
	}
	rc, err := src.OpenStream(ctx, res, offset)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	out, err := os.OpenFile(tmp, flags, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(io.MultiWriter(out, h), ctxReader{ctx, rc})
	if cerr := out.Sync(); err == nil {
		err = cerr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	return &FetchResult{Size: offset + n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Lock takes an exclusive, non-blocking lock on the destination.
type Lock struct{ f *os.File }

// AcquireLock locks dir/lock. It fails immediately if another writer holds it.
func AcquireLock(dir string) (*Lock, error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("another export is writing to this destination")
	}
	return &Lock{f: f}, nil
}

// Release unlocks.
func (l *Lock) Release() {
	unlockFile(l.f)
	l.f.Close()
}

// WriteFileAtomic writes data to final via a temp file in the same directory. When
// replace is false an existing target is never overwritten.
func WriteFileAtomic(final string, data []byte, replace bool) error {
	dir := filepath.Dir(final)
	f, err := os.CreateTemp(dir, ".hwp-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	if replace {
		return os.Rename(tmp, final)
	}
	return CommitNoReplace(tmp, final)
}

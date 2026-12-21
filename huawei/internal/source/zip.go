package source

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// Limits protecting against decompression bombs.
const (
	maxEntrySize  = 1 << 40 // 1 TiB per entry
	maxRatio      = 200     // uncompressed/compressed above this is suspicious...
	ratioMinBytes = 64 << 20
)

// NewZip returns a source reading a ZIP archive in place (no extraction).
func NewZip(p string) (Source, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	r, err := zip.OpenReader(p)
	if err != nil {
		return nil, fmt.Errorf("open zip %s: %w", p, err)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		r.Close()
		return nil, err
	}
	sum := sha256.Sum256([]byte(abs))
	z := &zipBackend{r: r}
	key := "zip:" + filepath.Base(p) + ":" + strconv.FormatInt(fi.Size(), 10) + ":" + hex.EncodeToString(sum[:6])
	return &zipSource{offline: offline{key: key, be: z}, z: z}, nil
}

type zipSource struct {
	offline
	z *zipBackend
}

func (s *zipSource) Close() error { return s.z.r.Close() }

func (o *offline) Close() error { return nil }

type zipBackend struct {
	r       *zip.ReadCloser
	allowed map[int]bool
}

func checkZipEntry(f *zip.File) error {
	if !ValidRel(f.Name) {
		return fmt.Errorf("unsafe path")
	}
	if f.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("symlink entry")
	}
	if f.UncompressedSize64 > maxEntrySize {
		return fmt.Errorf("declared size too large")
	}
	if f.UncompressedSize64 > ratioMinBytes && f.CompressedSize64 > 0 &&
		f.UncompressedSize64/f.CompressedSize64 > maxRatio {
		return fmt.Errorf("suspicious compression ratio")
	}
	return nil
}

func (z *zipBackend) entries(ctx context.Context) ([]entry, []string, error) {
	var out []entry
	var warns []string
	seen := map[string]int{}
	z.allowed = map[int]bool{}
	for i, f := range z.r.File {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if f.FileInfo().IsDir() || f.Name == "" || f.Name[len(f.Name)-1] == '/' {
			continue
		}
		if err := checkZipEntry(f); err != nil {
			warns = append(warns, fmt.Sprintf("zip entry %q rejected: %v", f.Name, err))
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		ord := seen[f.Name]
		seen[f.Name] = ord + 1
		z.allowed[i] = true
		out = append(out, entry{
			rel: f.Name, ord: ord, size: int64(f.UncompressedSize64), locator: strconv.Itoa(i),
			version: fmt.Sprintf("crc32:%08x:%d", f.CRC32, f.UncompressedSize64),
		})
	}
	return out, warns, nil
}

// boundedReader fails if an entry yields more bytes than it declared.
type boundedReader struct {
	rc     io.ReadCloser
	remain int64
}

var errZipOverflow = errors.New("zip entry larger than declared size")

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.remain < 0 {
		return 0, errZipOverflow
	}
	if int64(len(p)) > b.remain+1 {
		p = p[:b.remain+1]
	}
	n, err := b.rc.Read(p)
	b.remain -= int64(n)
	if b.remain < 0 {
		return n + int(b.remain), errZipOverflow
	}
	return n, err
}

func (b *boundedReader) Close() error { return b.rc.Close() }

func (z *zipBackend) open(ctx context.Context, locator string, offset int64) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	i, err := strconv.Atoi(locator)
	if err != nil || i < 0 || i >= len(z.r.File) {
		return nil, fmt.Errorf("zip entry %q: %w", locator, ErrNotFound)
	}
	f := z.r.File[i]
	if z.allowed != nil && !z.allowed[i] {
		return nil, fmt.Errorf("zip entry %q is not allowed", f.Name)
	}
	if err := checkZipEntry(f); err != nil {
		return nil, fmt.Errorf("zip entry %q rejected: %v", f.Name, err)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	br := &boundedReader{rc: rc, remain: int64(f.UncompressedSize64)}
	if offset > 0 {
		if _, err := io.CopyN(io.Discard, br, offset); err != nil {
			br.Close()
			return nil, err
		}
	}
	return br, nil
}

func (z *zipBackend) readIndex() ([]byte, error) {
	for _, f := range z.r.File {
		if f.Name != IndexFileName {
			continue
		}
		if err := checkZipEntry(f); err != nil {
			return nil, err
		}
		if f.UncompressedSize64 > 256<<20 {
			return nil, fmt.Errorf("index file too large")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(&boundedReader{rc: rc, remain: int64(f.UncompressedSize64)})
	}
	return nil, nil
}

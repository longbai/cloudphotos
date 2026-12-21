package manifest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
)

// Verification statuses.
const (
	VerifyOK         = "ok"
	VerifyMissing    = "missing"
	VerifyCorrupted  = "corrupted"
	VerifyUnreadable = "unreadable"
)

// VerifyEntry is the check result for one committed output.
type VerifyEntry struct {
	OutputID       int64  `json:"-"`
	AssetID        string `json:"asset_id"`
	Role           string `json:"role"`
	Kind           string `json:"kind"`
	Path           string `json:"path"`
	Status         string `json:"status"`
	ExpectedSize   int64  `json:"expected_size"`
	ActualSize     *int64 `json:"actual_size"`
	ExpectedSHA256 string `json:"expected_sha256"`
	ActualSHA256   string `json:"actual_sha256,omitempty"`
	Error          string `json:"error,omitempty"`
}

// VerifyResult summarizes a full destination check.
type VerifyResult struct {
	Dest       string        `json:"dest"`
	Total      int           `json:"total"`
	OK         int           `json:"ok"`
	Missing    int           `json:"missing"`
	Corrupted  int           `json:"corrupted"`
	Unreadable int           `json:"unreadable"`
	Entries    []VerifyEntry `json:"entries"`
}

// HasDiff reports whether any file was missing, corrupted or unreadable.
func (r *VerifyResult) HasDiff() bool {
	return r.Missing > 0 || r.Corrupted > 0 || r.Unreadable > 0
}

// Verify checks every committed output in dest against its recorded size and SHA-256.
// It runs completely offline without a catalog or source, and never modifies exported files.
// Any missing or corrupted rows are flagged needs_recheck in the manifest if writable.
func Verify(ctx context.Context, dest string) (*VerifyResult, error) {
	if !Exists(dest) {
		return nil, apperr.Usagef("%s does not contain an export manifest (%s)", dest, Path(dest))
	}
	// Try read-write so we can set needs_recheck; fall back to read-only (e.g. read-only mount).
	m, err := Open(dest, false, false)
	writable := true
	if err != nil {
		writable = false
		m, err = Open(dest, false, true)
		if err != nil {
			return nil, err
		}
	}
	defer m.Close()

	outs, err := m.Outputs()
	if err != nil {
		return nil, err
	}
	res := &VerifyResult{Dest: dest, Entries: []VerifyEntry{}}
	for _, o := range outs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if o.Status != StatusCommitted {
			continue
		}
		res.Total++
		e := checkOne(dest, o)
		switch e.Status {
		case VerifyOK:
			res.OK++
		case VerifyMissing:
			res.Missing++
			if writable {
				_ = m.SetRecheck(o.ID)
			}
		case VerifyCorrupted:
			res.Corrupted++
			if writable {
				_ = m.SetRecheck(o.ID)
			}
		case VerifyUnreadable:
			res.Unreadable++
		}
		res.Entries = append(res.Entries, e)
	}
	return res, nil
}

func checkOne(dest string, o Output) VerifyEntry {
	e := VerifyEntry{
		OutputID:       o.ID,
		AssetID:        o.AssetID,
		Role:           o.Role,
		Kind:           o.Kind,
		Path:           o.RelPath,
		ExpectedSize:   o.Size,
		ExpectedSHA256: o.SHA256,
	}
	if !source.ValidRel(o.RelPath) {
		e.Status, e.Error = VerifyUnreadable, "invalid relative path in manifest"
		return e
	}
	full := filepath.Join(dest, filepath.FromSlash(o.RelPath))
	// Reject symlinks anywhere along the path.
	fi, err := lstatNoSymlink(dest, o.RelPath)
	if err != nil {
		if os.IsNotExist(err) {
			e.Status = VerifyMissing
			return e
		}
		e.Status, e.Error = VerifyUnreadable, err.Error()
		return e
	}
	if !fi.Mode().IsRegular() {
		e.Status, e.Error = VerifyCorrupted, "not a regular file"
		return e
	}
	sz := fi.Size()
	e.ActualSize = &sz
	f, err := os.Open(full)
	if err != nil {
		e.Status, e.Error = VerifyUnreadable, err.Error()
		return e
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		e.Status, e.Error = VerifyUnreadable, err.Error()
		return e
	}
	e.ActualSize = &n
	e.ActualSHA256 = hex.EncodeToString(h.Sum(nil))
	if n != o.Size || e.ActualSHA256 != o.SHA256 {
		e.Status = VerifyCorrupted
		return e
	}
	e.Status = VerifyOK
	return e
}

func lstatNoSymlink(root, rel string) (fs.FileInfo, error) {
	cur := root
	var fi fs.FileInfo
	for _, seg := range splitSlash(rel) {
		cur = filepath.Join(cur, seg)
		var err error
		fi, err = os.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, fs.ErrPermission
		}
	}
	return fi, nil
}

func splitSlash(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Package exporter executes export plans against a destination and its manifest.
package exporter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/manifest"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/planner"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/gallery/transfer"
)

// Config describes one export run.
type Config struct {
	Dest            string // absolute destination
	Src             source.Source
	Snapshot        *catalog.Snapshot
	Assets          []*model.Asset
	Renderer        *planner.Renderer
	Mode            string // planner.Mode*; "" means first export (no manifest allowed yet)
	Sidecar         bool
	SidecarXMP      bool
	TouchFile       bool
	RequireOriginal bool
	SkipRoles       map[string]bool
	DryRun          bool
	SourceID        string
	Profile         string
	Report          io.Writer // JSONL report, may be nil
	Retries         int
	NoProgress      bool      // Hide periodic counts while retaining errors and warnings.
	Progress        io.Writer // diagnostics, may be nil
}

// Summary reports what happened.
type Summary struct {
	DryRun          bool          `json:"dry_run"`
	Mode            string        `json:"mode"`
	Plan            planner.Stats `json:"plan"`
	Written         int           `json:"written"`
	Skipped         int           `json:"skipped"`
	Checked         int           `json:"checked"`
	SidecarsWritten int           `json:"sidecars_written"`
	Failed          int           `json:"failed"`
	Bytes           int64         `json:"bytes_written"`
}

// ReportRow is one JSONL report record.
type ReportRow struct {
	SchemaVersion int     `json:"schema_version"`
	AssetID       string  `json:"asset_id"`
	Role          string  `json:"role"`
	Kind          string  `json:"kind"`
	Path          string  `json:"path"`
	Action        string  `json:"action"`
	Plan          string  `json:"plan,omitempty"`
	Reason        string  `json:"reason,omitempty"`
	Bytes         *int64  `json:"bytes"`
	SHA256        *string `json:"sha256"`
	Quality       *string `json:"quality"`
	ErrorCode     *string `json:"error_code"`
	Message       string  `json:"message,omitempty"`
}

type runner struct {
	cfg   Config
	man   *manifest.Manifest
	plan  *planner.Plan
	runID int64
	tmp   string
	caps  model.Capabilities
	sum   Summary
	enc   *json.Encoder
}

func sp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (r *runner) report(row ReportRow) {
	if r.enc == nil {
		return
	}
	row.SchemaVersion = model.SchemaVersion
	_ = r.enc.Encode(row)
}

func (r *runner) logf(format string, args ...any) {
	if r.cfg.Progress != nil {
		fmt.Fprintf(r.cfg.Progress, format+"\n", args...)
	}
}

// Run plans and (unless DryRun) executes the export.
func Run(ctx context.Context, cfg Config) (*Summary, error) {
	r := &runner{cfg: cfg, caps: cfg.Snapshot.Caps}
	r.sum.DryRun, r.sum.Mode = cfg.DryRun, cfg.Mode
	if cfg.Report != nil {
		r.enc = json.NewEncoder(cfg.Report)
		r.enc.SetEscapeHTML(false)
	}
	existed := manifest.Exists(cfg.Dest)
	if existed && cfg.Mode == "" {
		return nil, apperr.Usagef("%s already has an export manifest; pass --update, --only-new or --update-errors", cfg.Dest)
	}
	mode := cfg.Mode
	if mode == "" {
		mode = planner.ModeFirst
	}
	popts := planner.Options{
		Renderer: cfg.Renderer, Mode: mode, Sidecar: cfg.Sidecar, SidecarXMP: cfg.SidecarXMP,
		RequireOriginal: cfg.RequireOriginal, SkipRoles: cfg.SkipRoles, Dest: cfg.Dest,
	}

	if cfg.DryRun {
		var outputs []manifest.Output
		failures := map[string]bool{}
		if existed {
			m, err := manifest.Open(cfg.Dest, false, true)
			if err != nil {
				return nil, err
			}
			defer m.Close()
			if err := checkBinding(m, cfg.SourceID); err != nil {
				return nil, err
			}
			if outputs, err = m.Outputs(); err != nil {
				return nil, err
			}
			if failures, err = m.UnresolvedFailures(); err != nil {
				return nil, err
			}
		}
		r.plan = planner.Build(cfg.Assets, outputs, failures, popts)
		r.dryRunReport()
		r.sum.Plan = r.plan.Stats
		return &r.sum, nil
	}

	if fi, err := os.Stat(cfg.Dest); err == nil && !fi.IsDir() {
		return nil, apperr.Usagef("%s is not a directory", cfg.Dest)
	}
	if err := os.MkdirAll(cfg.Dest, 0o755); err != nil {
		return nil, err
	}
	m, err := manifest.Open(cfg.Dest, true, false)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	r.man = m
	lock, err := transfer.AcquireLock(filepath.Join(cfg.Dest, manifest.Dir))
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	if m.Meta("source_id") == "" {
		if err := m.SetMeta("source_id", cfg.SourceID); err != nil {
			return nil, err
		}
		_ = m.SetMeta("profile", cfg.Profile)
		_ = m.SetMeta("schema_version", fmt.Sprint(model.SchemaVersion))
	} else if err := checkBinding(m, cfg.SourceID); err != nil {
		return nil, err
	}
	r.tmp = filepath.Join(cfg.Dest, manifest.Dir, "tmp")
	if err := os.MkdirAll(r.tmp, 0o700); err != nil {
		return nil, err
	}
	if err := r.recover(); err != nil {
		return nil, err
	}
	outputs, err := m.Outputs()
	if err != nil {
		return nil, err
	}
	failures, err := m.UnresolvedFailures()
	if err != nil {
		return nil, err
	}
	r.plan = planner.Build(cfg.Assets, outputs, failures, popts)
	r.sum.Plan = r.plan.Stats
	if r.runID, err = m.BeginRun(mode, cfg.Profile, cfg.Renderer.Key()); err != nil {
		return nil, err
	}

	var stop error
	total := len(r.plan.Assets)
	for i, ap := range r.plan.Assets {
		if err := ctx.Err(); err != nil {
			stop = err
			break
		}
		for _, it := range ap.Media {
			if stop = r.execMedia(ctx, it); stop != nil {
				break
			}
		}
		if stop == nil && ap.Sidecar != nil {
			r.execSidecar(ap)
		}
		if stop == nil && ap.SidecarXMP != nil {
			r.execSidecarXMP(ap)
		}
		if stop != nil {
			break
		}
		if !r.cfg.NoProgress && (i+1)%100 == 0 {
			r.logf("export: %d/%d items processed", i+1, total)
		}
	}
	status := "completed"
	switch {
	case stop != nil:
		status = "aborted"
	case r.sum.Failed > 0:
		status = "partial"
	default:
		r.cleanupTmp()
	}
	_ = m.FinishRun(r.runID, status, r.sum.Written+r.sum.SidecarsWritten, r.sum.Skipped, r.sum.Failed)
	if stop != nil {
		if apperr.Code(stop) == apperr.Login {
			return &r.sum, stop
		}
		return &r.sum, apperr.Wrap(apperr.Partial, fmt.Errorf("export interrupted: %w", stop))
	}
	if r.sum.Failed > 0 {
		return &r.sum, apperr.Wrap(apperr.Partial, fmt.Errorf("%d item(s) failed; rerun with --update-errors to retry", r.sum.Failed))
	}
	return &r.sum, nil
}

func checkBinding(m *manifest.Manifest, sourceID string) error {
	if id := m.Meta("source_id"); id != "" && id != sourceID {
		return apperr.Usagef("%s was exported from a different source (profile %q); use that profile or another destination", m.Dest, m.Meta("profile"))
	}
	return nil
}

// recover settles rows left pending by an interrupted run.
func (r *runner) recover() error {
	outs, err := r.man.Outputs()
	if err != nil {
		return err
	}
	for _, o := range outs {
		if o.Status != manifest.StatusPending {
			continue
		}
		final := filepath.Join(r.cfg.Dest, filepath.FromSlash(o.RelPath))
		if _, sha, err := transfer.HashFile(final); err == nil {
			if sha == o.SHA256 {
				fi, serr := os.Stat(final)
				if serr != nil {
					return serr
				}
				if err := r.man.Commit(o.ID, o.Size, o.SHA256, fi.ModTime().UnixNano()); err != nil {
					return err
				}
				continue
			}
			if err := r.man.Delete(o.ID); err != nil {
				return err
			}
			continue
		}
		if o.TmpPath != "" {
			if _, sha, err := transfer.HashFile(o.TmpPath); err == nil && sha == o.SHA256 {
				if err := transfer.CommitNoReplace(o.TmpPath, final); err == nil {
					fi, serr := os.Stat(final)
					if serr != nil {
						return serr
					}
					if err := r.man.Commit(o.ID, o.Size, o.SHA256, fi.ModTime().UnixNano()); err != nil {
						return err
					}
					r.logf("export: recovered interrupted write %s", o.RelPath)
					continue
				}
			}
			_ = os.Remove(o.TmpPath)
		}
		if err := r.man.Delete(o.ID); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) cleanupTmp() {
	ents, err := os.ReadDir(r.tmp)
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".part") {
			_ = os.Remove(filepath.Join(r.tmp, e.Name()))
		}
	}
}

func errCode(err error) string {
	var pe *os.PathError
	switch {
	case apperr.Code(err) == apperr.Login:
		return "login_required"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, source.ErrNotFound):
		return "source_not_found"
	case errors.Is(err, transfer.ErrExists):
		return "target_exists"
	case errors.Is(err, errSize):
		return "size_mismatch"
	case errors.Is(err, errDigest):
		return "digest_mismatch"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.As(err, &pe):
		return "io_error"
	}
	return "error"
}

var (
	errSize   = errors.New("size differs from source")
	errDigest = errors.New("SHA-256 differs from source")
)

func (r *runner) fail(it *planner.Item, role, code, msg string) {
	r.sum.Failed++
	if err := r.man.RecordFailure(r.runID, it.Asset.ID, role, it.Kind, code, msg); err != nil {
		r.logf("export: record failure %s (%s %s): %v", it.RelPath, it.Asset.ID, role, err)
	}
	var q *string
	if it.Res != nil {
		q = sp(it.Res.Quality)
	}
	r.report(ReportRow{AssetID: it.Asset.ID, Role: role, Kind: it.Kind, Path: it.RelPath, Action: "failed",
		Reason: it.Reason, Quality: q, ErrorCode: sp(code), Message: msg})
	r.logf("export: failed %s (%s %s): %s", it.RelPath, it.Asset.ID, role, msg)
}

func (r *runner) skip(it *planner.Item, role string) {
	r.sum.Skipped++
	row := ReportRow{AssetID: it.Asset.ID, Role: role, Kind: it.Kind, Path: it.RelPath, Action: "skipped", Reason: it.Reason}
	if it.Res != nil {
		row.Quality = sp(it.Res.Quality)
	}
	if it.Existing != nil {
		row.Bytes, row.SHA256 = &it.Existing.Size, sp(it.Existing.SHA256)
	}
	r.report(row)
}

func (r *runner) execMedia(ctx context.Context, it *planner.Item) error {
	switch it.Action {
	case planner.ActSkip:
		r.skip(it, it.Res.Role)
	case planner.ActFail:
		r.fail(it, it.Res.Role, it.Reason, "rejected by quality policy")
	case planner.ActWrite, planner.ActRewrite:
		return r.write(ctx, it, nil)
	case planner.ActCheck:
		return r.check(ctx, it)
	}
	return nil
}

func partName(it *planner.Item) string {
	h := sha256.Sum256([]byte(it.Asset.ID + "\x00" + it.Res.Role + "\x00" + it.Res.Version))
	return hex.EncodeToString(h[:12]) + ".part"
}

// write downloads (or reuses a prefetched temp file) and commits without overwriting.
func (r *runner) write(ctx context.Context, it *planner.Item, pre *transfer.FetchResult) error {
	res := it.Res
	role := res.Role
	final, err := transfer.SafeTarget(r.cfg.Dest, it.RelPath, true)
	if err != nil {
		r.fail(it, role, "unsafe_path", err.Error())
		return nil
	}
	tmp := filepath.Join(r.tmp, partName(it))
	fr := pre
	if fr == nil {
		fr, err = transfer.Fetch(ctx, r.cfg.Src, *res, tmp, r.caps.Range && res.Version != "", r.cfg.Retries)
		if err != nil {
			if apperr.Code(err) == apperr.Login {
				r.fail(it, role, "login_required", err.Error())
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !r.caps.Range {
				_ = os.Remove(tmp)
			}
			r.fail(it, role, errCode(err), err.Error())
			return nil
		}
	}
	if res.Size >= 0 && fr.Size != res.Size {
		_ = os.Remove(tmp)
		r.fail(it, role, errCode(errSize), fmt.Sprintf("%v: got %d bytes, expected %d", errSize, fr.Size, res.Size))
		return nil
	}
	if res.SHA256 != "" && fr.SHA256 != res.SHA256 {
		_ = os.Remove(tmp)
		r.fail(it, role, errCode(errDigest), errDigest.Error())
		return nil
	}
	_ = os.Chmod(tmp, 0o644)

	var row manifest.Output
	rewrite := it.Action == planner.ActRewrite && it.Existing != nil
	if rewrite {
		row = *it.Existing
		row.Version, row.Size, row.SHA256, row.TmpPath = res.Version, fr.Size, fr.SHA256, tmp
		row.TemplateKey = r.cfg.Renderer.Key()
		err = r.man.MarkPending(r.runID, &row)
	} else {
		row = manifest.Output{
			AssetID: it.Asset.ID, Role: role, Kind: manifest.KindMedia, RelPath: it.RelPath,
			PathKey: planner.PathKey(it.RelPath), TemplateKey: r.cfg.Renderer.Key(),
			Version: res.Version, Size: fr.Size, SHA256: fr.SHA256, TmpPath: tmp,
		}
		err = r.man.InsertPending(r.runID, &row)
	}
	if err != nil {
		return err // manifest failure is fatal
	}
	if err := transfer.CommitNoReplace(tmp, final); err != nil {
		if !rewrite {
			_ = r.man.Delete(row.ID)
		}
		r.fail(it, role, errCode(err), err.Error())
		return nil
	}
	if r.cfg.TouchFile {
		if ts, ok := parseAssetTime(it.Asset); ok {
			_ = os.Chtimes(final, ts, ts)
		} else {
			r.logf("export: --touch-file skipped for %s (no reliable capture time)", it.RelPath)
		}
	}
	fi, err := os.Stat(final)
	if err != nil {
		return err
	}
	if err := r.man.Commit(row.ID, fr.Size, fr.SHA256, fi.ModTime().UnixNano()); err != nil {
		return err
	}
	row.Status, row.MtimeNs, row.TmpPath = manifest.StatusCommitted, fi.ModTime().UnixNano(), ""
	if it.Supersede != nil && it.Supersede.ID != row.ID {
		if err := r.man.Supersede(it.Supersede.ID); err != nil {
			return err
		}
	}
	_ = r.man.ResolveFailures(it.Asset.ID, role, manifest.KindMedia)
	r.plan.Current[planner.CurKey(it.Asset.ID, role, manifest.KindMedia)] = &row
	r.sum.Written++
	r.sum.Bytes += fr.Size
	r.report(ReportRow{AssetID: it.Asset.ID, Role: role, Kind: manifest.KindMedia, Path: it.RelPath, Action: "written",
		Reason: it.Reason, Bytes: &fr.Size, SHA256: sp(fr.SHA256), Quality: sp(res.Quality)})
	return nil
}

// check compares content before deciding to skip or write a new copy.
func (r *runner) check(ctx context.Context, it *planner.Item) error {
	cur := it.Existing
	r.sum.Checked++
	final := filepath.Join(r.cfg.Dest, filepath.FromSlash(cur.RelPath))
	size, sha, err := transfer.HashFile(final)
	diskOK := err == nil && size == cur.Size && sha == cur.SHA256
	newCopy := func(reason string) {
		it.Reason, it.Supersede, it.Existing, it.Action = reason, cur, nil, planner.ActWrite
		it.RelPath, it.Renamed = r.plan.Alloc.Take(cur.RelPath, it.Asset.ID, nil)
	}
	if !diskOK {
		newCopy("target_modified")
		return r.write(ctx, it, nil)
	}
	if it.Res.Version == "" || cur.Version == "" {
		tmp := filepath.Join(r.tmp, partName(it))
		fr, err := transfer.Fetch(ctx, r.cfg.Src, *it.Res, tmp, false, r.cfg.Retries)
		if err != nil {
			if apperr.Code(err) == apperr.Login || ctx.Err() != nil {
				return err
			}
			r.fail(it, it.Res.Role, errCode(err), err.Error())
			return nil
		}
		if fr.SHA256 != cur.SHA256 {
			newCopy("source_changed")
			return r.write(ctx, it, fr)
		}
		_ = os.Remove(tmp)
	}
	fi, err := os.Stat(final)
	if err != nil {
		r.fail(it, it.Res.Role, errCode(err), err.Error())
		return nil
	}
	if err := r.man.Touch(cur.ID, fi.ModTime().UnixNano()); err != nil {
		return err
	}
	cur.MtimeNs, cur.NeedsRecheck = fi.ModTime().UnixNano(), false
	it.Reason = "content_verified"
	r.skip(it, it.Res.Role)
	return nil
}

// components lists committed media rows of an asset for its sidecar.
func (r *runner) components(ap *planner.AssetPlan) []planner.SidecarComponent {
	var out []planner.SidecarComponent
	for _, it := range ap.Media {
		cur := r.plan.Current[planner.CurKey(ap.Asset.ID, it.Res.Role, manifest.KindMedia)]
		if cur == nil || cur.Status != manifest.StatusCommitted {
			continue
		}
		out = append(out, planner.SidecarComponent{
			Role: it.Res.Role, OriginalName: it.Res.Name, Path: cur.RelPath,
			Size: cur.Size, SHA256: cur.SHA256, Quality: it.Res.Quality,
		})
	}
	return out
}

func (r *runner) albumName(id string) string {
	if al := r.cfg.Snapshot.AlbumByID(id); al != nil {
		return al.Name
	}
	return ""
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func parseAssetTime(a *model.Asset) (time.Time, bool) {
	if a.TakenLocal == "" {
		return time.Time{}, false
	}
	if a.TakenOffset != "" {
		if t, err := time.Parse(time.RFC3339, a.TakenLocal+a.TakenOffset); err == nil {
			return t, true
		}
	}
	t, err := time.ParseInLocation("2006-01-02T15:04:05", a.TakenLocal, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (r *runner) execSidecar(ap *planner.AssetPlan) {
	r.execSidecarItem(ap, ap.Sidecar, planner.SidecarRole, func(comps []planner.SidecarComponent) []byte {
		return planner.SidecarJSON(ap.Asset, r.cfg.SourceID, r.albumName, comps)
	})
}

func (r *runner) execSidecarXMP(ap *planner.AssetPlan) {
	r.execSidecarItem(ap, ap.SidecarXMP, planner.SidecarXMPRole, func(_ []planner.SidecarComponent) []byte {
		return planner.SidecarXMP(ap.Asset, r.albumName)
	})
}

func (r *runner) execSidecarItem(ap *planner.AssetPlan, sc *planner.Item, role string, render func([]planner.SidecarComponent) []byte) {
	if sc.Action == planner.ActSkip {
		r.skip(sc, role)
		return
	}
	comps := r.components(ap)
	if len(comps) == 0 {
		sc.Reason = "no_media_exported"
		r.skip(sc, role)
		return
	}
	data := render(comps)
	sha := digest(data)
	size := int64(len(data))

	cur := sc.Existing
	replace := false
	if cur != nil {
		final := filepath.Join(r.cfg.Dest, filepath.FromSlash(cur.RelPath))
		_, dsha, err := transfer.HashFile(final)
		switch {
		case err != nil && os.IsNotExist(err):
			sc.Reason = "missing_on_disk"
		case err != nil:
			r.fail(sc, role, errCode(err), err.Error())
			return
		case dsha != cur.SHA256:
			// modified by the user: keep it, write a new managed copy
			sc.Supersede, sc.Reason = cur, "target_modified"
			sc.RelPath, _ = r.plan.Alloc.Take(cur.RelPath, ap.Asset.ID, nil)
			cur = nil
		case dsha == sha:
			if cur.NeedsRecheck {
				if fi, err := os.Stat(final); err == nil {
					_ = r.man.Touch(cur.ID, fi.ModTime().UnixNano())
				}
			}
			sc.Reason = "up_to_date"
			r.skip(sc, role)
			return
		default:
			replace, sc.Reason = true, "metadata_changed"
		}
	} else if sc.Reason == "" {
		sc.Reason = "new"
	}

	final, err := transfer.SafeTarget(r.cfg.Dest, sc.RelPath, true)
	if err != nil {
		r.fail(sc, role, "unsafe_path", err.Error())
		return
	}
	var row manifest.Output
	if cur != nil {
		row = *cur
		row.Size, row.SHA256, row.TemplateKey = size, sha, r.cfg.Renderer.Key()
		err = r.man.MarkPending(r.runID, &row)
	} else {
		row = manifest.Output{
			AssetID: ap.Asset.ID, Role: role, Kind: manifest.KindSidecar, RelPath: sc.RelPath,
			PathKey: planner.PathKey(sc.RelPath), TemplateKey: r.cfg.Renderer.Key(), Size: size, SHA256: sha,
		}
		err = r.man.InsertPending(r.runID, &row)
	}
	if err != nil {
		r.fail(sc, role, "manifest_error", err.Error())
		return
	}
	if err := transfer.WriteFileAtomic(final, data, replace); err != nil {
		if cur == nil {
			_ = r.man.Delete(row.ID)
		}
		r.fail(sc, role, errCode(err), err.Error())
		return
	}
	fi, err := os.Stat(final)
	if err == nil {
		err = r.man.Commit(row.ID, size, sha, fi.ModTime().UnixNano())
	}
	if err != nil {
		r.fail(sc, role, "manifest_error", err.Error())
		return
	}
	if sc.Supersede != nil && sc.Supersede.ID != row.ID {
		_ = r.man.Supersede(sc.Supersede.ID)
	}
	_ = r.man.ResolveFailures(ap.Asset.ID, role, manifest.KindSidecar)
	r.sum.SidecarsWritten++
	r.report(ReportRow{AssetID: ap.Asset.ID, Role: role, Kind: manifest.KindSidecar, Path: sc.RelPath,
		Action: "sidecar_updated", Reason: sc.Reason, Bytes: &size, SHA256: sp(sha)})
}

// dryRunReport emits planned actions without touching the destination.
func (r *runner) dryRunReport() {
	sidecars := 0
	for _, ap := range r.plan.Assets {
		active := false
		for _, it := range ap.Media {
			row := ReportRow{AssetID: it.Asset.ID, Role: it.Res.Role, Kind: it.Kind, Path: it.RelPath,
				Reason: it.Reason, Quality: sp(it.Res.Quality)}
			if it.Res.Size >= 0 {
				s := it.Res.Size
				row.Bytes = &s
			}
			switch it.Action {
			case planner.ActSkip:
				row.Action = "skipped"
			case planner.ActFail:
				row.Action, row.ErrorCode = "failed", sp(it.Reason)
			default:
				row.Action, row.Plan = "planned", it.Action
				active = true
			}
			r.report(row)
		}
		reportSidecar := func(sc *planner.Item, role string, render func() []byte) {
			if sc == nil {
				return
			}
			row := ReportRow{AssetID: ap.Asset.ID, Role: role, Kind: manifest.KindSidecar, Path: sc.RelPath, Reason: sc.Reason}
			write := false
			switch {
			case sc.Action == planner.ActSkip:
			case active || sc.Existing == nil:
				write = true
			default:
				data := render()
				_, dsha, err := transfer.HashFile(filepath.Join(r.cfg.Dest, filepath.FromSlash(sc.Existing.RelPath)))
				write = err != nil || dsha != digest(data)
			}
			if write {
				row.Action, row.Plan = "planned", "sidecar"
				sidecars++
			} else {
				row.Action = "skipped"
			}
			r.report(row)
		}
		reportSidecar(ap.Sidecar, planner.SidecarRole, func() []byte {
			return planner.SidecarJSON(ap.Asset, r.cfg.SourceID, r.albumName, r.components(ap))
		})
		reportSidecar(ap.SidecarXMP, planner.SidecarXMPRole, func() []byte {
			return planner.SidecarXMP(ap.Asset, r.albumName)
		})
	}
	r.plan.Stats.Sidecars = sidecars
}

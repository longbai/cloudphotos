// Package exporter copies, transforms and verifies assets outside their source library.
package exporter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple2/photos"
)

type Options struct {
	Reference    func(uuid, dir string) (string, error)
	Resources    func(uuid string) (map[string]bool, error)
	JSON         bool
	UpdateErrors bool
	Processing
	Catalog                                                                     bool
	SkipOriginal, SkipOriginalIfEdited, SkipEdited, SkipLive, SkipRaw, ExifTool bool
	EditedSuffix                                                                string
	Download                                                                    DownloadFunc
	Dry, Dated, Update                                                          bool
	Sidecar, Directory, Name                                                    string
}

// Check existing ancestors, including aliases through symlinks, before mkdir.
func destination(root, dest string) (string, error) {
	lib, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	dest, err = filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	p := dest
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			p = real
			break
		}
		if !os.IsNotExist(err) || p == filepath.Dir(p) {
			return "", err
		}
		p = filepath.Dir(p)
	}
	for {
		st, err := os.Stat(p)
		if err != nil {
			return "", err
		}
		if os.SameFile(lib, st) {
			return "", errors.New("export destination must be outside the library")
		}
		if p == filepath.Dir(p) {
			break
		}
		p = filepath.Dir(p)
	}
	return dest, nil
}

func isFullCleanupRun(f photos.Filter, o Options) bool {
	if o.OnlyNew || o.ForceUpdate || o.SkipOriginal || o.SkipOriginalIfEdited || o.SkipEdited || o.SkipLive || o.SkipRaw || o.SkipBursts {
		return false
	}
	if f.Limit != 0 || f.Edited || f.Live || f.HasLocation || f.MinSize != 0 || f.MaxSize != 0 ||
		f.Title != "" || f.Description != "" || f.Members != nil ||
		len(f.Album) > 0 || len(f.Keyword) > 0 || len(f.Person) > 0 || len(f.UUID) > 0 ||
		f.Address != "" || len(f.Label) > 0 || len(f.Place) > 0 ||
		f.Filename != "" || f.From != "" || f.To != "" ||
		f.Favorite || f.Photos || f.Movies || f.Hidden || f.Missing {
		return false
	}
	a := f.Advanced
	return a.Rating == nil && !a.Deleted && !a.DeletedOnly && !a.Duplicate &&
		a.AddedBefore.IsZero() && a.AddedAfter.IsZero() && a.Year == 0 &&
		a.FromTime == "" && a.ToTime == "" && a.UTI == "" && a.Folder == "" && a.Expression == "" &&
		a.Pattern == nil && len(a.ExifFields) == 0 && len(a.Flags) == 0 && a.Predicate == nil
}

func Run(root, path, dest string, filter photos.Filter, o Options, out, log io.Writer) error {
	if err := o.validate(); err != nil {
		return err
	}
	if o.Cleanup {
		if !isFullCleanupRun(filter, o) {
			return errors.New("cleanup requires an unfiltered full run without --limit, --only-new, --force-update, --skip-* or filter flags")
		}
		o.Catalog = true
		o.Update = true
	}
	if o.Sidecar != "" && o.Sidecar != "json" && o.Sidecar != "xmp" {
		return errors.New("supported sidecars: json, xmp")
	}
	if o.Dated && o.Directory != "" {
		return errors.New("choose --directory or --export-by-date")
	}
	if o.SkipOriginal && o.SkipEdited && o.SkipLive && o.SkipRaw {
		return errors.New("all resource types excluded")
	}
	if o.EditedSuffix == "" {
		o.EditedSuffix = "_edited"
	}
	if _, err := Render(o.Name, photos.Asset{}); err != nil {
		return err
	}
	if _, err := Render(o.Directory, photos.Asset{}); err != nil {
		return err
	}
	dest, err := destination(root, dest)
	if err != nil {
		return err
	}
	if o.Report != "" {
		if _, err := destination(root, filepath.Dir(o.Report)); err != nil {
			return err
		}
	}
	journal, err := o.start(log)
	if err != nil {
		return err
	}
	defer journal.close()
	unresolved := map[string]bool{}
	if o.UpdateErrors {
		if o.Cleanup {
			return errors.New("cannot clean up a partial retry")
		}
		if err := History(dest, true, func(e Event) error { unresolved[e.UUID+"/"+e.Resource] = true; return nil }); err != nil {
			return err
		}
		o.Catalog = true
		o.Update = true
	}
	if err := journal.enable(dest, o); err != nil {
		return err
	}
	lib, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer lib.Close()
	var dst *os.Root
	defer func() {
		if dst != nil {
			dst.Close()
		}
	}()
	track := func(rel string, a photos.Asset) error { return journal.track(dst, rel, a, o.Sidecar) }
	reserved := map[string]bool{}
	checked := map[string]bool{".": true}
	count, missing, skipped, matched := 0, 0, 0, 0
	saveOne := func(src *os.Root, source string, a photos.Asset, options Options) error {
		rel, err := options.target(a)
		if err != nil {
			return err
		}
		if dir := filepath.Dir(rel); !checked[dir] {
			if _, err := destination(root, filepath.Join(dest, dir)); err != nil {
				return err
			}
			checked[dir] = true
		}
		if dst == nil {
			if !o.Dry {
				if err = os.MkdirAll(dest, 0755); err != nil {
					return err
				}
			}
			dst, err = os.OpenRoot(dest)
			if o.Dry && os.IsNotExist(err) {
				err = nil
			}
			if err != nil {
				return err
			}
		}
		if strings.HasPrefix(strings.ToLower(rel), catalogName) {
			return errors.New("reserved export catalog filename")
		}
		exists := func(name string) (bool, error) {
			if reserved[name] {
				return true, nil
			}
			var err error
			if dst != nil {
				_, err = dst.Lstat(name)
			} else {
				_, err = os.Lstat(filepath.Join(dest, name))
			}
			if os.IsNotExist(err) {
				return false, nil
			}
			return err == nil, err
		}
		ext := filepath.Ext(rel)
		base := strings.TrimSuffix(rel, ext)
		for i := 1; ; i++ {
			used, err := exists(rel)
			if err != nil {
				return err
			}
			if o.OnlyNew && used && !reserved[rel] {
				reserved[rel] = true
				skipped++
				return journal.write(a, "existing", rel, nil)
			}
			if !o.ForceUpdate && source != "" && !(o.Dry && o.ExifTool) && used && o.Update && !reserved[rel] && dst != nil {
				same, err := unchanged(src, dst, rel, source, a, o.Sidecar)
				if err != nil {
					return err
				}
				if same {
					reserved[rel] = true
					if o.Sidecar != "" {
						reserved[rel+"."+o.Sidecar] = true
					}
					skipped++
					if err := journal.write(a, "unchanged", rel, nil); err != nil {
						return err
					}
					return track(rel, a)
				}
			}
			if !used && o.Sidecar != "" {
				used, err = exists(rel + "." + o.Sidecar)
				if err != nil {
					return err
				}
			}
			if !used {
				break
			}
			rel = fmt.Sprintf("%s_%d%s", base, i, ext)
		}
		reserved[rel] = true
		if o.Sidecar != "" {
			reserved[rel+"."+o.Sidecar] = true
		}
		if !o.Dry {
			if err := dst.MkdirAll(filepath.Dir(rel), 0755); err != nil {
				return err
			}
			if err := copyAsset(src, dst, rel, source, a, o.Sidecar, o.Hardlink); err != nil {
				delete(reserved, rel)
				delete(reserved, rel+"."+o.Sidecar)
				return err
			}
			if err := o.after(filepath.Join(dest, rel), a); err != nil {
				return err
			}
		}
		if err := track(rel, a); err != nil {
			return err
		}
		if err := journal.write(a, "exported", rel, nil); err != nil {
			return err
		}
		count++
		if o.JSON {
			return nil
		}
		_, err = fmt.Fprintln(out, filepath.Join(dest, rel))
		return err
	}
	save := func(src *os.Root, source string, a photos.Asset) error {
		for _, dir := range o.directories(a) {
			options := o
			options.Directory = dir
			if err := saveOne(src, source, a, options); err != nil {
				return err
			}
		}
		return nil
	}
	templates := o.Name + o.Directory + strings.Join(o.Xattrs, "")
	if strings.Contains(templates, "{place") || strings.Contains(templates, "{label") ||
		strings.Contains(templates, "{text") || strings.Contains(templates, "{event") || strings.Contains(templates, "{activity") {
		filter.Search = true
	}
	var failures []error
	err = photos.Walk(root, path, filter, func(a photos.Asset) error {
		if o.SkipBursts && a.Burst != "" {
			return nil
		}
		matched++
		var cloud map[string]bool
		if !o.Dry && o.Resources != nil && (!o.SkipRaw && !a.Movie && a.RawPath == "" && (a.Missing || a.InCloud || a.CloudID != "") || a.Edited && (o.AAE && a.AAEPath == "" || a.Live && !o.SkipLive && !o.SkipEdited && a.EditedLivePath == "")) {
			cloud, err = o.Resources(a.UUID)
			if err != nil {
				problem := fmt.Errorf("list resources %s: %w", a.UUID, err)
				if !o.ContinueOnError {
					return problem
				}
				failures = append(failures, problem)
			}
		}
		for _, r := range o.available(a, cloud) {
			if o.UpdateErrors && !unresolved[a.UUID+"/"+r.kind] {
				continue
			}
			if r.path == "" && o.Download == nil && !(r.kind == "original" && o.Reference != nil) {
				missing++
				a.Resource = r.kind
				if err := journal.write(a, "missing", "", nil); err != nil {
					return err
				}
				fmt.Fprintln(log, "missing:", a.UUID, r.kind)
				continue
			}
			var problem error
			for attempt := 0; attempt <= o.Retry; attempt++ {
				before := count + skipped
				occupied := len(reserved)
				problem = o.prepare(lib, a, r, save)
				if problem == nil || before != count+skipped || occupied != len(reserved) || attempt == o.Retry {
					break
				}
				fmt.Fprintln(log, "retry", attempt+1, a.UUID, problem)
				time.Sleep(o.RetryWait)
			}
			if problem != nil {
				a.Resource = r.kind
				if err := journal.write(a, "error", "", problem); err != nil {
					return err
				}
				if !o.ContinueOnError {
					return problem
				}
				failures = append(failures, fmt.Errorf("%s: %w", a.UUID, problem))
			}
		}
		return nil
	})
	if o.JSON {
		written := count
		if o.Dry {
			written = 0
		}
		failed := len(failures)
		if err != nil {
			failed++
		}
		summary := map[string]any{"dry_run": o.Dry, "written": written, "missing": missing, "skipped": skipped, "failed": failed,
			"plan": map[string]int{"assets": matched, "files": count + missing + skipped + failed, "to_write": count}}
		if e := json.NewEncoder(out).Encode(map[string]any{"schema_version": 1, "dest": dest, "summary": summary}); e != nil {
			return errors.Join(err, e)
		}
	}
	if err != nil {
		return err
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	if o.Cleanup && missing == 0 {
		if err := cleanup(root, dest, reserved, o.Dry, log); err != nil {
			return err
		}
	}
	fmt.Fprintf(log, "files=%d missing=%d skipped=%d dry-run=%t\n", count, missing, skipped, o.Dry)
	return nil
}

func writeNew(root *os.Root, name string, write func(io.Writer) error) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = errors.Join(write(f), f.Close())
	if err != nil {
		return errors.Join(err, root.Remove(name))
	}
	return nil
}

func copyAsset(src, dst *os.Root, name, source string, a photos.Asset, sidecar string, hardlink bool) error {
	rel, err := filepath.Rel(src.Name(), source)
	if err != nil {
		return err
	}
	f, err := src.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	if hardlink {
		real, e := filepath.EvalSymlinks(source)
		if e != nil || real != source {
			return errors.New("cannot hardlink symlink")
		}
		err = os.Link(source, filepath.Join(dst.Name(), name))
	} else {
		err = writeNew(dst, name, func(w io.Writer) error { _, err := io.Copy(w, f); return err })
	}
	if err != nil {
		return err
	}
	if sidecar != "" {
		err = writeNew(dst, name+"."+sidecar, func(w io.Writer) error {
			data, err := sidecarData(sidecar, a)
			if err != nil {
				return err
			}
			_, err = io.Copy(w, bytes.NewReader(data))
			return err
		})
		if err != nil {
			return errors.Join(err, dst.Remove(name))
		}
	}
	return nil
}

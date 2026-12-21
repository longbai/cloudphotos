// Package importer prepares portable, resumable imports before calling Photos.app.
package importer

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/photos"
)

// Options controls discovery, metadata recovery and duplicate handling.
type Options struct {
	AutoRaw                                                                                        bool
	Walk, SplitFolder, SkipDups, AutoLive, Restore                                                 bool
	Sidecar, DateLayout, FolderLayout, Timezone, RelativeTo, Resume, Report, Library, EditedSuffix string
}

type Item struct {
	Request   mac.Request `json:"request"`
	Signature string      `json:"signature"`
	Skip      string      `json:"skip,omitempty"`
}

func supported(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".jpg", ".jpeg", ".tif", ".tiff", ".heic", ".heif", ".png", ".gif", ".webp", ".dng", ".cr2", ".cr3", ".arw", ".nef", ".raf", ".raw", ".orf", ".rw2", ".pef", ".mov", ".mp4", ".m4v", ".avi", ".mts", ".3gp":
		return true
	}
	return false
}

func readSidecar(path, kind string, r *mac.Request) error {
	kinds := []string{kind}
	if kind == "auto" {
		kinds = []string{"json", "xmp"}
	}
	for _, ext := range kinds {
		for _, p := range []string{path + "." + ext, strings.TrimSuffix(path, filepath.Ext(path)) + "." + ext} {
			b, err := os.ReadFile(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			var a photos.Asset
			switch ext {
			case "json":
				if err := json.Unmarshal(b, &a); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
			case "xmp":
				var packet struct {
					Title       string   `xml:"RDF>Description>title>Alt>li"`
					Description string   `xml:"RDF>Description>description>Alt>li"`
					Keywords    []string `xml:"RDF>Description>subject>Bag>li"`
					Date        string   `xml:"RDF>Description>CreateDate"`
				}
				if err := xml.Unmarshal(b, &packet); err != nil {
					return err
				}
				a.Title = packet.Title
				a.Description = packet.Description
				a.Keywords = packet.Keywords
				if packet.Date != "" {
					a.Date, err = time.Parse(time.RFC3339, packet.Date)
					if err != nil {
						return err
					}
				}
			}
			if r.Title == nil && a.Title != "" {
				r.Title = &a.Title
			}
			if r.Description == nil && a.Description != "" {
				r.Description = &a.Description
			}
			if r.Favorite == nil && a.Favorite {
				r.Favorite = &a.Favorite
			}
			if r.Keywords == nil && a.Keywords != nil {
				r.Keywords = &a.Keywords
			}
			if r.Location == nil {
				r.Location = a.Location
			}
			if r.Date == "" && !a.Date.IsZero() && a.DateSource != "unknown" {
				r.Date = a.Date.UTC().Format(time.RFC3339)
			}
			if len(a.FolderAlbums) > 0 {
				for _, path := range a.FolderAlbums {
					r.AlbumPaths = append(r.AlbumPaths, strings.Split(path, "/"))
				}
			} else {
				r.Albums = append(r.Albums, a.Albums...)
			}
			return nil
		}
	}
	if kind != "auto" {
		return fmt.Errorf("missing %s sidecar for %s", kind, path)
	}
	return nil
}

func hashFiles(paths []string) (string, error) {
	h := sha256.New()
	for _, p := range paths {
		hash, err := photos.Fingerprint(photos.Asset{Path: p})
		if err != nil {
			return "", err
		}
		io.WriteString(h, hash)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Plan does not launch Photos, create reports or modify the input tree.
func Plan(paths []string, base mac.Request, o Options) ([]Item, error) {
	if o.Sidecar != "" && o.Sidecar != "json" && o.Sidecar != "xmp" && o.Sidecar != "auto" {
		return nil, errors.New("choose json, xmp or auto sidecars")
	}
	zone := time.Local
	if o.Timezone != "" {
		var err error
		zone, err = time.LoadLocation(o.Timezone)
		if err != nil {
			return nil, err
		}
	}
	pending := map[string]string{}
	known := map[string]string{}
	if o.Resume != "" {
		b, err := os.ReadFile(o.Resume)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line != "" {
				if hash, id, ok := strings.Cut(line, " pending "); ok {
					pending[hash] = id
				} else {
					known[line] = "completed"
				}
			}
		}
	}
	if o.Library != "" {
		root, path, err := photos.Resolve(o.Library)
		if err != nil {
			return nil, err
		}
		if err := photos.Walk(root, path, photos.Filter{Hidden: true}, func(a photos.Asset) error {
			if a.Missing {
				return nil
			}
			sum, err := hashFiles([]string{a.Path})
			if err == nil {
				known[sum] = "in-library"
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	files := map[string]string{}
	originals := map[string]string{}

	live := map[string]string{}
	extras := map[string]map[string]string{}
	rawPairs := map[string]string{}
	packets := map[string]string{}
	renderedMovies := map[string]string{}
	for _, arg := range paths {
		p, err := filepath.Abs(arg)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if st.Mode().IsRegular() {
			files[p] = filepath.Dir(p)
			continue
		}
		if !st.IsDir() || !o.Walk && !o.Restore {
			return nil, fmt.Errorf("use --walk for directory %s", p)
		}
		if o.Restore {
			if err := exporter.Catalog(p, true, func(r exporter.Record) error {
				if r.Kind == "original" || r.Kind == "edited" || r.Kind == "live" || r.Kind == "raw" || r.Kind == "edited-live" || r.Kind == "aae" {
					file := filepath.Join(p, r.Path)
					key := p + "\x00" + r.UUID
					if extras[key] == nil {
						extras[key] = map[string]string{}
					}
					if extras[key][r.Kind] != "" {
						return nil
					}
					files[file] = p
					extras[key][r.Kind] = file
					switch r.Kind {
					case "original":
						originals[key] = file

					case "live":
						live[key] = file
					}
				}
				return nil
			}); err != nil {
				return nil, err
			}
		} else {
			err := filepath.WalkDir(p, func(file string, e os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if file != p && strings.HasPrefix(e.Name(), ".") {
					if e.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if e.Type().IsRegular() && supported(file) {
					files[file] = p
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	if len(files) == 0 {
		return nil, errors.New("no importable files")
	}
	names := make([]string, 0, len(files))
	movies := map[string]string{}
	for file := range files {
		names = append(names, file)
		if strings.EqualFold(filepath.Ext(file), ".mov") {
			movies[strings.TrimSuffix(file, filepath.Ext(file))] = file
		}
	}
	sort.Strings(names)
	paired := map[string]string{}
	used := map[string]bool{}
	if o.AutoRaw && !o.Restore {
		byStem := map[string]string{}
		for _, p := range names {
			ext := filepath.Ext(p)
			switch strings.ToLower(ext) {
			case ".dng", ".nef", ".arw", ".cr2", ".cr3", ".raf", ".raw", ".orf", ".rw2", ".pef":
				stem := strings.TrimSuffix(p, ext)
				if byStem[stem] != "" {
					return nil, fmt.Errorf("ambiguous RAW pair for %s", stem)
				}
				byStem[stem] = p
			}
		}
		for _, p := range names {
			ext := filepath.Ext(p)
			switch strings.ToLower(ext) {
			case ".jpg", ".jpeg", ".heic", ".heif":
				if raw := byStem[strings.TrimSuffix(p, ext)]; raw != "" {
					if used[raw] {
						return nil, fmt.Errorf("ambiguous photo pair for %s", raw)
					}
					rawPairs[p] = raw
					used[raw] = true
				}
			}
		}
	}
	if o.AutoLive && !o.Restore {
		for _, file := range names {
			ext := filepath.Ext(file)
			switch strings.ToLower(ext) {
			case ".heic", ".jpeg", ".jpg", ".heif":
				if mov := movies[strings.TrimSuffix(file, ext)]; mov != "" {
					if used[mov] {
						return nil, fmt.Errorf("ambiguous Live Photo %s", mov)
					}
					paired[file] = mov
					used[mov] = true
				}
			}
		}
	}
	restored := map[string]string{}
	for id, original := range originals {
		if v := live[id]; v != "" {
			paired[original] = v
			used[v] = true
		}
		for kind, dst := range map[string]map[string]string{"edited": restored, "raw": rawPairs, "aae": packets, "edited-live": renderedMovies} {
			if v := extras[id][kind]; v != "" {
				dst[original] = v
				used[v] = true
			}
		}
		if renderedMovies[original] != "" && (paired[original] == "" || restored[original] == "") {
			return nil, fmt.Errorf("incomplete edited Live Photo %s", original)
		}
	}
	if o.EditedSuffix != "" {
		if o.Restore {
			return nil, errors.New("use --exportdb or --edited-suffix, not both")
		}
		media := map[string][]string{}
		for _, p := range names {
			if used[p] {
				continue
			}
			stem := strings.TrimSuffix(p, filepath.Ext(p))
			switch strings.ToLower(filepath.Ext(p)) {
			case ".jpg", ".jpeg", ".heic", ".heif", ".tif", ".tiff", ".png":
				stem = "photo:" + stem
			case ".mov", ".mp4", ".m4v":
				stem = "movie:" + stem
			default:
				continue
			}
			media[stem] = append(media[stem], p)
		}
		for stem, renders := range media {
			if !strings.HasSuffix(stem, o.EditedSuffix) {
				continue
			}
			originals := media[strings.TrimSuffix(stem, o.EditedSuffix)]
			if len(originals) == 0 {
				continue
			}
			if len(originals) != 1 || len(renders) != 1 || (paired[originals[0]] == "") != (paired[renders[0]] == "") || rawPairs[renders[0]] != "" || strings.HasSuffix(strings.TrimSuffix(stem, o.EditedSuffix), o.EditedSuffix) {
				return nil, fmt.Errorf("ambiguous edit pair for %s", stem)
			}
			renderedMovies[originals[0]] = paired[renders[0]]
			restored[originals[0]] = renders[0]
			used[renders[0]] = true
		}
	}
	var result []Item
	for _, file := range names {
		if used[file] {
			continue
		}
		r := base
		r.Action = "import"
		r.EditedFile = restored[file]
		r.EditedLive = renderedMovies[file]
		r.RawFile = rawPairs[file]
		r.Adjustment = packets[file]
		if strings.EqualFold(filepath.Ext(file), ".aae") {
			return nil, fmt.Errorf("unpaired adjustments %s", file)
		}
		r.Files = []string{file}
		r.Albums = append([]string{}, base.Albums...)
		if pair := paired[file]; pair != "" {
			r.Files = append(r.Files, pair)
		}
		if o.SplitFolder {
			root := files[file]
			if o.RelativeTo != "" {
				var err error
				root, err = filepath.Abs(o.RelativeTo)
				if err != nil {
					return nil, err
				}
			}
			rel, err := filepath.Rel(root, filepath.Dir(file))
			if err != nil || !filepath.IsLocal(rel) {
				return nil, fmt.Errorf("outside --relative-to: %s", file)
			}
			if rel == "." {
				rel = filepath.Base(root)
			}
			r.Folders = strings.Split(filepath.ToSlash(rel), "/")
		}
		kind := o.Sidecar
		if o.Restore && kind == "" {
			kind = "auto"
		}
		if kind != "" {
			if err := readSidecar(file, kind, &r); err != nil {
				return nil, err
			}
		}
		if r.Date == "" && (o.DateLayout != "" || o.FolderLayout != "") {
			layout := o.DateLayout
			name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
			if o.FolderLayout != "" {
				layout = o.FolderLayout
				name = filepath.Base(filepath.Dir(file))
			}
			d, err := time.ParseInLocation(layout, name, zone)
			if err != nil {
				return nil, err
			}
			r.Date = d.UTC().Format(time.RFC3339)
		}
		signatureFiles := append([]string(nil), r.Files...)
		for _, p := range []string{r.EditedFile, r.RawFile, r.EditedLive, r.Adjustment} {
			if p != "" {
				signatureFiles = append(signatureFiles, p)
			}
		}
		hash, err := hashFiles(signatureFiles)
		if err != nil {
			return nil, err
		}
		skip := known[hash]
		if id := pending[hash]; id != "" && (skip == "" || skip == "in-library") {
			skip = ""
			r.Action = "batch-edit"
			r.IDs = []string{id}
		}
		if o.SkipDups || o.Resume != "" || o.Restore {
			known[hash] = "duplicate"
		}
		result = append(result, Item{Request: r, Signature: hash, Skip: skip})
	}
	return result, nil
}

// Execute persists each successful batch before moving to the next one.
func Execute(items []Item, o Options, apply func(mac.Request) ([]string, error), out io.Writer) error {
	var checkpoint *os.File
	var report *csv.Writer
	if o.Resume != "" {
		f, err := os.OpenFile(o.Resume, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		checkpoint = f
		defer f.Close()
	}
	if o.Report != "" {
		f, err := os.OpenFile(o.Report, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		report = csv.NewWriter(f)
		if err := report.Write([]string{"source", "status", "uuid"}); err != nil {
			return err
		}
	}
	for _, item := range items {
		status := item.Skip
		var ids []string
		var err error
		if status == "" {
			ids, err = apply(item.Request)
			if err != nil {
				status = err.Error()
				if checkpoint != nil && item.Request.Action == "import" && len(ids) == 1 {
					if _, e := fmt.Fprintln(checkpoint, item.Signature, "pending", ids[0]); e != nil {
						return errors.Join(err, e)
					}
					if e := checkpoint.Sync(); e != nil {
						return errors.Join(err, e)
					}
				}
			} else if len(ids) == 0 {
				status = "not imported"
			} else {
				status = "imported"
				if checkpoint != nil {
					if _, e := fmt.Fprintln(checkpoint, item.Signature); e != nil {
						return e
					}
					if e := checkpoint.Sync(); e != nil {
						return e
					}
				}
			}
		}
		if report != nil {
			if e := report.Write([]string{strings.Join(item.Request.Files, "|"), status, strings.Join(ids, "|")}); e != nil {
				return e
			}
			report.Flush()
			if e := report.Error(); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, status, strings.Join(ids, ","), item.Request.Files[0]); err != nil {
			return err
		}
	}
	return nil
}

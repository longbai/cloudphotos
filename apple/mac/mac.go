// Package mac provides explicit, opt-in access to Photos.app and PhotoKit.
package mac

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed scripts/bridge.swift
var swift []byte

//go:embed scripts/Optional.h
var optionalHeader []byte

//go:embed scripts/Info.plist
var plist []byte

//go:embed scripts/photos.js
var script string

type Request struct {
	Added         string      `json:"date_added,omitempty"`
	RemoveAlbum   string      `json:"remove_album,omitempty"`
	Database      string      `json:"database,omitempty"`
	RawFile       string      `json:"raw_file,omitempty"`
	EditedLive    string      `json:"edited_live,omitempty"`
	Adjustment    string      `json:"adjustment,omitempty"`
	Resource      string      `json:"resource,omitempty"`
	Zone          string      `json:"timezone,omitempty"`
	ClearLocation bool        `json:"clear_location,omitempty"`
	Container     string      `json:"container,omitempty"`
	AlbumPaths    [][]string  `json:"album_paths,omitempty"`
	EditedFile    string      `json:"edited_file,omitempty"`
	Folders       []string    `json:"folders,omitempty"`
	Merge         bool        `json:"merge,omitempty"`
	Albums        []string    `json:"albums,omitempty"`
	Action        string      `json:"action"`
	IDs           []string    `json:"ids,omitempty"`
	Files         []string    `json:"files,omitempty"`
	Album         string      `json:"album,omitempty"`
	Title         *string     `json:"title,omitempty"`
	Description   *string     `json:"description,omitempty"`
	Favorite      *bool       `json:"favorite,omitempty"`
	Keywords      *[]string   `json:"keywords,omitempty"`
	Location      *[2]float64 `json:"location,omitempty"`
	Date          string      `json:"date,omitempty"`
	Shift         float64     `json:"shift,omitempty"`
}

func execute(input []byte, command string, args ...string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("requires macOS and Photos.app")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(command), err, stderr.String())
	}
	return data, nil
}

func Apply(r Request) ([]string, error) {
	var b Bridge
	defer b.Close()
	return b.Apply(r)
}

// Apply reuses one compiled PhotoKit helper across a batch.
func (b *Bridge) Apply(r Request) ([]string, error) {
	if r.Database != "" {
		if err := CheckLibrary(r.Database); err != nil {
			return nil, err
		}
	}
	if r.Added != "" || r.Zone != "" || r.ClearLocation || r.RemoveAlbum != "" {
		if len(r.IDs) != 1 || r.Database == "" {
			return nil, errors.New("native edit requires one asset and database")
		}
		_, err := b.run("edit", r.IDs[0], r.Date, r.Zone, fmt.Sprint(r.ClearLocation), r.RemoveAlbum, r.Added, r.Database)
		if err != nil {
			return nil, err
		}
		r.Date = ""
		if r.Title == nil && r.Description == nil && r.Favorite == nil && r.Keywords == nil && r.Album == "" {
			return r.IDs, nil
		}
	}
	if r.Action == "import" {
		if !r.Paired() {
			if len(r.Files) != 1 {
				return nil, errors.New("expected one original")
			}
			ids, err := automation(Request{Action: "import", Files: r.Files})
			if err != nil || len(ids) == 0 {
				return ids, err
			}
			r.IDs = ids
		} else {
			if len(r.Files) < 1 || len(r.Files) > 2 {
				return nil, errors.New("expected original and optional live movie")
			}
			if r.Database == "" {
				return nil, errors.New("paired import needs --library pointing to the active system library")
			}
			live := ""
			if len(r.Files) == 2 {
				live = r.Files[1]
			}
			data, err := b.run("create", r.Files[0], live, r.EditedFile, r.RawFile, r.EditedLive, r.Adjustment, r.Database)
			if err != nil {
				return nil, err
			}
			r.IDs = []string{strings.TrimSpace(string(data))}
		}
		if r.Album == "" && len(r.Albums)+len(r.AlbumPaths)+len(r.Folders) == 0 && r.Date == "" && r.Favorite == nil && r.Location == nil && r.Title == nil && r.Description == nil && r.Keywords == nil {
			return r.IDs, nil
		}
		r.Action = "batch-edit"
		if r.Database != "" {
			if err := CheckLibrary(r.Database); err != nil {
				return r.IDs, fmt.Errorf("created %s, metadata pending: %w", r.IDs[0], err)
			}
		}
		ids, err := automation(r)
		if err != nil {
			return r.IDs, fmt.Errorf("created %s, metadata incomplete: %w", r.IDs[0], err)
		}
		return ids, nil
	}
	return automation(r)
}

// Paired reports whether the import requires a PhotoKit resource transaction.
func (r Request) Paired() bool {
	return len(r.Files) > 1 || r.EditedFile != "" || r.RawFile != "" || r.EditedLive != "" || r.Adjustment != ""
}

// Bridge is scoped to one CLI invocation and built lazily on the first request.
type Bridge struct {
	ActiveAlbums bool
	dir          string
	Database     string
}

func (b *Bridge) Close() error {
	if b.dir == "" {
		return nil
	}
	dir := b.dir
	b.dir = ""
	return os.RemoveAll(dir)
}
func (b *Bridge) run(args ...string) ([]byte, error) {
	if helperSHA256 != "" {
		path, err := verifiedHelper()
		if err != nil {
			return nil, err
		}
		return execute(nil, path, args...)
	}
	if b.dir == "" {
		dir, err := os.MkdirTemp("", "applephotos-bridge-")
		if err != nil {
			return nil, err
		}
		defer func() {
			if b.dir == "" {
				os.RemoveAll(dir)
			}
		}()
		for name, data := range map[string][]byte{"Optional.h": optionalHeader, "main.swift": swift, "Info.plist": plist} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				return nil, err
			}
		}
		_, err = execute(nil, "/usr/bin/swiftc", "-import-objc-header", filepath.Join(dir, "Optional.h"), filepath.Join(dir, "main.swift"), "-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__info_plist", "-Xlinker", filepath.Join(dir, "Info.plist"), "-o", filepath.Join(dir, "bridge"))
		if err != nil {
			return nil, err
		}
		b.dir = dir
	}
	return execute(nil, filepath.Join(b.dir, "bridge"), args...)
}
func (b *Bridge) Download(uuid, kind, dir string) (string, error) {
	data, err := b.run(kind, uuid, dir, b.Database)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(data))
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", errors.New("invalid PhotoKit output")
	}
	return filepath.Join(dir, name), nil
}
func (b *Bridge) Albums(kind string) (map[string][]string, error) {
	if b.ActiveAlbums {
		if err := CheckLibrary(b.Database); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(strings.ToLower(b.Database), ".photoslibrary/database/photos.sqlite") {
			return nil, errors.New("expected an open .photoslibrary bundle")
		}
	}
	data, err := b.run(kind, fmt.Sprint(b.ActiveAlbums), b.Database)
	if err != nil {
		return nil, err
	}
	var result map[string][]string
	err = json.Unmarshal(data, &result)
	return result, err
}

// Resources enumerates resource types without downloading their contents.
func (b *Bridge) Resources(id string) (map[string]bool, error) {
	data, err := b.run("list", id, "", b.Database)
	if err != nil {
		return nil, err
	}
	var kinds []string
	if err = json.Unmarshal(data, &kinds); err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, kind := range kinds {
		m[kind] = true
	}
	return m, nil
}

// Authorize checks PhotoKit access and the expected library before writes.
func (b *Bridge) Authorize() error {
	_, err := b.run("authorize", b.Database)
	return err
}

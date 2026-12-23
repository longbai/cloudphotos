// Package source defines the read-only Source interface and its offline implementations.
package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// Source is the read-only view of a photo library.
type Source interface {
	// Key identifies this source inside a profile; it is stored with every resource.
	Key() string
	Capabilities(ctx context.Context) (model.Capabilities, error)
	ListAlbums(ctx context.Context) ([]model.Album, error)
	// ListAssets returns one page of assets. An empty next cursor means the listing is complete.
	ListAssets(ctx context.Context, cursor string) (assets []model.Asset, next string, err error)
	ListResources(ctx context.Context, assetID string) ([]model.Resource, error)
	cloud.Downloader
	// Warnings returns non-fatal problems found while listing (skipped entries etc.).
	Warnings() []string
	Close() error
}

// IndexedClient supports cloud enumeration and bounded metadata reads.
type IndexedClient interface {
	cloud.Client
	Source
	MetadataSource
}

// ErrNotFound is returned when a resource or asset no longer exists in the source.
var ErrNotFound = errors.New("not found in source")

// Open opens an offline source at path: a directory or a .zip file.
func Open(p string) (Source, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, apperr.Usagef("source %s: %v", p, err)
	}
	if fi.IsDir() {
		return NewDir(abs)
	}
	if strings.EqualFold(filepath.Ext(abs), ".zip") {
		return NewZip(abs)
	}
	return nil, apperr.Usagef("source %s: must be a directory or a .zip file", p)
}

// OpenAll opens every path and combines them into one source.
func OpenAll(paths []string) (Source, error) {
	var subs []Source
	for _, p := range paths {
		s, err := Open(p)
		if err != nil {
			for _, o := range subs {
				o.Close()
			}
			return nil, err
		}
		subs = append(subs, s)
	}
	if len(subs) == 1 {
		return subs[0], nil
	}
	return &multi{subs: subs}, nil
}

// multi concatenates several sources, dropping duplicate asset IDs.
type multi struct {
	subs []Source
	seen map[string]bool
}

func (m *multi) Key() string { return "multi" }

func (m *multi) Capabilities(ctx context.Context) (model.Capabilities, error) {
	var c model.Capabilities
	for i, s := range m.subs {
		sc, err := s.Capabilities(ctx)
		if err != nil {
			return c, err
		}
		if i == 0 {
			c = sc
		} else {
			c = c.Merge(sc)
		}
	}
	return c, nil
}

func (m *multi) ListAlbums(ctx context.Context) ([]model.Album, error) {
	var out []model.Album
	seen := map[string]bool{}
	for _, s := range m.subs {
		as, err := s.ListAlbums(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			if !seen[a.ID] {
				seen[a.ID] = true
				out = append(out, a)
			}
		}
	}
	return out, nil
}

func (m *multi) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	idx, sub := 0, ""
	if cursor != "" {
		i := strings.IndexByte(cursor, ':')
		if i < 0 {
			return nil, "", fmt.Errorf("invalid cursor")
		}
		n, err := strconv.Atoi(cursor[:i])
		if err != nil || n < 0 || n >= len(m.subs) {
			return nil, "", fmt.Errorf("invalid cursor")
		}
		idx, sub = n, cursor[i+1:]
	}
	if idx == 0 && sub == "" {
		m.seen = map[string]bool{}
	}
	if m.seen == nil {
		m.seen = map[string]bool{}
	}
	assets, next, err := m.subs[idx].ListAssets(ctx, sub)
	if err != nil {
		return nil, "", err
	}
	out := assets[:0]
	for _, a := range assets {
		if m.seen[a.ID] {
			continue
		}
		m.seen[a.ID] = true
		out = append(out, a)
	}
	switch {
	case next != "":
		return out, strconv.Itoa(idx) + ":" + next, nil
	case idx+1 < len(m.subs):
		return out, strconv.Itoa(idx+1) + ":", nil
	}
	return out, "", nil
}

func (m *multi) ListResources(ctx context.Context, assetID string) ([]model.Resource, error) {
	for _, s := range m.subs {
		rs, err := s.ListResources(ctx, assetID)
		if err == nil {
			return rs, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return nil, ErrNotFound
}

func (m *multi) OpenStream(ctx context.Context, res model.Resource, offset int64) (io.ReadCloser, error) {
	for _, s := range m.subs {
		if s.Key() == res.SourceKey {
			return s.OpenStream(ctx, res, offset)
		}
	}
	return nil, fmt.Errorf("resource %s: source %q is not bound to this profile: %w", res.Name, res.SourceKey, ErrNotFound)
}

func (m *multi) Warnings() []string {
	var w []string
	for _, s := range m.subs {
		w = append(w, s.Warnings()...)
	}
	return w
}

func (m *multi) Close() error {
	var first error
	for _, s := range m.subs {
		if err := s.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// RevisionClient can skip unchanged listings using a server revision.
type RevisionClient interface {
	IndexedClient
	Revision(context.Context) (string, error)
	ListedRevision() string
}

// Originals indexes providers that expose one original per asset.
type Originals map[string]model.Resource

func (m Originals) ListResources(_ context.Context, id string) ([]model.Resource, error) {
	if r, ok := m[id]; ok {
		return []model.Resource{r}, nil
	}
	return nil, ErrNotFound
}

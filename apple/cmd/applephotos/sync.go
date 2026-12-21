package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/spf13/pflag"
)

// Synchronize only explicitly selected UUIDs and fields. Read and validate
// the entire plan before sending any Apple events to the active library.
func syncMetadata(args []string, out io.Writer, apply func(mac.Request) ([]string, error)) error {
	f := pflag.NewFlagSet("sync", pflag.ContinueOnError)
	from := f.String("import", "", "read a metadata exchange JSON file")
	toFile := f.String("export", "", "save selected fields to a new JSON file")
	hierarchy := f.Bool("album-hierarchy", false, "recreate nested album paths")
	library := f.StringP("library", "l", "", "source library")
	ids := f.StringArray("uuid", nil, "source and target UUID (repeatable)")
	fields := f.StringSlice("fields", nil, "title,description,keywords,favorite,date,location,albums")
	target := f.String("target", "", "target library for matching (Photos.app must have this library open)")
	key := f.String("signature", "uuid", "uuid, sha256 or template")
	policy := f.String("conflict", "error", "error, skip, source or target")
	merge := f.Bool("merge", false, "merge keywords into existing values")
	report := f.String("report", "", "create a JSON plan with conflicts and unmatched items")
	unmatched := f.Bool("unmatched", false, "report unresolved assets without applying")
	dry := f.Bool("dry-run", false, "show planned changes")
	help := f.BoolP("help", "h", false, "show usage")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, f.FlagUsages())
		return err
	}
	if (*from == "") == (*library == "") || *from != "" && (*target == "" || *toFile != "" || *key == "sha256") || *toFile != "" && *target != "" || *from == "" && len(*ids) == 0 || *from == "" && len(*fields) == 0 || f.NArg() != 0 {
		return errors.New("usage: sync --library SOURCE --uuid UUID --fields title,keywords [--dry-run]")
	}
	if *target == "" && (*key != "uuid" || *unmatched || *policy != "error") {
		return errors.New("--target is required for cross-library matching")
	}
	switch *policy {
	case "error", "source", "target", "skip":
	default:
		return errors.New("invalid --conflict policy")
	}
	var targetDB string
	sign := signature(*key)
	byKey := map[string][]photos.Asset{}
	if *target != "" {
		_, db, err := photos.Resolve(*target)
		if err != nil {
			return err
		}
		targetDB = db
		assets, err := photos.Query(*target, photos.Filter{Hidden: true})
		if err != nil {
			return err
		}
		for _, a := range assets {
			if *key == "sha256" && a.Missing {
				continue
			}
			k, err := sign(a)
			if err != nil {
				return err
			}
			if k != "" {
				byKey[k] = append(byKey[k], a)
			}
		}
	}
	issues := map[string]string{}
	used := map[string]bool{}
	pending := map[string]bool{}
	for _, id := range *ids {
		if !uuidPattern.MatchString(id) {
			return fmt.Errorf("invalid UUID %q", id)
		}
		pending[strings.ToUpper(id)] = true
	}
	var exchange struct {
		Version int            `json:"version"`
		Fields  []string       `json:"fields"`
		Assets  []photos.Asset `json:"assets"`
	}
	if *from != "" {
		data, err := os.ReadFile(*from)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &exchange); err != nil {
			return err
		}
		if exchange.Version != 1 || len(exchange.Assets) == 0 || len(exchange.Fields) == 0 {
			return errors.New("invalid metadata file")
		}
		if len(*fields) == 0 {
			*fields = exchange.Fields
		}
		for _, field := range *fields {
			if !slices.Contains(exchange.Fields, field) {
				return fmt.Errorf("field not exported: %s", field)
			}
		}
	} else {
		assets, err := photos.Query(*library, photos.Filter{UUID: *ids, Hidden: true})
		if err != nil {
			return err
		}
		exchange.Assets = assets
		exchange.Version = 1
		exchange.Fields = *fields
	}
	plan := []mac.Request{}
	var exported []photos.Asset
	build := func(a photos.Asset) error {
		if !uuidPattern.MatchString(a.UUID) {
			return fmt.Errorf("invalid UUID %q", a.UUID)
		}
		if *from != "" && len(*ids) > 0 && !containsID(*ids, a.UUID) {
			return nil
		}
		id := strings.ToUpper(a.UUID)
		delete(pending, id)
		to := id
		var current photos.Asset
		if *target != "" {
			k, err := sign(a)
			if err != nil {
				return err
			}
			matches := byKey[k]
			if len(matches) != 1 {
				if len(matches) == 0 {
					issues[id] = "unmatched"
				} else {
					issues[id] = "ambiguous"
				}
				return nil
			}
			current = matches[0]
			to = current.UUID
			if used[to] {
				return fmt.Errorf("multiple source assets match target %s", to)
			}
			used[to] = true
		}
		copyAsset := photos.Asset{UUID: a.UUID, Filename: a.Filename}
		r := mac.Request{Database: targetDB, Action: "batch-edit", IDs: []string{to}, Merge: *merge}
		for _, field := range *fields {
			switch field {
			case "title":
				r.Title = &a.Title
				copyAsset.Title = a.Title
			case "description":
				r.Description = &a.Description
				copyAsset.Description = a.Description
			case "favorite":
				r.Favorite = &a.Favorite
				copyAsset.Favorite = a.Favorite
			case "keywords":
				if a.Keywords == nil {
					a.Keywords = []string{}
				}
				r.Keywords = &a.Keywords
				copyAsset.Keywords = a.Keywords
			case "date":
				if a.DateSource != "created" {
					return fmt.Errorf("%s has no valid capture time", id)
				}
				copyAsset.Date = a.Date
				copyAsset.DateSource = a.DateSource
				r.Date = a.Date.UTC().Format(time.RFC3339)
			case "location":
				if a.Location == nil {
					return fmt.Errorf("%s has no coordinates", id)
				}
				r.Location = a.Location
				copyAsset.Location = a.Location
			case "albums":
				copyAsset.Albums = a.Albums
				copyAsset.FolderAlbums = a.FolderAlbums
				if *hierarchy && len(a.FolderAlbums) > 0 {
					for _, name := range a.FolderAlbums {
						r.AlbumPaths = append(r.AlbumPaths, strings.Split(name, "/"))
					}
				} else {
					r.Albums = a.Albums
				}
			default:
				return fmt.Errorf("unknown sync field %q", field)
			}
		}
		if *target != "" {
			if *policy == "target" {
				if current.Title != "" {
					r.Title = nil
				}
				if current.Description != "" {
					r.Description = nil
				}
				if !*merge && len(current.Keywords) > 0 {
					r.Keywords = nil
				}
				if current.Location != nil {
					r.Location = nil
				}
				if current.DateSource == "created" {
					r.Date = ""
				}
				r.Favorite = nil
				if r.Title == nil && r.Description == nil && r.Keywords == nil && r.Location == nil && r.Date == "" && len(r.Albums)+len(r.AlbumPaths) == 0 {
					return nil
				}
			}
			conflict := (r.Title != nil && current.Title != "" && current.Title != a.Title) || (r.Description != nil && current.Description != "" && current.Description != a.Description) || (r.Keywords != nil && !*merge && len(current.Keywords) > 0 && !slices.Equal(current.Keywords, a.Keywords)) || (r.Location != nil && current.Location != nil && *r.Location != *current.Location) || (r.Date != "" && !a.Date.Equal(current.Date)) || (r.Favorite != nil && current.Favorite != a.Favorite)
			if conflict && *policy != "source" {
				issues[id] = "conflict"
				return nil
			}
		}
		plan = append(plan, r)
		if *toFile != "" {
			exported = append(exported, copyAsset)
		}
		return nil
	}
	for _, a := range exchange.Assets {
		if err := build(a); err != nil {
			return err
		}
	}
	for id := range pending {
		return fmt.Errorf("missing source UUID %s", id)
	}
	if *toFile != "" {
		exchange.Assets = exported
		if *dry {
			return json.NewEncoder(out).Encode(exchange)
		}
		file, err := os.OpenFile(*toFile, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		return errors.Join(json.NewEncoder(file).Encode(exchange), file.Close())
	}
	if *report != "" {
		file, err := os.OpenFile(*report, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err := errors.Join(json.NewEncoder(file).Encode(map[string]any{"requests": plan, "issues": issues}), file.Close()); err != nil {
			return err
		}
	}
	if *unmatched {
		return json.NewEncoder(out).Encode(issues)
	}
	if len(issues) > 0 && *policy != "skip" && *policy != "target" {
		return fmt.Errorf("unresolved matches: %v", issues)
	}
	if *dry {
		return json.NewEncoder(out).Encode(plan)
	}
	for i, r := range plan {
		if _, err := apply(r); err != nil {
			return fmt.Errorf("sync stopped at %s after %d completed requests, check for partial changes: %w", r.IDs[0], i, err)
		}
		if _, err := fmt.Fprintln(out, r.IDs[0]); err != nil {
			return err
		}
	}
	return nil
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/spf13/pflag"
)

func metadata(args []string, out io.Writer) error {
	f := pflag.NewFlagSet(args[0], pflag.ContinueOnError)
	dry := f.Bool("dry-run", false, "show the files that would be modified")
	help := f.BoolP("help", "h", false, "show usage")
	dates := f.Bool("dates-only", false, "write only capture timestamp and offset")
	gps := f.Bool("gps", false, "include GPS coordinates")
	rating := f.Bool("rating", false, "include XMP star rating")
	faces := f.Bool("faces", false, "include named MWG face regions")
	var ids []string
	var library string
	original := args[0] == "push-exif"
	if original {
		f.StringArrayVar(&ids, "uuid", nil, "explicit target UUID, repeatable")
		f.StringVarP(&library, "library", "l", "", "library path")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	usage := "applephotos exiftool FILE ... [--dry-run] (reads FILE.json, keeps FILE_original)"
	if original {
		usage = "applephotos push-exif --uuid UUID [--library LIB] [--dry-run] (modifies originals, keeps FILE_original)"
	}
	if *help {
		_, err := fmt.Fprintln(out, usage, "\n", f.FlagUsages())
		return err
	}
	if *dates && (*gps || *rating || *faces) {
		return errors.New("--dates-only conflicts with additional metadata")
	}
	opts := exporter.MetadataOptions{DatesOnly: *dates, GPS: *gps, Rating: *rating, Faces: *faces}
	targets := []photos.Asset{}
	if original {
		if len(ids) == 0 || f.NArg() != 0 {
			return errors.New(usage)
		}
		root, path, err := photos.Resolve(library)
		if err != nil {
			return err
		}
		pending := map[string]bool{}
		for _, id := range ids {
			if !uuidPattern.MatchString(id) {
				return fmt.Errorf("invalid UUID %q", id)
			}
			pending[strings.ToUpper(id)] = true
		}
		err = photos.Walk(root, path, photos.Filter{UUID: ids, Hidden: true}, func(a photos.Asset) error {
			if a.Missing {
				return fmt.Errorf("original unavailable for %s", a.UUID)
			}
			real, err := filepath.EvalSymlinks(a.Path)
			if err != nil {
				return err
			}
			if real != a.Path {
				return errors.New("refusing a symlinked original")
			}
			targets = append(targets, a)
			delete(pending, strings.ToUpper(a.UUID))
			return nil
		})
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			return errors.New("some UUIDs were not found")
		}
	} else {
		if f.NArg() == 0 {
			return errors.New(usage)
		}
		for _, name := range f.Args() {
			path, err := filepath.Abs(name)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(path + ".json")
			if err != nil {
				return err
			}
			var a photos.Asset
			if err := json.Unmarshal(b, &a); err != nil {
				return err
			}
			if a.UUID == "" || a.Filename == "" {
				return errors.New("expected applephotos JSON sidecar")
			}
			// Only the explicit argument may identify the file being modified.
			a.Path = path
			targets = append(targets, a)
		}
	}
	seen := map[string]bool{}
	for _, a := range targets {
		if *dates && (a.DateSource != "created" || a.Date.IsZero()) {
			return fmt.Errorf("no capture date for %s", a.UUID)
		}
		st, err := os.Lstat(a.Path)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || seen[a.Path] {
			return fmt.Errorf("invalid or repeated file %q", a.Path)
		}
		seen[a.Path] = true
		if _, err := os.Lstat(a.Path + "_original"); !os.IsNotExist(err) {
			return fmt.Errorf("backup already present or inaccessible for %q", a.Path)
		}
	}
	for _, a := range targets {
		if !*dry {
			if err := opts.Write(a.Path, a, true); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(out, a.Path); err != nil {
			return err
		}
	}
	return nil
}

package photos

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/expr-lang/expr"
)

// Advanced supplies optional query criteria. Flags map property names to
// desired values, e.g. {"favorite":false,"portrait":true}.
type Advanced struct {
	Rating                                       *int
	Deleted, DeletedOnly, NewestFirst, Duplicate bool
	AddedBefore, AddedAfter                      time.Time
	Year                                         int
	FromTime, ToTime, UTI, Folder, Expression    string
	Pattern                                      *regexp.Regexp
	ExifFields                                   map[string]string
	Flags                                        map[string]bool
	Predicate                                    func(Asset) (bool, error)
}

func (a Asset) properties() map[string]bool {
	return map[string]bool{
		"favorite": a.Favorite, "edited": a.Edited, "hidden": a.Hidden, "live": a.Live, "missing": a.Missing,
		"portrait": a.Portrait, "screenshot": a.Screenshot, "screen-recording": a.Subtype == 103, "slow-mo": a.Subtype == 101,
		"time-lapse": a.Subtype == 102, "hdr": a.HDR, "panorama": a.Panorama, "selfie": a.Selfie, "spatial": a.Spatial, "burst": a.Burst != "",
		"has-raw": a.RawPath != "" || strings.Contains(strings.ToLower(a.UTI), "raw"), "shared": a.Shared, "shared-library": a.SharedLibrary,
		"in-album": len(a.Albums) > 0, "is-reference": a.Reference, "cloudasset": a.CloudID != "", "incloud": a.InCloud, "shared-moment": a.SharedMoment, "syndicated": a.Syndicated,
		"has-comment": len(a.Comments) > 0, "has-likes": a.Likes > 0, "location": a.Location != nil, "title": a.Title != "", "description": a.Description != "", "keyword": len(a.Keywords) > 0, "place": len(a.Places) > 0,
	}
}
func (o Advanced) extraMatches(a Asset) bool {
	if o.Rating != nil && a.Rating != *o.Rating {
		return false
	}
	if o.Year != 0 && (a.Date.IsZero() || a.Date.Year() != o.Year) || !o.AddedAfter.IsZero() && a.Added.Before(o.AddedAfter) || !o.AddedBefore.IsZero() && (a.Added.IsZero() || !a.Added.Before(o.AddedBefore)) {
		return false
	}
	if o.FromTime != "" || o.ToTime != "" {
		if a.Date.IsZero() {
			return false
		}
		t := a.Date.Format("15:04:05")
		if t < o.FromTime || o.ToTime != "" && t > o.ToTime {
			return false
		}
	}
	if o.UTI != "" && !strings.EqualFold(o.UTI, a.UTI) {
		return false
	}
	if o.Folder != "" {
		found := false
		for _, name := range a.FolderAlbums {
			if strings.HasPrefix(name, o.Folder+"/") {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(o.Flags) > 0 {
		values := a.properties()
		for k, v := range o.Flags {
			if actual, ok := values[k]; !ok || actual != v {
				return false
			}
		}
	}
	for k, want := range o.ExifFields {
		match := false
		for key, v := range a.Exif {
			if strings.EqualFold(key, k) && v != nil && strings.EqualFold(fmt.Sprint(v), want) {
				match = true
				break
			}
		}
		if !match {
			return false
		}
	}
	if o.Pattern != nil {
		fields := []string{a.Filename, a.UUID, a.Title, a.Description}
		for _, values := range [][]string{a.Albums, a.Persons, a.Keywords, a.Labels, a.Places, a.Text, a.Events, a.Activities} {
			fields = append(fields, values...)
		}
		for _, value := range fields {
			if o.Pattern.MatchString(value) {
				return true
			}
		}
		return false
	}
	return true
}

// Fingerprint computes a content signature for a local original.
func Fingerprint(a Asset) (string, error) {
	if a.Missing || a.Path == "" {
		return "", fmt.Errorf("%s: original unavailable", a.UUID)
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Walk visits matching assets. Duplicate matching includes all members of a
// group and hashes only candidates with matching sizes.
func Walk(root, path string, o Filter, visit func(Asset) error) error {
	if visit == nil {
		return fmt.Errorf("nil asset callback")
	}
	if o.Pattern != nil {
		o.Search = true
	}
	limit := o.Limit
	o.Limit = 0
	pred := o.Predicate
	if o.Expression != "" {
		program, err := expr.Compile(o.Expression, expr.AsBool())
		if err != nil {
			return err
		}
		pred = func(a Asset) (bool, error) {
			data, err := json.Marshal(a)
			if err != nil {
				return false, err
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				return false, err
			}
			value, err := expr.Run(program, fields)
			if err != nil {
				return false, err
			}
			if !value.(bool) {
				return false, nil
			}
			if o.Predicate != nil {
				return o.Predicate(a)
			}
			return true, nil
		}
	}
	if !o.Duplicate && pred == nil {
		o.Limit = limit
		return walk(root, path, o, visit)
	}
	var candidates []Asset
	sizes := map[int64]int{}
	n := 0
	stop := fmt.Errorf("query limit")
	err := walk(root, path, o, func(a Asset) error {
		if pred != nil {
			ok, err := pred(a)
			if err != nil || !ok {
				return err
			}
		}
		if !o.Duplicate {
			if err := visit(a); err != nil {
				return err
			}
			n++
			if n == limit {
				return stop
			}
			return nil
		}
		if !a.Missing {
			st, err := os.Stat(a.Path)
			if err != nil {
				return err
			}
			a.Size = st.Size()
			sizes[a.Size]++
			candidates = append(candidates, a)
		}
		return nil
	})
	if err == stop {
		return nil
	}
	if err != nil {
		return err
	}
	sums := make([]string, len(candidates))
	counts := map[string]int{}
	for i, a := range candidates {
		if sizes[a.Size] < 2 {
			continue
		}
		sums[i], err = Fingerprint(a)
		if err != nil {
			return err
		}
		counts[sums[i]]++
	}
	for i, a := range candidates {
		if counts[sums[i]] > 1 {
			if err := visit(a); err != nil {
				return err
			}
			n++
			if n == limit {
				break
			}
		}
	}
	return nil
}

// Query collects a result slice for a library bundle or database path.
func Query(library string, o Filter) ([]Asset, error) {
	root, path, err := Resolve(library)
	if err != nil {
		return nil, err
	}
	results := []Asset{}
	err = Walk(root, path, o, func(a Asset) error { results = append(results, a); return nil })
	return results, err
}

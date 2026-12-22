package cli

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple2/mac"
	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/spf13/pflag"
)

func advancedFlags(f *pflag.FlagSet, o *photos.Filter) func() error {
	f.BoolVar(&o.Deleted, "deleted", false, "include trashed items")
	f.BoolVar(&o.DeletedOnly, "deleted-only", false, "only trashed items")
	f.BoolVar(&o.NewestFirst, "newest-first", false, "sort by descending date")
	f.BoolVar(&o.Duplicate, "duplicate", false, "all byte-identical local originals")
	rating := f.Int("rating", 0, "star rating 0-5")
	f.IntVar(&o.Year, "year", 0, "capture year")
	f.StringVar(&o.Folder, "folder", "", "album folder prefix")
	f.StringVar(&o.UTI, "uti", "", "uniform type identifier")
	f.StringVar(&o.FromTime, "from-time", "", "capture time lower bound HH:MM[:SS]")
	f.StringVar(&o.ToTime, "to-time", "", "capture time upper bound HH:MM[:SS]")
	f.StringVar(&o.Expression, "query-eval", "", "boolean expression over JSON fields")
	after := f.String("added-after", "", "imported on or after YYYY-MM-DD")
	before := f.String("added-before", "", "imported before YYYY-MM-DD")
	recent := f.String("added-in-last", "", "relative import window (7d, 24h)")
	hook := f.String("query-function", "", "program receiving asset JSON and returning true/false")
	pattern := f.String("regex", "", "regular expression across text fields")
	exif := f.StringArray("exif", nil, "EXIF field=value, repeatable")
	file := f.String("uuid-from-file", "", "file with one UUID per line")
	selected := f.Bool("selected", false, "selected items in Photos.app")
	flags := []string{"favorite", "hidden", "live", "edited", "missing", "burst", "portrait", "panorama", "selfie", "screenshot", "screen-recording", "slow-mo", "time-lapse", "hdr", "spatial", "has-raw", "is-reference", "in-album", "cloudasset", "incloud", "shared-moment", "syndicated", "shared", "shared-library", "has-comment", "has-likes", "location", "title", "description", "keyword", "place"}
	for _, key := range flags {
		if f.Lookup(key) == nil {
			f.Bool(key, false, "require "+key)
		}
		f.Bool("not-"+key, false, "exclude "+key)
		if strings.HasPrefix(key, "has-") || key == "title" || key == "description" || key == "place" || key == "keyword" || key == "location" {
			f.Bool("no-"+strings.TrimPrefix(key, "has-"), false, "without "+key)
		}
	}
	return func() error {
		if *hook != "" {
			o.Predicate = filterProgram(*hook)
		}
		if f.Changed("rating") {
			if *rating < 0 || *rating > 5 {
				return fmt.Errorf("rating outside 0-5")
			}
			o.Rating = rating
		}
		o.Flags = map[string]bool{}
		for _, key := range flags {
			yes, _ := f.GetBool(key)
			no, _ := f.GetBool("not-" + key)
			neg, _ := f.GetBool("no-" + strings.TrimPrefix(key, "has-"))
			if yes && (no || neg) {
				return fmt.Errorf("conflicting filters: %s", key)
			}
			if yes || no || neg {
				o.Flags[key] = yes
			}
			if key == "hidden" && yes {
				o.Hidden = true
			}
			if key == "place" && (no || neg) {
				o.Search = true
			}
		}
		if *selected {
			ids, err := mac.Apply(mac.Request{Action: "inspect"})
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				return fmt.Errorf("no selected items")
			}
			o.UUID = append(o.UUID, ids...)
		}
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				return err
			}
			ids := strings.Fields(string(b))
			if len(ids) == 0 {
				return fmt.Errorf("empty UUID file")
			}
			o.UUID = append(o.UUID, ids...)
		}
		if *pattern != "" {
			re, err := regexp.Compile(*pattern)
			if err != nil {
				return err
			}
			o.Pattern = re
		}
		o.ExifFields = map[string]string{}
		for _, item := range *exif {
			k, v, ok := strings.Cut(item, "=")
			if !ok || k == "" {
				return fmt.Errorf("expected --exif field=value")
			}
			o.ExifFields[k] = v
		}
		for dst, s := range map[*time.Time]string{&o.AddedAfter: *after, &o.AddedBefore: *before} {
			if s != "" {
				d, err := time.ParseInLocation(time.DateOnly, s, time.Local)
				if err != nil {
					return err
				}
				*dst = d
			}
		}
		if *recent != "" {
			if *after != "" {
				return fmt.Errorf("choose --added-after or --added-in-last")
			}
			s := *recent
			mult := 1
			if strings.HasSuffix(s, "d") {
				s = strings.TrimSuffix(s, "d") + "h"
				mult = 24
			}
			d, err := time.ParseDuration(s)
			if err != nil || d <= 0 {
				return fmt.Errorf("invalid interval %q", *recent)
			}
			o.AddedAfter = time.Now().Add(-d * time.Duration(mult))
		}
		for _, p := range []*string{&o.FromTime, &o.ToTime} {
			if *p != "" {
				if len(*p) == 5 {
					*p += ":00"
				}
				if _, err := time.Parse("15:04:05", *p); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

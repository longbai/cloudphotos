package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/importer"
	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/spf13/pflag"
)

var uuidPattern = regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func action(args []string, out io.Writer, apply func(mac.Request) ([]string, error)) error {
	r := mac.Request{Action: args[0]}
	f := pflag.NewFlagSet(r.Action, pflag.ContinueOnError)
	f.SetOutput(out)
	dry := f.Bool("dry-run", false, "preview without writing (selection may read Photos)")
	help := f.BoolP("help", "h", false, "show command options")
	if r.Action != "import" {
		f.StringArrayVar(&r.IDs, "uuid", nil, "asset UUID, repeatable")
	}
	var imp importer.Options
	if r.Action == "import" {
		importFlags(f, &imp)
	}
	var title, desc, location, date string
	var favorite bool
	var keywords []string
	var shift time.Duration
	var e edits
	var album, folder string
	var selected bool
	var q photos.Filter
	if r.Action == "batch-edit" || r.Action == "timewarp" || r.Action == "add-locations" {
		f.BoolVar(&selected, "selected", false, "use Photos selection")
		f.StringVar(&q.Expression, "query-eval", "", "boolean expression over asset fields")
		f.StringArrayVar(&q.Album, "album", nil, "filter by album")
		f.StringArrayVar(&q.Person, "person", nil, "filter by person")
		f.StringArrayVar(&q.Keyword, "has-keyword", nil, "filter by keyword")
		f.StringVar(&q.Filename, "name", "", "filter by filename")
		f.StringVar(&q.From, "from-date", "", "first capture date")
		f.StringVar(&q.To, "to-date", "", "last capture date")
		f.IntVar(&q.Year, "year", 0, "filter by year")
		f.IntVar(&q.Limit, "limit", 0, "limit filtered targets")
	}
	if r.Action != "show" {
		f.StringVarP(&e.Library, "library", "l", "", "expected Photos library and source for planning")
	}
	switch r.Action {
	case "batch-edit", "import":
		if r.Action == "batch-edit" {
			f.BoolVar(&e.Template, "template", false, "render title, description, keywords and album per asset")
			f.StringVar(&e.SaveUndo, "save-undo", "", "save previous metadata including capture time and GPS")
			f.StringVar(&e.Undo, "undo", "", "restore a saved undo file")
			f.BoolVar(&r.Merge, "merge-keywords", false, "combine existing and supplied keywords")
		}
		f.StringVar(&title, "title", "", "set title")
		f.StringVar(&desc, "description", "", "set description")
		f.BoolVar(&favorite, "favorite", false, "set favorite (use --favorite=false to clear)")
		f.StringArrayVar(&keywords, "keyword", nil, "replace keywords (repeatable)")
		f.StringVar(&r.Album, "add-to-album", "", "add to named album, creating if absent")
		f.StringVar(&date, "date", "", "set capture time in RFC3339 format")
		f.StringVar(&location, "location", "", "set latitude,longitude")
	case "timewarp":
		f.StringVar(&r.Added, "date-added", "", "set import date (RFC3339, optional PhotoKit API)")
		f.BoolVar(&e.AddedFromPhoto, "date-added-from-photo", false, "copy capture time to import date")
		f.BoolVar(&e.Native, "native-timezone", false, "also set the Photos time zone field (macOS 27.3+)")
		f.BoolVar(&e.Push, "push-exif", false, "write capture timestamps to original files with backups")
		f.BoolVar(&e.Reset, "reset", false, "restore original EXIF capture time")
		f.StringVar(&e.Function, "function", "", "program reading asset JSON and returning RFC3339 capture time")
		f.StringVar(&e.Parse, "parse-date", "", "parse the filename stem using a Go time layout")
		f.StringVar(&e.Match, "match-time", "", "change only wall clock time (HH:MM:SS)")
		f.StringVar(&e.Timezone, "timezone", "", "reinterpret local capture time in IANA timezone")
		f.BoolVar(&e.PullExif, "pull-exif", false, "set date from EXIF")
		f.BoolVar(&e.CompareExif, "compare-exif", false, "report EXIF and Photos timestamps")
		f.BoolVar(&e.FileTime, "use-file-time", false, "use modification time")
		f.StringVar(&date, "date", "", "set capture time in RFC3339 format")
		f.DurationVar(&shift, "shift", 0, "relative adjustment such as -1h30m")
	case "add-locations":
		f.DurationVar(&e.Window, "window", 0, "copy nearest location within a duration, e.g. 30m")
		f.StringVar(&location, "location", "", "set latitude,longitude")
	case "show":
		f.StringVar(&album, "album", "", "album name or folder/album path")
		f.StringVar(&folder, "folder", "", "folder path")
	default:
		return errors.New("invalid Photos operation")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, "applephotos ", r.Action, " [options] [files or UUIDs]\n", f.FlagUsages())
		return err
	}
	if f.Changed("title") {
		r.Title = &title
	}
	if f.Changed("description") {
		r.Description = &desc
	}
	if f.Changed("favorite") {
		r.Favorite = &favorite
	}
	if f.Changed("keyword") {
		r.Keywords = &keywords
	}
	if f.Changed("location") {
		parts := strings.Split(location, ",")
		if len(parts) != 2 {
			return errors.New("expected latitude,longitude")
		}
		var coords [2]float64
		for i, s := range parts {
			v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil || math.IsNaN(v) || math.Abs(v) > float64(90*(1+i)) {
				return errors.New("invalid coordinates")
			}
			coords[i] = v
		}
		r.Location = &coords
	}
	if f.Changed("date") {
		d, err := time.Parse(time.RFC3339, date)
		if err != nil {
			return err
		}
		if f.Changed("shift") {
			return errors.New("choose --date or --shift")
		}
		r.Date = d.UTC().Format(time.RFC3339)
	}
	r.Shift = shift.Seconds()
	if e.Library != "" {
		_, path, err := photos.Resolve(e.Library)
		if err != nil {
			return err
		}
		r.Database = path
	}
	if album != "" || folder != "" {
		if len(r.IDs)+f.NArg() != 0 || album != "" && folder != "" {
			return errors.New("choose one album, folder or UUID")
		}
		r.Container = "album"
		if folder != "" {
			r.Container = "folder"
			album = folder
		}
		r.Folders = strings.Split(album, "/")
		for _, name := range r.Folders {
			if name == "" {
				return errors.New("empty path component")
			}
		}
	}
	if f.Changed("date-added") {
		d, err := time.Parse(time.RFC3339, r.Added)
		if err != nil {
			return err
		}
		r.Added = d.UTC().Format(time.RFC3339)
	}
	if e.Native && e.Timezone == "" {
		return errors.New("--native-timezone requires --timezone")
	}
	if e.Reset {
		if e.PullExif {
			return errors.New("choose --pull-exif or --reset")
		}
		e.PullExif = true
	}
	if r.Action == "timewarp" {
		n := 0
		for _, v := range []bool{e.Function != "", r.Added != "", e.AddedFromPhoto, e.PullExif, e.CompareExif, e.Push, e.FileTime, e.Match != "", e.Parse != "", r.Date != "", r.Shift != 0} {
			if v {
				n++
			}
		}
		if n > 1 || e.Timezone != "" && (e.Function != "" || r.Added != "" || e.AddedFromPhoto || e.Push || r.Date != "" || r.Shift != 0 || e.FileTime) {
			return errors.New("conflicting time sources")
		}
	}
	if r.Action == "import" {
		if f.NArg() == 0 {
			return errors.New("specify files to import")
		}
		plan, err := importer.Plan(f.Args(), r, imp)
		if err != nil {
			return err
		}
		if *dry {
			return json.NewEncoder(out).Encode(plan)
		}
		for _, item := range plan {
			if item.Skip == "" && item.Request.Paired() && r.Database == "" {
				return errors.New("paired import requires --library specifying the active system library")
			}
		}
		return importer.Execute(plan, imp, apply, out)
	} else {
		r.IDs = append(r.IDs, f.Args()...)
		if selected {
			if len(r.IDs) > 0 {
				return errors.New("choose --selected or UUIDs")
			}
			ids, err := apply(mac.Request{Action: "inspect", Database: r.Database})
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				return errors.New("no selected items")
			}
			r.IDs = ids
		}
		if q.Expression != "" || len(q.Album)+len(q.Person)+len(q.Keyword) > 0 || q.Filename != "" || q.From != "" || q.To != "" || q.Year != 0 || q.Limit != 0 {
			if q.Limit < 0 || q.Year < 0 {
				return errors.New("negative limit or year")
			}
			for _, v := range []string{q.From, q.To} {
				if v != "" {
					if _, err := time.Parse(time.DateOnly, v); err != nil {
						return err
					}
				}
			}
			q.UUID = r.IDs
			_, path, err := photos.Resolve(e.Library)
			if err != nil {
				return err
			}
			r.Database = path
			assets, err := photos.Query(path, q)
			if err != nil {
				return err
			}
			if len(assets) == 0 {
				return errors.New("no matching targets")
			}
			r.IDs = nil
			for _, a := range assets {
				r.IDs = append(r.IDs, a.UUID)
			}
		}
		if r.Container == "" && (len(r.IDs) == 0 && e.Undo == "" && e.Window <= 0 || r.Action == "show" && len(r.IDs) != 1) {
			return errors.New("specify target UUIDs (show takes exactly one)")
		}
		seen := map[string]bool{}
		for i, id := range r.IDs {
			id = strings.ToUpper(id)
			if !uuidPattern.MatchString(id) || seen[id] {
				return fmt.Errorf("invalid or duplicate UUID %q", id)
			}
			r.IDs[i] = id
			seen[id] = true
		}
		if e.Window < 0 {
			return errors.New("invalid window")
		}
		if e.Push {
			return metadata(append([]string{"push-exif", "--dates-only", "-l", e.Library, fmt.Sprintf("--dry-run=%t", *dry)}, uuidArgs(r.IDs)...), out)
		}
		if e.Function != "" || r.Added != "" || e.AddedFromPhoto || e.Undo != "" || e.Window > 0 || e.Timezone != "" || e.FileTime || e.PullExif || e.CompareExif || e.Parse != "" || e.Match != "" {
			if e.FileTime && (e.PullExif || e.CompareExif) || e.PullExif && e.CompareExif || r.Action == "timewarp" && (r.Date != "" || r.Shift != 0) {
				return errors.New("conflicting time sources")
			}
			return e.execute(r, *dry, out, apply)
		}
		if e.SaveUndo != "" || e.Template {
			if r.Title == nil && r.Description == nil && r.Favorite == nil && r.Keywords == nil && r.Date == "" && r.Album == "" && r.Location == nil {
				return errors.New("no changes specified")
			}
			return e.execute(r, *dry, out, apply)
		}
		if r.Action != "show" && r.Title == nil && r.Description == nil && r.Favorite == nil && r.Keywords == nil && r.Album == "" && r.Location == nil && r.Date == "" && shift == 0 {
			return errors.New("no changes specified")
		}
	}
	if *dry {
		return json.NewEncoder(out).Encode(r)
	}
	ids, err := apply(r)
	if err != nil {
		return fmt.Errorf("Photos operation failed, check for partial changes before retrying: %w", err)
	}
	return json.NewEncoder(out).Encode(ids)
}

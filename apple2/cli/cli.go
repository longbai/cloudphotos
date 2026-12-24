package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/longbai/cloudphotos/apple2"
	"github.com/longbai/cloudphotos/apple2/exporter"
	"github.com/longbai/cloudphotos/apple2/mac"
	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/internal/clioutput"
	"github.com/longbai/cloudphotos/internal/version"
	"github.com/spf13/pflag"
)

type options struct {
	count                             bool
	library, name, directory, sidecar string
	json, csv, dry, dated, update     bool
	photos.Filter
}

func Run(args []string, out, log io.Writer) error {
	if len(args) == 2 && args[0] == "help" {
		args = []string{args[1], "--help"}
	}
	if len(args) > 0 {
		switch args[0] {
		case "docs", "tutorial":
			_, err := fmt.Fprint(out, apple2.Manual())
			return err
		case "verify":
			return exportDB(append([]string{"verify"}, args[1:]...), out)
		case "theme":
			return theme(args[1:], out)
		case "install", "uninstall", "run", "repl":
			fmt.Fprintln(log, "Deprecated: use a separate Python environment for scripts and packages.")
			return python(args, out, log)
		case "update":
			fmt.Fprintln(log, "Deprecated: update cloudphotos through its original installation method.")
			return upgrade(args[1:], out, log)
		case "snap", "grep", "debug-dump":
			return diagnostic(args, out)
		case "diff":
			return audit(append([]string{"compare"}, args[1:]...), out)
		case "version":
			return Run([]string{"--version"}, out, log)
		case "about":
			_, err := fmt.Fprintln(out, "cloudphotos", version.Current, "· Go CLI for Apple Photos · inspired by https://github.com/RhetTbull/osxphotos")
			return err
		case "preflight":
			return preflight(args[1:], out)
		case "exportdb":
			return exportDB(args[1:], out)
		case "show":
			return showItem(args[1:], out)
		case "smart-albums", "shared-albums":
			return albumList(args, out)
		case "compare", "orphans", "dbversion":
			return audit(args, out)
		}
	}
	var o options
	var extra exporter.Options
	var bridge mac.Bridge
	defer bridge.Close()
	f := pflag.NewFlagSet("cloudphotos apple2", pflag.ContinueOnError)
	f.SetOutput(log)
	f.StringVarP(&o.library, "library", "l", "", "Photos library bundle or Photos.sqlite")
	f.StringArrayVar(&o.Label, "label", nil, "Photos classification label")
	f.StringVar(&o.Address, "address", "", "exact place or country from the Photos search index")
	f.StringArrayVar(&o.Place, "place", nil, "place name substring from the search index")
	f.BoolVar(&o.Search, "search-info", false, "read optional search index for labels and places")
	f.StringArrayVar(&o.Album, "album", nil, "regular album name")
	f.StringArrayVar(&o.Keyword, "keyword", nil, "keyword")
	f.StringArrayVar(&o.Person, "person", nil, "person name")
	f.StringVar(&o.name, "filename", "", "export filename template without extension")
	f.StringVar(&o.directory, "directory", "", "export directory template")
	f.StringVar(&o.Filename, "name", "", "substring of original filename")
	ids := f.StringArray("id", nil, "match asset ID (repeatable)")
	f.BoolVar(&o.count, "count", false, "query: only print the number of matches")
	from := f.String("from", "", "inclusive start date (YYYY-MM-DD)")
	before := f.String("before", "", "exclusive end date (YYYY-MM-DD)")
	large := f.Bool("large", false, "thumb: prefer a large preview for specified UUIDs")
	localOnly := f.Bool("local-only", false, "thumb: use cached files only, without PhotoKit fallback")
	offset := f.Int("offset", 0, "thumb: skip matching items before this page")
	f.StringArrayVar(&o.UUID, "uuid", nil, "asset UUID")
	f.StringVar(&o.From, "from-date", "", "first capture date (YYYY-MM-DD)")
	f.StringVar(&o.To, "to-date", "", "last capture date (YYYY-MM-DD)")
	f.BoolVar(&o.Favorite, "favorite", false, "favorites only")
	f.BoolVar(&o.Photos, "only-photos", false, "photos only")
	f.BoolVar(&o.Movies, "only-movies", false, "videos only")
	f.BoolVar(&o.Hidden, "include-hidden", false, "include hidden assets")
	f.BoolVar(&o.Missing, "missing", false, "only assets without a managed local original")
	f.IntVar(&o.Limit, "limit", 0, "maximum matches (0 for all)")
	f.BoolVar(&o.json, "json", false, "write JSON")
	f.BoolVar(&o.csv, "csv", false, "write CSV (query)")
	f.BoolVar(&o.update, "update", false, "skip byte-identical exports")
	f.BoolVar(&o.dry, "dry-run", false, "preview export without writing")
	f.StringVar(&o.sidecar, "sidecar", "", "write json or xmp metadata alongside each file")
	f.BoolVar(&o.dated, "export-by-date", false, "export to YYYY/MM/DD directories")
	f.BoolVar(&o.Edited, "edited", false, "assets with adjustments")
	f.BoolVar(&o.Live, "live", false, "Live Photos")
	f.BoolVar(&o.HasLocation, "has-location", false, "assets with GPS coordinates")
	f.StringVar(&o.Title, "title", "", "title contains text")
	f.StringVar(&o.Description, "description", "", "description contains text")
	minSize := f.String("min-size", "", "minimum original size (e.g. 200MB)")
	maxSize := f.String("max-size", "", "maximum original size")
	active := f.Bool("active-library", false, "use optional PhotoKit access for the open library with album filters")
	smart := f.String("smart-album", "", "filter by PhotoKit smart album (macOS)")
	shared := f.String("shared-album", "", "filter by PhotoKit shared album (macOS)")
	refRoot := f.String("reference-root", "", "allow bookmarked originals under this directory")
	browse := f.Bool("interactive", false, "inspect selected photos one by one")
	watch := f.Bool("watch", false, "inspect selection changes until interrupted")
	interval := f.Duration("interval", time.Second, "inspect polling interval")
	fallback := f.Bool("use-photos-export", false, "use Photos.app to export missing resources if PhotoKit fails or is disabled")
	download := f.Bool("download-missing", false, "fetch missing resources via PhotoKit (macOS)")
	f.BoolVar(&extra.Catalog, "exportdb", false, "record SHA-256 checksums in destination")
	originalOnly := f.Bool("original-only", false, "export only the unmodified primary resource of each asset")
	f.BoolVar(&extra.SkipOriginal, "skip-original", false, "omit originals")
	f.BoolVar(&extra.SkipOriginalIfEdited, "skip-original-if-edited", false, "omit originals for adjusted assets")
	f.BoolVar(&extra.SkipEdited, "skip-edited", false, "omit edited versions")
	f.BoolVar(&extra.SkipLive, "skip-live", false, "omit paired Live Photo videos")
	f.BoolVar(&extra.SkipRaw, "skip-raw", false, "omit RAW companions")
	f.StringVar(&extra.EditedSuffix, "edited-suffix", "", "edited filename suffix (default _edited)")
	f.BoolVar(&extra.ExifTool, "exiftool", false, "embed metadata in exported copies using ExifTool")
	exportNames := processingFlags(f, &extra)
	f.String("load-config", "", "load trusted JSON options")
	save := f.String("save-config", "", "save options to a new JSON file")
	configOnly := f.Bool("config-only", false, "save options without processing a library")
	args, err := configArgs(args)
	if err != nil {
		return err
	}
	parseAdvanced := advancedFlags(f, &o.Filter)
	help := f.BoolP("help", "h", false, "show usage")
	showVersion := f.Bool("version", false, "show version")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.Changed("address") {
		o.Address = strings.TrimSpace(o.Address)
		if o.Address == "" {
			return errors.New("--address cannot be empty")
		}
	}
	if *showVersion {
		_, err := fmt.Fprintln(out, "cloudphotos", version.Current)
		return err
	}
	cmd := f.Arg(0)
	thumbs := cmd == "thumb" || cmd == "some" || cmd == "thumbnail"
	if !thumbs && (f.Changed("large") || f.Changed("local-only") || f.Changed("offset")) {
		return errors.New("--large, --local-only and --offset require thumb")
	}
	if thumbs && *localOnly && (*smart != "" || *shared != "" || f.Changed("selected")) {
		return errors.New("--local-only excludes Photos selection and PhotoKit album filters")
	}
	if *help || cmd == "help" || len(args) == 0 {
		_, err := fmt.Fprint(out, `cloudphotos apple2 — read and export Apple Photos
Usage: cloudphotos apple2 [options] COMMAND [options]

  theme                    Configure the terminal
  snap DEST | diff A B | grep REGEX | debug-dump   Database tools
  list                     List libraries under ~/Pictures
  dump                     Query all matching metadata as CSV or JSON
  info                     Count matching assets
  template [PATTERN]         Preview a template for matching items
  preflight -l LIB         Check active Photos library and optional PhotoKit access
  inspect                  Inspect selected items (macOS)
  uuid                     Print matching IDs, one per line
  verify DEST              Verify an export catalog
  exportdb list|verify|history|errors DEST  Read or verify an export catalog
  docs | tutorial          Print the bundled user guide
  version | about          Show release or project information
  thumb | some | thumbnail   Read cached previews, falling back to PhotoKit (default 12, max 100)
  query                    Show date, UUID, filename and original path
  albums | keywords | persons   List names and matching asset counts
  export DEST              Export originals, edits, Live Photo and RAW resources
  labels | places          List photo classifications or locations
  dbversion | orphans      Inspect database metadata or untracked originals
  compare LIB1 LIB2        Compare asset UUIDs and metadata
  smart-albums | shared-albums  List PhotoKit albums (macOS)
  show UUID                Reveal asset in Photos.app (macOS)

Use COMMAND --help for command options. Preview exports with --dry-run.

By default hidden and trashed assets are excluded. Filters combine with AND.
`, styledHelp(f.FlagUsages(), out))
		return err
	}
	if o.count && (cmd != "query" || o.csv) {
		return errors.New("--count requires query without --csv")
	}
	o.UUID = append(o.UUID, (*ids)...)
	if *from != "" {
		if o.From != "" && o.From != *from {
			return errors.New("conflicting --from and --from-date")
		}
		o.From = *from
	}
	if *before != "" {
		if o.To != "" {
			return errors.New("choose --before or --to-date")
		}
		day, err := time.Parse(time.DateOnly, *before)
		if err != nil {
			return err
		}
		o.To = day.AddDate(0, 0, -1).Format(time.DateOnly)
	}
	if *save != "" {
		if err := saveConfig(f, *save); err != nil {
			return err
		}
	}
	if *configOnly {
		if *save == "" {
			return errors.New("specify --save-config")
		}
		return nil
	}
	if err := parseAdvanced(); err != nil {
		return err
	}
	if cmd == "list" {
		if f.NArg() != 1 || f.NFlag() > 1 || f.NFlag() == 1 && !o.json {
			return errors.New("usage: cloudphotos apple2 list [--json]")
		}
		paths, err := photos.Libraries()
		if err != nil {
			return err
		}
		if o.json {
			return json.NewEncoder(out).Encode(clioutput.List(paths))
		}
		for _, p := range paths {
			if _, err := fmt.Fprintln(out, p); err != nil {
				return err
			}
		}
		return nil
	}
	interactive := false
	pattern := ""
	if cmd == "template" {
		interactive = f.NArg() == 1
		if !interactive && (f.NArg() != 2 || f.Arg(1) == "") || o.csv || o.json {
			return errors.New("usage: template [PATTERN] [filters]")
		}
		pattern = f.Arg(1)
		o.Search = true
		cmd = "query"
	}
	inspect := cmd == "inspect"
	if *browse && (!inspect || *watch) {
		return errors.New("use inspect --interactive without --watch")
	}
	if (*watch || f.Changed("interval")) && (!inspect || !*watch || *interval < 100*time.Millisecond) {
		return errors.New("use inspect --watch with interval >= 100ms")
	}
	if inspect {
		if len(o.UUID) > 0 || o.csv {
			return errors.New("inspect uses the Photos selection and JSON output")
		}
		cmd = "query"
		o.json = true
	}
	if cmd == "uuid" && o.json {
		return errors.New("uuid prints one ID per line; use query --json for metadata")
	}
	if cmd == "dump" {
		cmd = "query"
		if !o.json {
			o.csv = true
		}
	}
	switch cmd {
	case "export":
		if *originalOnly {
			if extra.SkipOriginal || extra.SkipOriginalIfEdited || extra.ExifTool || extra.AAE || extra.Hardlink || extra.PostCommand != "" {
				return errors.New("--original-only requires original copies without metadata changes, adjustments, hard links or post-processing")
			}
			extra.SkipEdited, extra.SkipLive, extra.SkipRaw = true, true, true
		}
		if f.NArg() != 2 || f.Arg(1) == "" || o.csv {
			return errors.New("usage: cloudphotos apple2 export DEST [filters] [--dry-run] [--sidecar json] [--export-by-date]")
		}
	case "uuid", "thumb", "some", "thumbnail", "info", "query", "albums", "keywords", "persons", "labels", "places":
		for _, name := range append(exportNames, "exportdb", "reference-root", "use-photos-export", "download-missing", "original-only", "skip-original", "skip-original-if-edited", "skip-edited", "skip-live", "skip-raw", "edited-suffix", "exiftool") {
			if f.Changed(name) {
				return fmt.Errorf("--%s requires export", name)
			}
		}
		if o.update || o.name != "" || o.directory != "" || (f.NArg() != 1 && pattern == "") || o.sidecar != "" || o.dated || o.dry || o.csv && (cmd != "query" || o.json) {
			return errors.New("invalid arguments or output mode, see --help")
		}
	default:
		return fmt.Errorf("unknown command %q, see --help", cmd)
	}
	if cmd == "places" || cmd == "labels" {
		o.Search = true
	}
	if o.Limit < 0 || o.Photos && o.Movies {
		return errors.New("invalid limit or conflicting media filters")
	}
	for _, d := range []string{o.From, o.To} {
		if d != "" {
			if _, err := time.Parse(time.DateOnly, d); err != nil {
				return err
			}
		}
	}
	if o.To != "" && o.From > o.To {
		return errors.New("--from-date exceeds --to-date")
	}
	for _, size := range []struct {
		raw  string
		dest *int64
	}{{*minSize, &o.MinSize}, {*maxSize, &o.MaxSize}} {
		if size.raw != "" {
			n, err := humanize.ParseBytes(size.raw)
			if err != nil || n > math.MaxInt64 || n == 0 {
				return fmt.Errorf("invalid file size %q", size.raw)
			}
			*size.dest = int64(n)
		}
	}
	if o.MaxSize != 0 && o.MinSize > o.MaxSize {
		return errors.New("minimum size exceeds maximum")
	}
	if thumbs {

		if !f.Changed("limit") {
			o.Limit = 12
		}
		if o.Limit < 1 || o.Limit > 100 || *offset < 0 {
			return errors.New("thumb requires --limit 1-100 and non-negative --offset")
		}
		if *large && len(o.UUID) == 0 {
			return errors.New("--large requires --id, --uuid or --uuid-from-file")
		}
	}
	root, path, err := photos.Resolve(o.library)
	if err != nil {
		return err
	}
	if *active && *smart == "" && *shared == "" {
		return errors.New("--active-library requires an album filter")
	}
	bridge.ActiveAlbums = *active
	if *smart != "" && *shared != "" {
		return errors.New("choose a smart or shared album")
	}
	if *smart != "" || *shared != "" {
		kind, name := "smart", *smart
		if *shared != "" {
			kind, name = "shared", *shared
		}
		bridge.Database = path
		albums, err := bridge.Albums(kind)
		if err != nil {
			return err
		}
		ids, ok := albums[name]
		if !ok {
			return fmt.Errorf("unknown album %q", name)
		}
		o.Members = map[string]bool{}
		for _, id := range ids {
			o.Members[strings.ToUpper(id)] = true
		}
	}
	if thumbs {
		bridge.Database = path
		return thumbnails(root, path, o, *offset, *large, *localOnly, photoKitPreview(&bridge), out)
	}
	if cmd == "export" {
		bridge.Database = path
		if *refRoot != "" {
			extra.Reference = func(id, dir string) (string, error) { return bridge.Reference(id, *refRoot, dir) }
		}
		if *download {
			extra.Download = bridge.Download
			extra.Resources = bridge.Resources
			if *fallback && !extra.Cleanup {
				extra.Resources = func(id string) (map[string]bool, error) {
					kinds, err := bridge.Resources(id)
					if err != nil {
						fmt.Fprintf(log, "PhotoKit inventory unavailable for %s, optional resources unknown: %v\n", id, err)
					}
					return kinds, nil
				}
			}
		}
		if *fallback {
			extra.Download = func(id, kind, dir string) (string, error) {
				if *download {
					p, err := bridge.Download(id, kind, dir)
					if err == nil {
						return p, nil
					}
					fallback, second := mac.Export(path, id, kind, dir)
					if second != nil {
						return "", errors.Join(err, second)
					}
					return fallback, nil
				}
				return mac.Export(path, id, kind, dir)
			}
		}
		extra.JSON = o.json
		extra.Dry, extra.Update, extra.Dated = o.dry, o.update, o.dated
		extra.Sidecar, extra.Name, extra.Directory = o.sidecar, o.name, o.directory
		return exporter.Run(root, path, f.Arg(1), o.Filter, extra, out, log)
	}
	if interactive {
		return previewTemplates(os.Stdin, out, log, root, path, o.Filter)
	}
	if pattern != "" {
		return photos.Walk(root, path, o.Filter, func(a photos.Asset) error {
			name, err := exporter.Render(pattern, a)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, name)
			return err
		})
	}
	if inspect {
		show := func(ids []string) error {
			if len(ids) == 0 {
				_, err := fmt.Fprintln(out, `{"schema_version":1,"count":0,"items":[]}`)
				return err
			}
			o.UUID = ids
			return report(cmd, root, path, o, out)
		}
		if *browse {
			return browseSelection(os.Stdin, log, path, mac.Apply, show)
		}
		if *watch {
			return watchSelection(path, *interval, mac.Apply, show)
		}
		ids, err := mac.Apply(mac.Request{Action: "inspect", Database: path})
		if err != nil {
			return err
		}
		return show(ids)
	}
	return report(cmd, root, path, o, out)
}

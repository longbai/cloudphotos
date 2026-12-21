package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/auth"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/exporter"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/filters"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/manifest"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/planner"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
)

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func sizePtr(n int64) *int64 {
	if n < 0 {
		return nil
	}
	return &n
}

// ---- list ----

func (a *App) cmdList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List configured profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(true)
			if err != nil {
				return err
			}
			dir, err := a.configDir()
			if err != nil {
				return err
			}
			names, err := catalog.ListProfiles(dir)
			if err != nil {
				return err
			}
			type row struct {
				SchemaVersion int      `json:"schema_version"`
				Profile       string   `json:"profile"`
				Kind          *string  `json:"kind"`
				Sources       []string `json:"sources"`
				LastScan      *string  `json:"last_scan"`
				Items         *int     `json:"items"`
			}
			var items []row
			for _, name := range names {
				c, err := catalog.Open(dir, name, false)
				if err != nil {
					continue
				}
				b, _ := c.Binding()
				act, _ := c.Active()
				c.Close()
				r := row{SchemaVersion: model.SchemaVersion, Profile: name, Sources: []string{}}
				if b != nil {
					r.Kind = strPtr(b.Kind)
					r.Sources = b.Paths
				}
				if act != nil {
					r.LastScan = strPtr(act.FinishedAt)
					n := act.Items
					r.Items = &n
				}
				items = append(items, r)
			}
			switch fmtMode {
			case "json":
				return a.writeJSON(map[string]any{"schema_version": model.SchemaVersion, "profiles": items})
			case "jsonl":
				out := make([]any, len(items))
				for i := range items {
					out[i] = items[i]
				}
				return a.writeJSONL(out)
			case "csv":
				var rows [][]string
				for _, r := range items {
					kind, ls, cnt := "", "", ""
					if r.Kind != nil {
						kind = *r.Kind
					}
					if r.LastScan != nil {
						ls = *r.LastScan
					}
					if r.Items != nil {
						cnt = strconv.Itoa(*r.Items)
					}
					rows = append(rows, []string{r.Profile, kind, strings.Join(r.Sources, ";"), ls, cnt})
				}
				return a.writeCSV([]string{"profile", "kind", "sources", "last_scan", "items"}, rows)
			default:
				if len(items) == 0 {
					fmt.Fprintln(a.Out, "No profiles configured.")
					return nil
				}
				tw := a.newTabWriter()
				fmt.Fprintln(tw, "PROFILE\tKIND\tITEMS\tLAST_SCAN\tSOURCES")
				for _, r := range items {
					kind, ls, cnt := "-", "-", "-"
					if r.Kind != nil {
						kind = *r.Kind
					}
					if r.LastScan != nil {
						ls = *r.LastScan
					}
					if r.Items != nil {
						cnt = strconv.Itoa(*r.Items)
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Profile, kind, cnt, ls, strings.Join(r.Sources, ", "))
				}
				return tw.Flush()
			}
		},
	}
}

// ---- scan ----

func (a *App) cmdImport() *cobra.Command {
	var digest bool
	cmd := &cobra.Command{Use: "import PATH...", Short: "Index directories or ZIPs in an offline profile, leaving originals in place", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate sources before binding a new profile to their paths.
			for _, p := range args {
				if p == "" {
					return apperr.Usagef("empty source path")
				}
				src, err := source.Open(p)
				if err != nil {
					return err
				}
				src.Close()
			}
			return a.runScan(cmd, args, digest, false, false)
		}}
	cmd.Flags().BoolVar(&digest, "digest", false, "Index SHA-256 for comparisons and metadata sync")
	return cmd
}

func (a *App) cmdScan() *cobra.Command {
	var sources []string
	var digest, gpsOnly, skipGPS bool
	var from, before string
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Index a cloud library, local directory or ZIP archive",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("only-movies") && !gpsOnly {
				return apperr.Usagef("--only-movies requires --gps-only")
			}
			if from != "" || before != "" {
				if !gpsOnly {
					return apperr.Usagef("--from and --before require --gps-only")
				}
				for _, d := range []string{from, before} {
					if d != "" {
						if _, err := time.Parse(time.DateOnly, d); err != nil {
							return apperr.Usagef("expected date YYYY-MM-DD")
						}
					}
				}
				if before != "" && before <= from {
					return apperr.Usagef("--before must be later than --from")
				}
			}
			return a.runScan(cmd, sources, digest, gpsOnly, skipGPS)
		},
	}
	gpsFlags(cmd)
	cmd.Flags().StringVar(&from, "from", "", "Resume GPS from this date inclusive (YYYY-MM-DD)")
	cmd.Flags().StringVar(&before, "before", "", "Resume GPS before this date exclusive (YYYY-MM-DD)")
	cmd.Flags().Bool("only-movies", false, "Limit --gps-only to videos")

	cmd.Flags().BoolVar(&gpsOnly, "gps-only", false, "Resume GPS indexing from the current cloud snapshot")
	cmd.Flags().BoolVar(&skipGPS, "skip-gps", false, "Skip reading original file ranges for GPS")
	cmd.MarkFlagsMutuallyExclusive("gps-only", "skip-gps")
	cmd.Flags().StringArrayVar(&sources, "source", nil, "Directory or ZIP archive to index (repeatable)")
	cmd.Flags().BoolVar(&digest, "digest", false, "Compute SHA-256 digests during scan (for --duplicate)")
	cmd.MarkFlagsMutuallyExclusive("gps-only", "source")
	cmd.MarkFlagsMutuallyExclusive("gps-only", "digest")
	return cmd
}

func (a *App) runScan(cmd *cobra.Command, sources []string, digest, gpsOnly, skipGPS bool) error {
	fmtMode, err := a.format(false)
	if err != nil {
		return err
	}
	var absSources []string
	for _, s := range sources {
		p, err := filepath.Abs(s)
		if err != nil {
			return err
		}
		absSources = append(absSources, p)
	}
	c, err := a.openCatalog(true)
	if err != nil {
		return err
	}
	defer c.Close()

	b, err := c.Binding()
	if err != nil {
		return err
	}
	var src source.Source
	if len(absSources) > 0 {
		b, err = c.Bind(catalog.KindOffline, absSources)
		if err != nil {
			return err
		}
		src, err = source.OpenAll(b.Paths)
		if err != nil {
			return err
		}
	} else if b != nil && b.Kind == catalog.KindOffline {
		src, err = source.OpenAll(b.Paths)
		if err != nil {
			return err
		}
	} else {
		// Cloud source (unbound profile or bound to cloud)
		cfgDir, err := a.configDir()
		if err != nil {
			return err
		}
		sess, err := auth.Load(cfgDir, a.Profile)
		if err != nil {
			return err
		}
		acctHash := auth.AccountHash(sess.AccountID)
		if b != nil && len(b.Paths) > 0 && b.Paths[0] != acctHash {
			return apperr.Usagef("profile %q is bound to a different Huawei Cloud account; use another --profile", a.Profile)
		}
		b, err = c.Bind(catalog.KindCloud, []string{acctHash})
		if err != nil {
			return err
		}
		client := source.NewCloud(*sess, a.HTTPClient)
		defer a.persistSession(cfgDir, *sess, client)
		src = client
	}
	defer src.Close()

	cloud, isCloud := src.(*source.CloudClient)
	if gpsOnly {
		if !isCloud {
			return apperr.Usagef("--gps-only requires a cloud profile")
		}
		result, err := a.fillGPS(cmd, c, cloud)
		if err != nil {
			return err
		}
		if fmtMode == "json" {
			return a.writeJSON(result)
		}
		return nil
	}
	var progress func(int)
	if f, ok := a.Err.(*os.File); ok && isatty.IsTerminal(f.Fd()) && b.Kind == catalog.KindCloud {
		progress = func(n int) { fmt.Fprintf(f, "\rIndexed %d cloud items...", n) }
	}
	res, err := c.Scan(cmd.Context(), src, digest, progress)
	if progress != nil {
		fmt.Fprintln(a.Err)
	}
	if err != nil {
		return err
	}
	if !isCloud {
		path, err := a.addressPath()
		if err != nil {
			return err
		}
		if _, err = os.Stat(path); err == nil || a.AddressFile != "" || a.AddressDB != "" {
			book, err := a.openBook(cmd, a.AddressFile != "")
			if err != nil {
				return err
			}
			defer book.Close()
			if _, err = c.IndexAddresses(cmd.Context(), book); err != nil {
				return err
			}
		}
	}
	var gps *catalog.GPSResult
	if isCloud && !skipGPS {
		result, err := a.fillGPS(cmd, c, cloud)
		if err != nil {
			return err
		}
		gps = &result
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(a.Err, "warning: %s\n", w)
	}
	if fmtMode == "json" {
		return a.writeJSON(map[string]any{
			"schema_version": model.SchemaVersion,
			"profile":        a.Profile,
			"scan_id":        res.ScanID,
			"added":          res.Added,
			"assets":         res.Assets,
			"albums":         res.Albums,
			"missing":        res.Missing,
			"hashed":         res.Hashed,
			"gps":            gps,
			"warnings":       len(res.Warnings),
		})
	}
	fmt.Fprintf(a.Out, "Scanned profile %s: %d assets, %d albums", a.Profile, res.Assets, res.Albums)
	if res.Missing > 0 {
		fmt.Fprintf(a.Out, ", %d missing", res.Missing)
	}
	if res.Hashed > 0 {
		fmt.Fprintf(a.Out, ", %d digested", res.Hashed)
	}
	fmt.Fprintln(a.Out)
	return nil
}

func gpsFlags(cmd *cobra.Command) {
	cmd.Flags().Int("gps-workers", 2, "Concurrent GPS reads (1-12, env HUAWEIPHOTOS_GPS_WORKERS, 1 uses single-file mode)")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if raw := os.Getenv("HUAWEIPHOTOS_GPS_WORKERS"); raw != "" && !cmd.Flags().Changed("gps-workers") {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 12 {
				return apperr.Usagef("HUAWEIPHOTOS_GPS_WORKERS must be between 1 and 12")
			}
			if err := cmd.Flags().Set("gps-workers", strconv.Itoa(n)); err != nil {
				return err
			}
		}
		n, _ := cmd.Flags().GetInt("gps-workers")
		if n < 1 || n > 12 {
			return apperr.Usagef("--gps-workers must be between 1 and 12")
		}
		return nil
	}
}

func (a *App) fillGPS(cmd *cobra.Command, c *catalog.Catalog, cloud *source.CloudClient) (catalog.GPSResult, error) {
	fmt.Fprintln(a.Err, "Indexing GPS from image EXIF and video metadata. Ctrl+C to pause, scan --gps-only to resume.")
	workers, _ := cmd.Flags().GetInt("gps-workers")
	start := time.Now()
	book, err := a.openBook(cmd, true)
	if err != nil {
		return catalog.GPSResult{}, fmt.Errorf("initialize addresses: %w", err)
	}
	defer book.Close()
	if _, err = c.IndexAddresses(cmd.Context(), book); err != nil {
		return catalog.GPSResult{}, err
	}
	from, _ := cmd.Flags().GetString("from")
	before, _ := cmd.Flags().GetString("before")
	movies, _ := cmd.Flags().GetBool("only-movies")
	result, err := c.FillGPSWithBook(cmd.Context(), cloud, workers, func(i, n int) {
		if i == 0 {
			fmt.Fprintf(a.Err, "GPS: %d files pending, concurrency %d\n", n, workers)
			return
		}
		rate := float64(i) / time.Since(start).Seconds()
		eta := time.Duration(float64(n-i) / rate * float64(time.Second))
		fmt.Fprintf(a.Err, "GPS: %d/%d (%.1f%%), %.2f files/s, ETA %s\n", i, n, 100*float64(i)/float64(n), rate, eta.Round(time.Second))
	}, book, from, before, movies)
	fmt.Fprintf(a.Err, "GPS: %d checked, %d located, %d with place names, %d failed.\n", result.Checked, result.Located, result.Addressed, result.Failed)
	if err != nil {
		return result, fmt.Errorf("catalog saved, GPS incomplete: %w", err)
	}
	return result, nil
}

// ---- info ----

func (a *App) cmdInfo() *cobra.Command {
	var showCaps bool
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Show library statistics or source capabilities",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(false)
			if err != nil {
				return err
			}
			c, b, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			if showCaps {
				if fmtMode == "json" {
					return a.writeJSON(map[string]any{
						"schema_version": model.SchemaVersion,
						"profile":        a.Profile,
						"capabilities":   snap.Caps,
					})
				}
				tw := a.newTabWriter()
				fmt.Fprintln(tw, "CAPABILITY\tSUPPORTED")
				caps := snap.Caps
				for _, kv := range []struct {
					k string
					v bool
				}{
					{"albums", caps.Albums}, {"capture_time", caps.CaptureTime}, {"favorite", caps.Favorite},
					{"edited", caps.Edited}, {"live", caps.Live}, {"screenshot", caps.Screenshot},
					{"has_raw", caps.HasRaw}, {"title", caps.Title}, {"description", caps.Description},
					{"keywords", caps.Keywords}, {"persons", caps.Persons}, {"places", caps.Places},
					{"labels", caps.Labels}, {"location", caps.Location}, {"source_digest", caps.Digest}, {"range_read", caps.Range},
					{"quality_marks", caps.Quality},
				} {
					fmt.Fprintf(tw, "%s\t%v\n", kv.k, kv.v)
				}
				return tw.Flush()
			}

			var photos, videos, missing, files, unknownSize, unknownTime, unknownQuality int
			var located, addressed, pending, favPhotos, favVideos int
			var knownBytes int64
			for i := range snap.Assets {
				as := &snap.Assets[i]
				if as.Missing {
					missing++
					continue
				}
				if as.Favorite != nil && *as.Favorite {
					if as.Type == model.TypeVideo {
						favVideos++
					} else {
						favPhotos++
					}
				}
				if as.GPSPending {
					pending++
				}
				if as.Latitude != nil && as.Longitude != nil {
					located++
				}
				if len(as.Places) > 0 {
					addressed++
				}
				if as.Type == model.TypeVideo {
					videos++
				} else {
					photos++
				}
				if as.TakenLocal == "" {
					unknownTime++
				}
				for _, r := range as.Resources {
					files++
					if r.Size >= 0 {
						knownBytes += r.Size
					} else {
						unknownSize++
					}
					if r.Quality == model.QualityUnknown {
						unknownQuality++
					}
				}
			}
			latest, _ := c.Latest()
			var latestErr *string
			if latest != nil && latest.ID != snap.Scan.ID && latest.Status == catalog.ScanFailed {
				latestErr = strPtr(latest.Error)
			}

			if fmtMode == "json" {
				var sources []string
				var kind string
				if b != nil {
					sources, kind = b.Paths, b.Kind
				}
				return a.writeJSON(map[string]any{
					"schema_version":  model.SchemaVersion,
					"profile":         a.Profile,
					"source_kind":     kind,
					"sources":         sources,
					"last_scan":       snap.Scan.FinishedAt,
					"assets":          photos + videos,
					"photos":          photos,
					"videos":          videos,
					"favorite":        favPhotos + favVideos,
					"favorite_photos": favPhotos,
					"favorite_videos": favVideos,
					"no_location":     photos + videos - located - pending,
					"gps_pending":     pending, "located": located, "addressed": addressed,
					"missing":         missing,
					"albums":          len(snap.Albums),
					"files":           files,
					"known_bytes":     knownBytes,
					"unknown_size":    unknownSize,
					"unknown_time":    unknownTime,
					"unknown_quality": unknownQuality,
					"last_scan_error": latestErr,
				})
			}

			tw := a.newTabWriter()
			fmt.Fprintf(tw, "Profile:\t%s\n", a.Profile)
			if b != nil {
				fmt.Fprintf(tw, "Source:\t%s (%s)\n", b.Kind, strings.Join(b.Paths, ", "))
			}
			fmt.Fprintf(tw, "Last scan:\t%s\n", snap.Scan.FinishedAt)
			fmt.Fprintf(tw, "Assets:\t%d (%d photos, %d videos)\n", photos+videos, photos, videos)
			fmt.Fprintf(tw, "Favorites:\t%d (%d photos, %d videos)\n", favPhotos+favVideos, favPhotos, favVideos)
			fmt.Fprintf(tw, "GPS:\t%d located, %d with place names, %d pending\n", located, addressed, pending)
			fmt.Fprintf(tw, "Albums:\t%d\n", len(snap.Albums))
			fmt.Fprintf(tw, "Files:\t%d (%d bytes known)\n", files, knownBytes)
			fmt.Fprintf(tw, "Unknown:\t%d size, %d capture_time, %d quality\n", unknownSize, unknownTime, unknownQuality)
			if missing > 0 {
				fmt.Fprintf(tw, "Missing:\t%d\n", missing)
			}
			if latestErr != nil {
				fmt.Fprintf(tw, "Last failed scan:\t%s\n", *latestErr)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&showCaps, "capabilities", false, "Show capabilities supported by this source")
	return cmd
}

// ---- albums ----

func (a *App) cmdAlbums() *cobra.Command {
	var size bool
	cmd := &cobra.Command{
		Use:   "albums",
		Short: "List albums and item counts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(true)
			if err != nil {
				return err
			}
			c, _, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			type row struct {
				SchemaVersion int    `json:"schema_version"`
				ID            string `json:"id"`
				Name          string `json:"name"`
				Count         int    `json:"count"`
			}
			var items []row
			for _, al := range snap.Albums {
				items = append(items, row{SchemaVersion: model.SchemaVersion, ID: al.ID, Name: al.Name, Count: al.Count})
			}
			if size {
				sort.SliceStable(items, func(i, j int) bool { return items[i].Count > items[j].Count })
			}
			switch fmtMode {
			case "json":
				return a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"supported":      snap.Caps.Albums,
					"albums":         items,
				})
			case "jsonl":
				out := make([]any, len(items))
				for i := range items {
					out[i] = items[i]
				}
				return a.writeJSONL(out)
			case "csv":
				var rows [][]string
				for _, al := range items {
					rows = append(rows, []string{al.ID, al.Name, strconv.Itoa(al.Count)})
				}
				return a.writeCSV([]string{"id", "name", "count"}, rows)
			default:
				if !snap.Caps.Albums {
					fmt.Fprintln(a.Out, "This source does not provide album metadata.")
					return nil
				}
				if len(items) == 0 {
					fmt.Fprintln(a.Out, "No albums.")
					return nil
				}
				tw := a.newTabWriter()
				fmt.Fprintln(tw, "ID\tNAME\tCOUNT")
				for _, al := range items {
					fmt.Fprintf(tw, "%s\t%s\t%d\n", al.ID, al.Name, al.Count)
				}
				return tw.Flush()
			}
		},
	}
	cmd.Flags().BoolVarP(&size, "size", "s", false, "Sort by descending number of items")
	return cmd
}

// ---- facet commands: keywords, persons, places, labels ----

func (a *App) cmdFacet(name, short string, capOK func(model.Capabilities) bool, vals func(*model.Asset) []string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(true)
			if err != nil {
				return err
			}
			c, _, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			if !capOK(snap.Caps) {
				return apperr.Usagef("%s is not supported by this source (see info --capabilities)", name)
			}
			counts := map[string]int{}
			for i := range snap.Assets {
				if snap.Assets[i].Missing {
					continue
				}
				seen := map[string]bool{}
				for _, v := range vals(&snap.Assets[i]) {
					if !seen[v] {
						seen[v] = true
						counts[v]++
					}
				}
			}
			type row struct {
				SchemaVersion int    `json:"schema_version"`
				Value         string `json:"value"`
				Count         int    `json:"count"`
			}
			items := make([]row, 0, len(counts))
			for k, v := range counts {
				items = append(items, row{SchemaVersion: model.SchemaVersion, Value: k, Count: v})
			}
			sort.Slice(items, func(i, j int) bool {
				if items[i].Count != items[j].Count {
					return items[i].Count > items[j].Count
				}
				return items[i].Value < items[j].Value
			})
			switch fmtMode {
			case "json":
				return a.writeJSON(map[string]any{"schema_version": model.SchemaVersion, name: items})
			case "jsonl":
				out := make([]any, len(items))
				for i := range items {
					out[i] = items[i]
				}
				return a.writeJSONL(out)
			case "csv":
				var rows [][]string
				for _, r := range items {
					rows = append(rows, []string{r.Value, strconv.Itoa(r.Count)})
				}
				return a.writeCSV([]string{name, "count"}, rows)
			default:
				if len(items) == 0 {
					fmt.Fprintf(a.Out, "No %s.\n", name)
					return nil
				}
				tw := a.newTabWriter()
				fmt.Fprintf(tw, "%s\tCOUNT\n", strings.ToUpper(name))
				for _, r := range items {
					fmt.Fprintf(tw, "%s\t%d\n", r.Value, r.Count)
				}
				return tw.Flush()
			}
		},
	}
}

// ---- query ----

type queryResourceJSON struct {
	Role    string  `json:"role"`
	Name    string  `json:"name"`
	Size    *int64  `json:"size"`
	SHA256  *string `json:"sha256"`
	Quality string  `json:"quality"`
}

type queryAlbumJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type queryRowJSON struct {
	SchemaVersion int                 `json:"schema_version"`
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Type          string              `json:"type"`
	TakenLocal    *string             `json:"taken_local"`
	TakenOffset   *string             `json:"taken_offset"`
	Size          *int64              `json:"size"`
	Files         int                 `json:"files"`
	Favorite      *bool               `json:"favorite"`
	Edited        *bool               `json:"edited,omitempty"`
	Live          *bool               `json:"live,omitempty"`
	HasRaw        *bool               `json:"has_raw,omitempty"`
	Screenshot    *bool               `json:"screenshot,omitempty"`
	Latitude      *float64            `json:"latitude,omitempty"`
	Longitude     *float64            `json:"longitude,omitempty"`
	Places        []string            `json:"places,omitempty"`
	AddressZH     string              `json:"address_zh,omitempty"`
	AddressEN     string              `json:"address_en,omitempty"`
	CountryZH     string              `json:"country_zh,omitempty"`
	CountryEN     string              `json:"country_en,omitempty"`
	Title         *string             `json:"title,omitempty"`
	Description   *string             `json:"description,omitempty"`
	Keywords      []string            `json:"keywords,omitempty"`
	Persons       []string            `json:"persons,omitempty"`
	Labels        []string            `json:"labels,omitempty"`
	LocalEdit     bool                `json:"local_edit,omitempty"`
	InferredGPS   bool                `json:"inferred_gps,omitempty"`
	HasLocation   *bool               `json:"has_location,omitempty"`
	Missing       bool                `json:"missing,omitempty"`
	DupGroup      *string             `json:"duplicate_group,omitempty"`
	Albums        []queryAlbumJSON    `json:"albums,omitempty"`
	Resources     []queryResourceJSON `json:"resources,omitempty"`
	Source        *string             `json:"source,omitempty"`
}

func (a *App) cmdQuery() *cobra.Command {
	var opts filters.Options
	var countOnly, details, quiet, mute bool
	var fields, prints []string
	cmd := &cobra.Command{
		Use:     "query",
		Aliases: []string{"dump", "inspect", "show"},
		Short:   "Query assets in the active catalog snapshot",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.CalledAs() == "inspect" || cmd.CalledAs() == "show" {
				if len(args) != 1 || len(fields) != 0 {
					return apperr.Usagef("expected one asset ID")
				}
				opts.IDs = append(opts.IDs, args[0])
				details = true
			}
			if cmd.CalledAs() != "inspect" && cmd.CalledAs() != "show" && len(args) != len(fields) {
				return apperr.Usagef("expected --field FIELD TEMPLATE for each custom column")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fmtMode, err := a.format(!countOnly)
			if (cmd.CalledAs() == "inspect" || cmd.CalledAs() == "show") && fmtMode == "text" {
				fmtMode = "json"
			}
			if cmd.CalledAs() == "dump" {
				details = true
				if fmtMode == "text" {
					fmtMode = "csv"
				}
			}

			if err != nil {
				return err
			}
			c, _, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			res, err := filters.Apply(snap, opts)
			if err != nil {
				return err
			}
			if !mute {
				for _, note := range res.Notes {
					fmt.Fprintf(a.Err, "note: %s\n", note)
				}
			}
			fileCount := 0
			for _, as := range res.Assets {
				fileCount += len(as.Resources)
			}
			if countOnly {
				if fmtMode == "json" {
					return a.writeJSON(map[string]any{
						"schema_version": model.SchemaVersion,
						"count":          len(res.Assets),
						"files":          fileCount,
					})
				}
				fmt.Fprintln(a.Out, len(res.Assets))
				return nil
			}

			if len(prints) > 0 {
				if (fmtMode == "json" || fmtMode == "jsonl") && (!quiet || len(fields) > 0) {
					return apperr.Usagef("use --quiet with --print to avoid mixing text with JSON")
				}
				ts, err := compileText(prints)
				if err != nil {
					return err
				}
				for _, as := range res.Assets {
					for _, t := range ts {
						if line := t.Text(as); line != "" {
							fmt.Fprintln(a.Out, line)
						}
					}
				}
			}
			if quiet && len(fields) == 0 {
				return nil
			}
			if len(fields) > 0 {
				return a.reportPhotos(res.Assets, fmtMode, fields, args)
			}
			buildRow := func(as *model.Asset) queryRowJSON {
				r := queryRowJSON{
					SchemaVersion: model.SchemaVersion,
					ID:            as.ID,
					Name:          as.Name,
					Type:          as.Type,
					TakenLocal:    strPtr(as.TakenLocal),
					TakenOffset:   strPtr(as.TakenOffset),
					Size:          sizePtr(as.PrimarySize()),
					Files:         len(as.Resources),
					Favorite:      as.Favorite,
					Missing:       as.Missing,
				}
				if res.DupGroup != nil {
					if g := res.DupGroup[as.ID]; g != "" {
						r.DupGroup = &g
					}
				}
				if details {
					_, r.LocalEdit = snap.Edits[as.ID]
					r.InferredGPS = as.InferredGPS
					r.Title, r.Description, r.Keywords, r.Persons, r.Labels = as.Title, as.Description, as.Keywords, as.Persons, as.Labels
					r.Edited, r.Live, r.HasRaw, r.Screenshot = as.Edited, as.Live, as.HasRaw, as.Screenshot
					hasLoc := as.Latitude != nil && as.Longitude != nil
					if !as.GPSPending {
						r.HasLocation = &hasLoc
					}
					r.Latitude, r.Longitude, r.Places = as.Latitude, as.Longitude, as.Places
					r.AddressZH, r.AddressEN, r.CountryZH, r.CountryEN = as.AddressZH, as.AddressEN, as.CountryZH, as.CountryEN
					r.Source = strPtr(as.SourceKey)
					r.Albums = make([]queryAlbumJSON, 0, len(as.AlbumIDs))
					for _, id := range as.AlbumIDs {
						name := ""
						if al := snap.AlbumByID(id); al != nil {
							name = al.Name
						}
						r.Albums = append(r.Albums, queryAlbumJSON{ID: id, Name: name})
					}
					r.Resources = make([]queryResourceJSON, 0, len(as.Resources))
					for _, rs := range as.Resources {
						r.Resources = append(r.Resources, queryResourceJSON{
							Role: rs.Role, Name: rs.Name, Size: sizePtr(rs.Size),
							SHA256: strPtr(rs.SHA256), Quality: rs.Quality,
						})
					}
				}
				return r
			}

			switch fmtMode {
			case "json":
				items := make([]queryRowJSON, 0, len(res.Assets))
				for _, as := range res.Assets {
					items = append(items, buildRow(as))
				}
				return a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"count":          len(items),
					"files":          fileCount,
					"items":          items,
				})
			case "jsonl":
				out := make([]any, 0, len(res.Assets))
				for _, as := range res.Assets {
					out = append(out, buildRow(as))
				}
				return a.writeJSONL(out)
			case "csv":
				var rows [][]string
				for _, as := range res.Assets {
					sz := ""
					if s := as.PrimarySize(); s >= 0 {
						sz = strconv.FormatInt(s, 10)
					}
					fav := ""
					if as.Favorite != nil {
						fav = strconv.FormatBool(*as.Favorite)
					}
					row := []string{as.ID, as.TakenLocal, as.TakenOffset, as.Type, as.Name, sz, strconv.Itoa(len(as.Resources)), fav}
					if details {
						row = append(row, strings.Join(as.AlbumNames, ", "), strings.Join(as.Places, ", "), coordinate(as.Latitude), coordinate(as.Longitude), strings.Join(as.Keywords, ", "), strings.Join(as.Persons, ", "), strings.Join(as.Labels, ", "), optional(as.Title), optional(as.Description))
					}
					rows = append(rows, row)
				}
				header := []string{"id", "taken_local", "taken_offset", "type", "name", "size", "files", "favorite"}
				if details {
					header = append(header, "albums", "places", "latitude", "longitude", "keywords", "persons", "labels", "title", "description")
				}
				return a.writeCSV(header, rows)
			default:
				if len(res.Assets) == 0 {
					return nil
				}
				tw := a.newTabWriter()
				if details {
					fmt.Fprintln(tw, "ID\tTAKEN\tTYPE\tNAME\tFILES\tALBUMS\tCOMPONENTS\tPLACES")
					for _, as := range res.Assets {
						taken := "-"
						if as.TakenLocal != "" {
							taken = as.TakenLocal + as.TakenOffset
						}
						var alNames, compNames []string
						for _, id := range as.AlbumIDs {
							if al := snap.AlbumByID(id); al != nil {
								alNames = append(alNames, al.Name)
							} else {
								alNames = append(alNames, id)
							}
						}
						for _, rs := range as.Resources {
							compNames = append(compNames, fmt.Sprintf("%s:%s(%s)", rs.Role, rs.Name, rs.Quality))
						}
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n",
							as.ID, taken, as.Type, as.Name, len(as.Resources),
							strings.Join(alNames, ","), strings.Join(compNames, ","), strings.Join(as.Places, ","))
					}
				} else {
					fmt.Fprintln(tw, "ID\tTAKEN\tTYPE\tNAME\tSIZE\tFILES")
					for _, as := range res.Assets {
						taken := "-"
						if as.TakenLocal != "" {
							taken = as.TakenLocal + as.TakenOffset
						}
						sz := "-"
						if s := as.PrimarySize(); s >= 0 {
							sz = strconv.FormatInt(s, 10)
						}
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n",
							as.ID, taken, as.Type, as.Name, sz, len(as.Resources))
					}
				}
				return tw.Flush()
			}
		},
	}
	a.addFilterFlags(cmd, &opts)
	cmd.Flags().StringArrayVarP(&fields, "field", "f", nil, "Custom column: --field FIELD TEMPLATE (repeatable)")
	cmd.Flags().StringArrayVar(&prints, "print", nil, "Print a template per item (repeatable)")
	cmd.Flags().BoolVar(&quiet, "quiet", false, "Suppress standard query output")
	cmd.Flags().BoolVar(&mute, "mute", false, "Suppress query notes")
	cmd.Flags().BoolVar(&countOnly, "count", false, "Only print the matched item count")
	cmd.Flags().BoolVar(&details, "details", false, "Include albums, components and quality details")
	return cmd
}

// ---- template ----

func (a *App) cmdTemplate() *cobra.Command {
	var opts filters.Options
	var pattern string
	cmd := &cobra.Command{
		Use:   "template [PATTERN]",
		Short: "Preview rendered export paths for matching assets",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fmtMode, err := a.format(true)
			if err != nil {
				return err
			}
			if len(args) == 1 && cmd.Flags().Changed("template") || len(args) == 0 && !cmd.Flags().Changed("template") {
				return apperr.Usagef("specify one PATTERN or --template")
			}
			if len(args) == 1 {
				pattern = args[0]
			}
			var rend *planner.Renderer
			var text *planner.Template
			if cmd.Flags().Changed("template") {
				text, err = planner.ParseText(pattern)
			} else {
				rend, err = planner.SplitFull(pattern)
			}
			if err != nil {
				return err
			}
			c, _, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			res, err := filters.Apply(snap, opts)
			if err != nil {
				return err
			}
			for _, note := range res.Notes {
				fmt.Fprintf(a.Err, "note: %s\n", note)
			}

			if text != nil {
				for _, as := range res.Assets {
					fmt.Fprintln(a.Out, text.Text(as))
				}
				return nil
			}
			type row struct {
				SchemaVersion int      `json:"schema_version"`
				AssetID       string   `json:"asset_id"`
				Role          string   `json:"role"`
				Path          string   `json:"path"`
				MissingFields []string `json:"missing_fields"`
			}
			var items []row
			for _, as := range res.Assets {
				ptrs := make([]*model.Resource, len(as.Resources))
				for i := range as.Resources {
					ptrs[i] = &as.Resources[i]
				}
				paths, missing := rend.RenderAsset(as, ptrs)
				if missing == nil {
					missing = []string{}
				}
				for i, rs := range ptrs {
					items = append(items, row{
						SchemaVersion: model.SchemaVersion,
						AssetID:       as.ID,
						Role:          rs.Role,
						Path:          paths[i],
						MissingFields: missing,
					})
				}
			}
			switch fmtMode {
			case "json":
				return a.writeJSON(map[string]any{"schema_version": model.SchemaVersion, "items": items})
			case "jsonl":
				out := make([]any, len(items))
				for i := range items {
					out[i] = items[i]
				}
				return a.writeJSONL(out)
			case "csv":
				var rows [][]string
				for _, r := range items {
					rows = append(rows, []string{r.AssetID, r.Role, r.Path, strings.Join(r.MissingFields, ";")})
				}
				return a.writeCSV([]string{"asset_id", "role", "path", "missing_fields"}, rows)
			default:
				tw := a.newTabWriter()
				if len(items) > 0 {
					fmt.Fprintln(tw, "ASSET_ID\tROLE\tPATH\tMISSING")
				}
				for _, r := range items {
					miss := "-"
					if len(r.MissingFields) > 0 {
						miss = strings.Join(r.MissingFields, ",")
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.AssetID, r.Role, r.Path, miss)
				}
				return tw.Flush()
			}
		},
	}
	a.addFilterFlags(cmd, &opts)
	cmd.Flags().StringVarP(&pattern, "template", "T", "", "Render a text template once per matching asset")
	return cmd
}

// ---- export ----

func (a *App) cmdExport() *cobra.Command {
	var opts filters.Options
	var dirTpl, fileTpl, reportPath string
	var sidecars []string
	var dryRun, update, onlyNew, updateErrors, requireOriginal, touchFile bool
	var skipEdited, skipLive, skipRaw, byDate, noProgress bool
	var retries int

	cmd := &cobra.Command{
		Use:   "export DEST",
		Short: "Export matching assets into DEST",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fmtMode, err := a.format(false)
			if err != nil {
				return err
			}
			dest, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}

			if retries < 0 || retries > 20 {
				return apperr.Usagef("--retry must be between 0 and 20")
			}
			// Validate mutually exclusive incremental modes.
			modeCount := 0
			mode := ""
			if update {
				modeCount++
				mode = planner.ModeUpdate
			}
			if onlyNew {
				modeCount++
				mode = planner.ModeOnlyNew
			}
			if updateErrors {
				modeCount++
				mode = planner.ModeUpdateErrors
			}
			if modeCount > 1 {
				return apperr.Usagef("--update, --only-new and --update-errors are mutually exclusive")
			}

			var sidecarJSON, sidecarXMP bool
			for _, sc := range sidecars {
				for _, part := range strings.Split(sc, ",") {
					switch strings.ToLower(strings.TrimSpace(part)) {
					case "":
					case "json":
						sidecarJSON = true
					case "xmp":
						sidecarXMP = true
					default:
						return apperr.Usagef("unsupported --sidecar %q (supported: json, xmp)", part)
					}
				}
			}

			if dryRun && reportPath != "" && reportPath != "-" {
				return apperr.Usagef("--dry-run only allows --report - (stdout), not a file path")
			}

			if byDate {
				dirTpl = "{year}/{month}/{day}"
			}
			rend, err := planner.NewRenderer(dirTpl, fileTpl)
			if err != nil {
				return err
			}

			c, b, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()

			if b == nil {
				return apperr.Usagef("profile %q has no source bound", a.Profile)
			}

			// Reject overlapping source directory and DEST (offline sources).
			if b.Kind == catalog.KindOffline {
				destReal := resolveReal(dest)
				for _, sp := range b.Paths {
					srcReal := resolveReal(sp)
					if planner.IsUnderOrEqual(destReal, srcReal) || planner.IsUnderOrEqual(srcReal, destReal) {
						return apperr.Usagef("destination %s and source %s must not contain each other", dest, sp)
					}
				}
			}

			res, err := filters.Apply(snap, opts)
			if err != nil {
				return err
			}
			for _, note := range res.Notes {
				fmt.Fprintf(a.Err, "note: %s\n", note)
			}

			var src source.Source
			if !dryRun {
				switch b.Kind {
				case catalog.KindOffline:
					src, err = source.OpenAll(b.Paths)
					if err != nil {
						return err
					}
				case catalog.KindCloud:
					cfgDir, err := a.configDir()
					if err != nil {
						return err
					}
					sess, err := auth.Load(cfgDir, a.Profile)
					if err != nil {
						return err
					}
					if len(b.Paths) > 0 && b.Paths[0] != auth.AccountHash(sess.AccountID) {
						return apperr.Usagef("profile %q is bound to a different Huawei Cloud account; use another --profile", a.Profile)
					}
					client := source.NewCloud(*sess, a.HTTPClient)
					defer a.persistSession(cfgDir, *sess, client)
					src = client
				default:
					return apperr.Usagef("unsupported source kind %q", b.Kind)
				}
				defer src.Close()
			}

			var reportW io.Writer
			var reportFile *os.File
			reportToStdout := false
			if reportPath == "-" {
				reportW = a.Out
				reportToStdout = true
			} else if reportPath != "" {
				reportFile, err = os.Create(reportPath)
				if err != nil {
					return err
				}
				defer reportFile.Close()
				reportW = reportFile
			}

			skipRoles := map[string]bool{}
			if skipEdited {
				skipRoles[model.RoleEdited] = true
			}
			if skipLive {
				skipRoles[model.RoleLiveVideo] = true
			}
			if skipRaw {
				skipRoles[model.RoleRaw] = true
			}

			sum, runErr := exporter.Run(cmd.Context(), exporter.Config{
				Dest:            dest,
				Src:             src,
				Snapshot:        snap,
				Assets:          res.Assets,
				Renderer:        rend,
				Mode:            mode,
				Sidecar:         sidecarJSON,
				SidecarXMP:      sidecarXMP,
				TouchFile:       touchFile,
				RequireOriginal: requireOriginal,
				SkipRoles:       skipRoles,
				DryRun:          dryRun,
				SourceID:        b.SourceID,
				Profile:         a.Profile,
				Report:          reportW,
				Progress:        a.Err,
				NoProgress:      noProgress,
				Retries:         retries,
			})
			if sum == nil {
				return runErr
			}

			if reportToStdout {
				// Keep stdout pure JSONL when --report - is used.
				fmt.Fprintf(a.Err, "summary: assets=%d files=%d to_write=%d written=%d skipped=%d sidecars=%d failed=%d\n",
					sum.Plan.Assets, sum.Plan.Files, sum.Plan.ToWrite, sum.Written, sum.Skipped, sum.SidecarsWritten, sum.Failed)
				return runErr
			}

			if fmtMode == "json" {
				if err := a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"dest":           dest,
					"summary":        sum,
				}); err != nil {
					return err
				}
				return runErr
			}

			if dryRun {
				fmt.Fprintf(a.Out, "Dry-run plan for %s:\n", dest)
				fmt.Fprintf(a.Out, "  Assets: %d, Files: %d\n", sum.Plan.Assets, sum.Plan.Files)
				fmt.Fprintf(a.Out, "  To write: %d (%d bytes", sum.Plan.ToWrite, sum.Plan.BytesToWrite)
				if sum.Plan.UnknownSize > 0 {
					fmt.Fprintf(a.Out, ", %d unknown size", sum.Plan.UnknownSize)
				}
				fmt.Fprintf(a.Out, "), To check: %d, Skipped: %d, Renamed: %d\n", sum.Plan.ToCheck, sum.Plan.Skipped, sum.Plan.Renamed)
				if sum.Plan.Sidecars > 0 {
					fmt.Fprintf(a.Out, "  Sidecars: %d\n", sum.Plan.Sidecars)
				}
				if sum.Plan.UnknownQuality > 0 {
					fmt.Fprintf(a.Out, "  Unknown quality: %d\n", sum.Plan.UnknownQuality)
				}
				if sum.Plan.Failed > 0 {
					fmt.Fprintf(a.Out, "  Rejected: %d\n", sum.Plan.Failed)
				}
				return runErr
			}

			fmt.Fprintf(a.Out, "Exported to %s: %d written (%d bytes), %d skipped, %d sidecars, %d failed\n",
				dest, sum.Written, sum.Bytes, sum.Skipped, sum.SidecarsWritten, sum.Failed)
			return runErr
		},
	}

	a.addFilterFlags(cmd, &opts)
	f := cmd.Flags()
	f.IntVar(&retries, "retry", 4, "Retries for interrupted file transfers (0-20)")
	f.BoolVar(&noProgress, "no-progress", false, "Suppress periodic progress counts, keep warnings and errors")
	f.BoolVar(&byDate, "export-by-date", false, "Place exports under YYYY/MM/DD")
	f.StringVar(&dirTpl, "directory", "{year}/{month}", "Directory path template")
	cmd.MarkFlagsMutuallyExclusive("export-by-date", "directory")
	f.StringVar(&fileTpl, "filename", "{stem}.{ext}", "Filename template")
	f.StringArrayVar(&sidecars, "sidecar", nil, "Write sidecar metadata files: json, xmp (repeatable)")
	f.BoolVar(&touchFile, "touch-file", false, "Set exported file modification time to capture time")
	f.BoolVar(&dryRun, "dry-run", false, "Plan export without writing any files")
	f.BoolVar(&update, "update", false, "Incrementally update an existing export destination")
	f.BoolVar(&onlyNew, "only-new", false, "Only export items never successfully exported before")
	f.BoolVar(&updateErrors, "update-errors", false, "Retry items that failed in an earlier export")
	f.StringVar(&reportPath, "report", "", "Write JSONL per-item report to PATH (or - for stdout)")
	f.BoolVar(&requireOriginal, "require-original", false, "Fail items whose quality is unknown instead of exporting them")
	f.BoolVar(&skipEdited, "skip-edited", false, "Skip edited version components")
	f.BoolVar(&skipLive, "skip-live", false, "Skip standalone live photo video components")
	f.BoolVar(&skipRaw, "skip-raw", false, "Skip RAW components")
	return cmd
}

// resolveReal resolves symlinks on the longest existing prefix of p.
func resolveReal(p string) string {
	clean := filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		return r
	}
	dir := filepath.Dir(clean)
	if dir == clean {
		return clean
	}
	return filepath.Join(resolveReal(dir), filepath.Base(clean))
}

// ---- verify ----

func (a *App) cmdVerify() *cobra.Command {
	return &cobra.Command{
		Use:   "verify DEST",
		Short: "Verify exported files against DEST/.huaweiphotos/manifest.sqlite offline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fmtMode, err := a.format(true)
			if err != nil {
				return err
			}
			dest, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			res, err := manifest.Verify(cmd.Context(), dest)
			if err != nil {
				return err
			}

			switch fmtMode {
			case "json":
				if err := a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"dest":           res.Dest,
					"total":          res.Total,
					"ok":             res.OK,
					"missing":        res.Missing,
					"corrupted":      res.Corrupted,
					"unreadable":     res.Unreadable,
					"entries":        res.Entries,
				}); err != nil {
					return err
				}
			case "jsonl":
				out := make([]any, 0, len(res.Entries))
				for _, e := range res.Entries {
					out = append(out, map[string]any{
						"schema_version":  model.SchemaVersion,
						"asset_id":        e.AssetID,
						"role":            e.Role,
						"kind":            e.Kind,
						"path":            e.Path,
						"status":          e.Status,
						"expected_size":   e.ExpectedSize,
						"actual_size":     e.ActualSize,
						"expected_sha256": e.ExpectedSHA256,
						"actual_sha256":   e.ActualSHA256,
						"error":           e.Error,
					})
				}
				if err := a.writeJSONL(out); err != nil {
					return err
				}
			case "csv":
				var rows [][]string
				for _, e := range res.Entries {
					actSz := ""
					if e.ActualSize != nil {
						actSz = strconv.FormatInt(*e.ActualSize, 10)
					}
					rows = append(rows, []string{
						e.Status, e.AssetID, e.Role, e.Kind, e.Path,
						strconv.FormatInt(e.ExpectedSize, 10), actSz, e.ExpectedSHA256, e.ActualSHA256, e.Error,
					})
				}
				if err := a.writeCSV([]string{"status", "asset_id", "role", "kind", "path", "expected_size", "actual_size", "expected_sha256", "actual_sha256", "error"}, rows); err != nil {
					return err
				}
			default:
				fmt.Fprintf(a.Out, "Verified %s: %d ok, %d missing, %d corrupted, %d unreadable (total %d)\n",
					res.Dest, res.OK, res.Missing, res.Corrupted, res.Unreadable, res.Total)
				if res.HasDiff() {
					tw := a.newTabWriter()
					fmt.Fprintln(tw, "STATUS\tPATH\tDETAIL")
					for _, e := range res.Entries {
						if e.Status == manifest.VerifyOK {
							continue
						}
						detail := e.Error
						if detail == "" && e.Status == manifest.VerifyCorrupted {
							detail = fmt.Sprintf("sha256 mismatch (expected %s)", e.ExpectedSHA256[:12])
						}
						fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Status, e.Path, detail)
					}
					if err := tw.Flush(); err != nil {
						return err
					}
				}
			}

			if res.HasDiff() {
				return apperr.SilentErr(apperr.Mismatch)
			}
			return nil
		},
	}
}

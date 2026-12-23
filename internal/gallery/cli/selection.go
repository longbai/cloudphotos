package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/filters"
	"github.com/spf13/cobra"
)

// Keep repeated --uuid and --id additive. In particular, an empty inclusion
// file must never turn an export into a request for the entire library.
func (a *App) selectionFlags(cmd *cobra.Command, o *filters.Options) {
	var ids, files, skipFiles []string
	f := cmd.Flags()
	f.StringArrayVar(&ids, "uuid", nil, "Match an asset ID (repeatable)")
	f.StringArrayVar(&files, "uuid-from-file", nil, "Read one ID per line, or - for stdin")
	f.StringArrayVar(&o.SkipIDs, "skip-uuid", nil, "Exclude an asset ID (repeatable)")
	f.StringArrayVar(&skipFiles, "skip-uuid-from-file", nil, "Exclude IDs read from a file or -")
	f.BoolVar(&o.CaseSensitive, "case-sensitive", false, "Match filename and metadata case exactly")
	f.BoolVarP(&o.IgnoreCase, "ignore-case", "i", false, "Ignore case when matching text")
	f.StringArrayVar(&o.Patterns, "regex", nil, "Match a regular expression against the filename or --match-template")
	f.StringVar(&o.MatchTemplate, "match-template", "{filename}", "Render this template for --regex")
	var center, address string
	f.StringVar(&address, "address", "", "Indexed city or country, or a point name with --radius-km")

	f.StringVar(&center, "near", "", "Search around latitude,longitude")
	f.Float64Var(&o.Radius, "radius-km", 1, "Search radius for --near or --address, in kilometers")
	f.StringArrayVar(&o.Extensions, "ext", nil, "File extension, e.g. heic or mp4 (repeatable)")
	f.StringVar(&o.FromTime, "from-time", "", "Local time of day, inclusive (HH:MM[:SS])")
	f.StringVar(&o.ToTime, "to-time", "", "Local time of day, exclusive (HH:MM[:SS])")
	f.BoolVar(&o.InAlbum, "in-album", false, "Require album membership")
	f.BoolVar(&o.NotInAlbum, "not-in-album", false, "Only items in no albums")
	f.BoolVar(&o.NotMissing, "not-missing", false, "Only items present in the snapshot (default)")
	f.BoolVar(&o.NotEdited, "not-edited", false, "Only items confirmed unedited")
	f.BoolVar(&o.NotLive, "not-live", false, "Only items confirmed not live")
	f.BoolVar(&o.NotScreenshot, "not-screenshot", false, "Exclude screenshots and unknown status")
	f.BoolVar(&o.NoKeyword, "no-keyword", false, "Only items without keywords")
	f.BoolVar(&o.NoTitle, "no-title", false, "Only items without a title")
	f.BoolVar(&o.NoDescription, "no-description", false, "Only items without a description")
	cmd.MarkFlagsMutuallyExclusive("address", "near")
	cmd.MarkFlagsMutuallyExclusive("case-sensitive", "ignore-case")
	for _, pair := range [][2]string{{"in-album", "not-in-album"}, {"album", "not-in-album"}, {"album-id", "not-in-album"}, {"missing", "not-missing"}, {"edited", "not-edited"}, {"live", "not-live"}, {"screenshot", "not-screenshot"}, {"keyword", "no-keyword"}, {"title", "no-title"}, {"description", "no-description"}} {
		cmd.MarkFlagsMutuallyExclusive(pair[0], pair[1])
	}
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if f.Changed("near") {
			lat, lon, err := parsePosition(center)
			if err != nil {
				return err
			}
			o.Center = &[2]float64{lat, lon}
		} else if f.Changed("address") {
			address = strings.TrimSpace(address)
			if address == "" {
				return apperr.Usagef("--address cannot be empty")
			}
			if f.Changed("radius-km") {
				matches, err := a.lookup(cmd, address)
				if err != nil {
					return err
				}
				if len(matches) != 1 {
					return apperr.Usagef("ambiguous address %q; use 'address lookup' and choose --near LAT,LON", address)
				}
				o.Center = &[2]float64{matches[0].Lat, matches[0].Lon}
			} else {
				a.addressFilter = address
			}
		} else if f.Changed("radius-km") {
			return apperr.Usagef("--radius-km requires --near or --address")
		}
		if f.Changed("match-template") && !f.Changed("regex") {
			return apperr.Usagef("--match-template requires --regex")
		}
		o.IDs = append(o.IDs, ids...)
		o.RequireID = len(files) > 0
		stdin := false
		for _, group := range []struct {
			paths []string
			dst   *[]string
		}{{files, &o.IDs}, {skipFiles, &o.SkipIDs}} {
			for _, p := range group.paths {
				var file *os.File
				r := cmd.InOrStdin()
				if p == "-" {
					if stdin {
						return apperr.Usagef("stdin can only be read once")
					}
					stdin = true
				} else {
					var err error
					file, err = os.Open(p)
					if err != nil {
						return err
					}
					r = file
				}
				sc := bufio.NewScanner(r)
				for sc.Scan() {
					id := strings.TrimSpace(sc.Text())
					if id != "" && !strings.HasPrefix(id, "#") {
						*group.dst = append(*group.dst, id)
					}
				}
				if file != nil {
					file.Close()
				}
				if err := sc.Err(); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func (a *App) selected(cmd *cobra.Command, opts filters.Options, mute bool) (*catalog.Snapshot, *filters.Result, error) {
	snap, err := a.snapshot(cmd)
	if err != nil {
		return nil, nil, err
	}
	res, err := filters.Apply(snap, opts)
	if err == nil && !mute {
		for _, note := range res.Notes {
			fmt.Fprintln(a.Err, "note:", note)
		}
	}
	return snap, res, err
}

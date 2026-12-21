package cli

import (
	"github.com/spf13/cobra"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/filters"
)

func (a *App) addFilterFlags(cmd *cobra.Command, o *filters.Options) {
	f := cmd.Flags()
	f.StringArrayVar(&o.IDs, "id", nil, "Match exact asset ID (repeatable)")
	f.StringArrayVar(&o.Albums, "album", nil, "Match album name (repeatable)")
	f.StringArrayVar(&o.AlbumIDs, "album-id", nil, "Match album ID (repeatable)")
	f.StringArrayVar(&o.Names, "name", nil, "Match original filename substring (repeatable)")

	f.IntSliceVar(&o.Years, "year", nil, "Match capture year (repeatable)")
	f.StringVar(&o.From, "from", "", "Capture date lower bound inclusive (YYYY-MM-DD)")
	f.StringVar(&o.FromDate, "from-date", "", "Alias for --from (YYYY-MM-DD)")
	f.StringVar(&o.Before, "before", "", "Capture date upper bound exclusive (YYYY-MM-DD)")
	f.StringVar(&o.ToDate, "to-date", "", "Inclusive end date or exclusive ISO timestamp")

	f.StringArrayVar(&o.Types, "type", nil, "Match media type: photo or video (repeatable)")
	f.BoolVar(&o.OnlyPhotos, "only-photos", false, "Only select photos (including live photos)")
	f.BoolVar(&o.OnlyMovies, "only-movies", false, "Only select videos")

	f.BoolVar(&o.Favorite, "favorite", false, "Only select items confirmed as favorite")
	f.BoolVar(&o.NotFavorite, "not-favorite", false, "Only select items confirmed as not favorite")
	f.BoolVar(&o.Edited, "edited", false, "Only select edited items")
	f.BoolVar(&o.Live, "live", false, "Only select live photos")
	f.BoolVar(&o.HasRaw, "has-raw", false, "Only select items with a RAW component")
	f.BoolVar(&o.Screenshot, "screenshot", false, "Only select screenshots")

	f.StringArrayVar(&o.Keywords, "keyword", nil, "Match keyword (repeatable)")
	f.StringArrayVar(&o.Persons, "person", nil, "Match person (repeatable)")
	f.StringArrayVar(&o.Places, "place", nil, "Match place name substring (repeatable)")
	f.BoolVar(&o.NoPlace, "no-place", false, "Only select items with no place name")
	f.BoolVar(&o.Location, "location", false, "Only select items with GPS location coordinates")
	f.BoolVar(&o.NoLocation, "no-location", false, "Only select items without GPS location coordinates")
	f.StringArrayVar(&o.Labels, "label", nil, "Match label (repeatable)")
	f.StringArrayVar(&o.Titles, "title", nil, "Match title substring (repeatable)")
	f.StringArrayVar(&o.Descriptions, "description", nil, "Match description substring (repeatable)")

	f.StringVar(&o.MinSize, "min-size", "", "Minimum primary resource size (e.g. 500KB, 2MB)")
	f.StringVar(&o.MaxSize, "max-size", "", "Maximum primary resource size (e.g. 10MB)")
	f.BoolVar(&o.Duplicate, "duplicate", false, "Only select duplicate items by content digest")
	f.BoolVar(&o.Missing, "missing", false, "Only select items confirmed missing from source")

	f.BoolVar(&o.NewestFirst, "newest-first", false, "Sort newest capture time first (undated last)")
	f.IntVar(&o.Limit, "limit", 0, "Maximum number of items to return (0 = unlimited)")
	a.selectionFlags(cmd, o)
}

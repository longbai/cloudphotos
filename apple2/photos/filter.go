package photos

import (
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/filters"
)

type Filter struct {
	Advanced
	Search                                    bool
	Address                                   string
	Label, Place                              []string
	Edited, Live, HasLocation                 bool
	MinSize, MaxSize                          int64
	Title, Description                        string
	Members                                   map[string]bool
	Album, Keyword, Person, UUID              []string
	Filename, From, To                        string
	Favorite, Photos, Movies, Hidden, Missing bool
	Limit                                     int
}

func (o Filter) matches(a Asset) bool {
	if (o.From != "" || o.To != "") && a.Date.IsZero() {
		return false
	}
	day := a.Date.Format(time.DateOnly)
	return (!o.Edited || a.Edited) && (!o.HasLocation || a.Location != nil) &&
		(o.Members == nil || o.Members[strings.ToUpper(a.UUID)]) && a.Size >= o.MinSize && (o.MaxSize == 0 || a.Size <= o.MaxSize) &&
		strings.Contains(strings.ToLower(a.Title), strings.ToLower(o.Title)) &&
		strings.Contains(strings.ToLower(a.Description), strings.ToLower(o.Description)) && day >= o.From && (o.To == "" || day <= o.To) &&
		has([]string{a.UUID}, o.UUID) &&
		strings.Contains(strings.ToLower(a.Filename), strings.ToLower(o.Filename)) &&
		(o.Address == "" || has(a.Places, []string{o.Address})) && has(a.Labels, o.Label) && filters.MatchText(a.Places, o.Place, true, false) && has(a.Albums, o.Album) && has(a.Keywords, o.Keyword) && has(a.Persons, o.Person)
}

func has(labels, wants []string) bool { return filters.MatchText(labels, wants, false, false) }

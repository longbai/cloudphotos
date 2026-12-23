package photos

import (
	"strings"
	"time"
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
		(o.Address == "" || has(a.Places, []string{o.Address})) && has(a.Labels, o.Label) && hasPlace(a.Places, o.Place) && has(a.Albums, o.Album) && has(a.Keywords, o.Keyword) && has(a.Persons, o.Person)
}

func has(labels []string, wants []string) bool {
	if len(wants) == 0 {
		return true
	}
	for _, want := range wants {
		for _, s := range labels {
			if strings.EqualFold(s, want) {
				return true
			}
		}
	}
	return false
}

func hasPlace(names, filters []string) bool {
	for _, filter := range filters {
		term := strings.ToLower(filter)
		for _, name := range names {
			if strings.Contains(strings.ToLower(name), term) {
				return true
			}
		}
	}
	return len(filters) == 0
}

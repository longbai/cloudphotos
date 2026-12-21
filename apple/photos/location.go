package photos

import (
	"sort"
	"time"
)

// LocationMatch identifies the nearest geotagged neighbor of a photo.
type LocationMatch struct {
	UUID     string        `json:"uuid"`
	Source   string        `json:"source"`
	Location [2]float64    `json:"location"`
	Delta    time.Duration `json:"delta"`
}

// NearestLocations ignores records with unknown capture times. On ties it
// prefers the earlier neighbor and never replaces existing coordinates.
func NearestLocations(assets []Asset, window time.Duration) []LocationMatch {
	var known []Asset
	for _, a := range assets {
		if a.Location != nil && a.DateSource == "created" {
			known = append(known, a)
		}
	}
	sort.SliceStable(known, func(i, j int) bool { return known[i].Date.Before(known[j].Date) })
	var results []LocationMatch
	for _, a := range assets {
		if a.Location != nil || a.DateSource != "created" {
			continue
		}
		i := sort.Search(len(known), func(i int) bool { return !known[i].Date.Before(a.Date) })
		best := -1
		for _, k := range []int{i - 1, i} {
			if k < 0 || k >= len(known) {
				continue
			}
			d := a.Date.Sub(known[k].Date).Abs()
			if d <= window && (best < 0 || d < a.Date.Sub(known[best].Date).Abs()) {
				best = k
			}
		}
		if best >= 0 {
			b := known[best]
			results = append(results, LocationMatch{a.UUID, b.UUID, *b.Location, b.Date.Sub(a.Date)})
		}
	}
	return results
}

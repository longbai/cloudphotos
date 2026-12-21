package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/photos"
)

func report(cmd, root, path string, o options, out io.Writer) error {
	counts := map[string]int{}
	if cmd == "info" {
		for _, key := range []string{"total", "photos", "movies", "favorites", "hidden", "missing"} {
			counts[key] = 0
		}
	}
	enc := json.NewEncoder(out)
	w := csv.NewWriter(out)
	if o.csv {
		if err := w.Write([]string{"date", "uuid", "filename", "path", "title", "movie", "favorite", "hidden", "missing", "albums", "keywords", "persons", "width", "height", "description", "size", "edited", "live", "location", "edited_path", "live_path", "raw_path", "date_source", "labels", "places"}); err != nil {
			return err
		}
	}
	first := true
	if cmd == "query" && o.json {
		if _, err := fmt.Fprint(out, "["); err != nil {
			return err
		}
	}
	err := photos.Walk(root, path, o.Filter, func(a photos.Asset) error {
		switch cmd {
		case "info":
			counts["total"]++
			if a.Movie {
				counts["movies"]++
			} else {
				counts["photos"]++
			}
			if a.Favorite {
				counts["favorites"]++
			}
			if a.Hidden {
				counts["hidden"]++
			}
			if a.Missing {
				counts["missing"]++
			}
		case "labels":
			for _, label := range a.Labels {
				counts[label]++
			}
		case "places":
			for _, place := range a.Places {
				counts[place]++
			}
			if len(a.Places) == 0 && a.Location != nil {
				counts[coordinates(a)]++
			}
		case "query":
			if o.json {
				if !first {
					if _, err := fmt.Fprint(out, ","); err != nil {
						return err
					}
				}
				first = false
				return enc.Encode(a)
			}
			date := a.Date.Format(time.RFC3339)
			if o.csv {
				return w.Write([]string{date, a.UUID, a.Filename, a.Path, a.Title, fmt.Sprint(a.Movie), fmt.Sprint(a.Favorite), fmt.Sprint(a.Hidden), fmt.Sprint(a.Missing), strings.Join(a.Albums, "|"), strings.Join(a.Keywords, "|"), strings.Join(a.Persons, "|"), fmt.Sprint(a.Width), fmt.Sprint(a.Height), a.Description, fmt.Sprint(a.Size), fmt.Sprint(a.Edited), fmt.Sprint(a.Live), coordinates(a), a.EditedPath, a.LivePath, a.RawPath, a.DateSource, strings.Join(a.Labels, "|"), strings.Join(a.Places, "|")})
			}
			_, err := fmt.Fprintln(out, strings.Join([]string{date, a.UUID, a.Filename, a.Path}, "\t"))
			return err
		default:
			names := a.Albums
			if cmd == "persons" {
				names = a.Persons
			} else if cmd == "keywords" {
				names = a.Keywords
			}
			for _, s := range names {
				counts[s]++
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if cmd == "query" {
		if o.json {
			_, err = fmt.Fprintln(out, "]")
			return err
		}
		w.Flush()
		return w.Error()
	}
	return writeCounts(out, counts, o.json)
}
func coordinates(a photos.Asset) string {
	if a.Location == nil {
		return ""
	}
	return fmt.Sprintf("%.6f,%.6f", a.Location[0], a.Location[1])
}
func writeCounts(out io.Writer, counts map[string]int, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(counts)
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := fmt.Fprintf(out, "%s\t%d\n", k, counts[k]); err != nil {
			return err
		}
	}
	return nil
}

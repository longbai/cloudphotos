package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/photos"
)

func uuidArgs(ids []string) []string {
	var a []string
	for _, id := range ids {
		a = append(a, "--uuid", id)
	}
	return a
}

type edits struct {
	Function                          string
	AddedFromPhoto                    bool
	Native, Template, Push, Reset     bool
	Parse, Match                      string
	Library, Timezone, Undo, SaveUndo string
	Window                            time.Duration
	PullExif, CompareExif, FileTime   bool
}
type comparison struct{ UUID, Photos, EXIF string }

func (e edits) plan(r mac.Request, undo *[]mac.Request) ([]mac.Request, []comparison, error) {
	if e.Undo != "" {
		if len(r.IDs) > 0 || e.SaveUndo != "" {
			return nil, nil, errors.New("undo takes no other targets")
		}
		b, err := os.ReadFile(e.Undo)
		if err != nil {
			return nil, nil, err
		}
		var plan []mac.Request
		if err := json.Unmarshal(b, &plan); err != nil {
			return nil, nil, err
		}
		for _, item := range plan {
			if item.Action != "batch-edit" || len(item.IDs) != 1 || !uuidPattern.MatchString(item.IDs[0]) || item.Album != "" || len(item.Albums) > 0 || len(item.AlbumPaths)+len(item.Folders)+len(item.Files) > 0 || item.Shift != 0 || item.Added != "" || item.Zone != "" || item.ClearLocation && item.Location != nil || r.Database != "" && item.Database != r.Database {
				return nil, nil, errors.New("invalid undo entry")
			}
		}
		return plan, nil, nil
	}
	_, path, err := photos.Resolve(e.Library)
	if err != nil {
		return nil, nil, err
	}
	r.Database = path
	filter := photos.Filter{UUID: r.IDs, Hidden: true}
	if e.Window > 0 {
		filter = photos.Filter{}
	}
	assets, err := photos.Query(path, filter)
	if err != nil {
		return nil, nil, err
	}
	pending := map[string]bool{}
	for _, id := range r.IDs {
		pending[id] = true
	}
	var plan []mac.Request
	var comparisons []comparison
	if e.Window > 0 {
		if r.Location != nil {
			return nil, nil, errors.New("choose --window or --location")
		}
		for _, a := range assets {
			delete(pending, a.UUID)
		}
		for _, m := range photos.NearestLocations(assets, e.Window) {
			if len(r.IDs) > 0 && !containsID(r.IDs, m.UUID) {
				continue
			}
			plan = append(plan, mac.Request{Database: path, Action: r.Action, IDs: []string{m.UUID}, Location: &m.Location})
		}
	} else {
		zone := time.Local
		if e.Timezone != "" {
			zone, err = time.LoadLocation(e.Timezone)
			if err != nil {
				return nil, nil, err
			}
		}
		for _, a := range assets {
			delete(pending, a.UUID)
			item := r
			item.IDs = []string{a.UUID}
			if e.Template {
				render := func(v *string) (*string, error) {
					if v == nil {
						return nil, nil
					}
					s, err := exporter.RenderText(*v, a)
					return &s, err
				}
				if item.Title, err = render(r.Title); err != nil {
					return nil, nil, err
				}
				if item.Description, err = render(r.Description); err != nil {
					return nil, nil, err
				}
				if item.Album, err = exporter.RenderText(r.Album, a); err != nil {
					return nil, nil, err
				}
				if r.Keywords != nil {
					var words []string
					for _, k := range *r.Keywords {
						v, err := exporter.RenderText(k, a)
						if err != nil {
							return nil, nil, err
						}
						words = append(words, v)
					}
					item.Keywords = &words
				}
			}
			if e.SaveUndo != "" {

				before := mac.Request{Action: "batch-edit", IDs: item.IDs, Database: path}
				if item.Album != "" && !containsID(a.Albums, item.Album) {
					before.RemoveAlbum = item.Album
				}
				if r.Location != nil {
					before.Location = a.Location
					before.ClearLocation = a.Location == nil
				}
				if r.Date != "" {
					if a.DateSource != "created" {
						return nil, nil, errors.New("no previous date")
					}
					before.Date = a.Date.UTC().Format(time.RFC3339)
				}
				if r.Title != nil {
					before.Title = &a.Title
				}
				if r.Description != nil {
					before.Description = &a.Description
				}
				if r.Keywords != nil {
					if a.Keywords == nil {
						a.Keywords = []string{}
					}
					before.Keywords = &a.Keywords
				}
				if r.Favorite != nil {
					before.Favorite = &a.Favorite
				}
				*undo = append(*undo, before)
			} else if e.AddedFromPhoto {
				if a.DateSource != "created" {
					return nil, nil, fmt.Errorf("%s: missing capture date", a.UUID)
				}
				item.Added = a.Date.UTC().Format(time.RFC3339)
			} else if r.Action == "timewarp" && r.Added == "" {
				d := a.Date
				if e.Native {
					item.Zone = e.Timezone
				}
				switch {
				case e.Function != "":
					data, err := json.Marshal(a)
					if err != nil {
						return nil, nil, err
					}
					cmd := exec.Command(e.Function)
					cmd.Stdin = strings.NewReader(string(data))
					output, err := cmd.Output()
					if err != nil {
						return nil, nil, fmt.Errorf("date function %s: %w", a.UUID, err)
					}
					d, err = time.Parse(time.RFC3339, strings.TrimSpace(string(output)))
					if err != nil {
						return nil, nil, err
					}
				case e.Parse != "":
					stem := strings.TrimSuffix(a.Filename, filepath.Ext(a.Filename))
					if e.Timezone == "" {
						zone = a.Date.Location()
					}
					d, err = time.ParseInLocation(e.Parse, stem, zone)
					if err != nil {
						return nil, nil, err
					}
				case e.Match != "":
					t, err := time.Parse(time.TimeOnly, e.Match)
					if err != nil {
						return nil, nil, err
					}
					if e.Timezone == "" {
						zone = a.Date.Location()
					}
					d = time.Date(d.Year(), d.Month(), d.Day(), t.Hour(), t.Minute(), t.Second(), 0, zone)
				case e.FileTime:
					st, err := os.Stat(a.Path)
					if err != nil {
						return nil, nil, err
					}
					d = st.ModTime()
				case e.PullExif || e.CompareExif:
					if a.Missing {
						return nil, nil, fmt.Errorf("%s missing original", a.UUID)
					}
					data, err := exec.Command("exiftool", "-j", "-DateTimeOriginal", "-OffsetTimeOriginal", "-CreationDate", a.Path).Output()
					if err != nil {
						return nil, nil, err
					}
					z := zone
					if e.Timezone == "" {
						z = a.Date.Location()
					}
					d, err = exifDate(data, z, e.Timezone != "")
					if err != nil {
						return nil, nil, err
					}
					comparisons = append(comparisons, comparison{a.UUID, a.Date.Format(time.RFC3339), d.Format(time.RFC3339)})
				case e.Timezone != "":
					d = time.Date(d.Year(), d.Month(), d.Day(), d.Hour(), d.Minute(), d.Second(), 0, zone)
				}
				item.Date = d.UTC().Format(time.RFC3339)
			}
			plan = append(plan, item)
		}
	}
	for id := range pending {
		return nil, nil, fmt.Errorf("missing UUID %s", id)
	}
	return plan, comparisons, nil
}

func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if strings.EqualFold(v, id) {
			return true
		}
	}
	return false
}

func (e edits) execute(r mac.Request, dry bool, out io.Writer, apply func(mac.Request) ([]string, error)) error {
	var backup []mac.Request
	plan, comp, err := e.plan(r, &backup)
	if err != nil {
		return err
	}
	if e.CompareExif {
		return json.NewEncoder(out).Encode(comp)
	}
	if dry {
		return json.NewEncoder(out).Encode(plan)
	}
	if e.SaveUndo != "" {
		f, err := os.OpenFile(e.SaveUndo, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err := errors.Join(json.NewEncoder(f).Encode(backup), f.Close()); err != nil {
			return err
		}
	}
	for i, item := range plan {
		if _, err := apply(item); err != nil {
			problem := fmt.Errorf("%s: %w", item.IDs[0], err)
			if e.SaveUndo != "" {
				for j := i; j >= 0; j-- {
					if _, undoErr := apply(backup[j]); undoErr != nil {
						problem = errors.Join(problem, fmt.Errorf("rollback %s: %w", backup[j].IDs[0], undoErr))
					}
				}
			}
			return problem
		}
	}
	return json.NewEncoder(out).Encode(plan)
}

func exifDate(data []byte, zone *time.Location, override bool) (time.Time, error) {
	var rows []struct{ DateTimeOriginal, OffsetTimeOriginal, CreationDate string }
	if err := json.Unmarshal(data, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) != 1 {
		return time.Time{}, errors.New("expected one EXIF result")
	}
	row := rows[0]
	stamp := row.DateTimeOriginal
	if stamp == "" {
		stamp = row.CreationDate
	}
	const layout = "2006:01:02 15:04:05"
	if len(stamp) == len(layout) && row.OffsetTimeOriginal != "" {
		stamp += row.OffsetTimeOriginal
	}
	if t, err := time.Parse(layout+"Z07:00", stamp); err == nil {
		if !override {
			return t, nil
		}
		stamp = t.Format(layout)
	}
	return time.ParseInLocation(layout, stamp, zone)
}

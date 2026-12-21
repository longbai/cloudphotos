package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
)

// Edit contains only local overrides. Source scans and GPS probes never consume them.
type Edit struct {
	Title, Description                        *string
	Favorite                                  *bool
	Keywords, Persons, Labels, Places, Albums []string
	Taken, Offset                             *string
	Latitude, Longitude                       *float64
	Inferred                                  bool
}

func editVersion(a *model.Asset) string {
	r := a.Primary()
	if r == nil {
		return ""
	}
	if r.Version != "" {
		return a.SourceKey + "|" + r.Version
	}
	return a.SourceKey + "|" + r.SHA256
}

// LoadActive overlays matching local edits onto the published source snapshot.
func (c *Catalog) LoadActive() (*Snapshot, error) {
	return c.LoadAddress("")
}

// LoadAddress restricts all snapshot reads to the indexed address when supplied.
func (c *Catalog) LoadAddress(address string) (*Snapshot, error) {
	s, err := c.loadBase(address)
	if err != nil || s == nil {
		return s, err
	}
	s.Edits = map[string]Edit{}
	rows, err := c.DB.Query("SELECT asset_id,version,data FROM local_edits")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	local := map[string]*model.Album{}
	for rows.Next() {
		var id, version, raw string
		if err := rows.Scan(&id, &version, &raw); err != nil {
			return nil, err
		}
		i := sort.Search(len(s.Assets), func(i int) bool { return s.Assets[i].ID >= id })
		if i == len(s.Assets) || s.Assets[i].ID != id {
			continue
		}
		a := &s.Assets[i]
		if a.Missing || version != editVersion(a) {
			continue
		}
		var e Edit
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			return nil, err
		}
		s.Edits[id] = e
		if e.Title != nil {
			a.Title = e.Title
			s.Caps.Title = true
		}
		if e.Description != nil {
			a.Description = e.Description
			s.Caps.Description = true
		}
		if e.Favorite != nil {
			a.Favorite = e.Favorite
			s.Caps.Favorite = true
		}
		if e.Taken != nil {
			a.TakenLocal = *e.Taken
			s.Caps.CaptureTime = true
		}
		if e.Offset != nil {
			a.TakenOffset = *e.Offset
		}
		if e.Keywords != nil {
			a.Keywords = e.Keywords
			s.Caps.Keywords = true
		}
		if e.Persons != nil {
			a.Persons = e.Persons
			s.Caps.Persons = true
		}
		if e.Labels != nil {
			a.Labels = e.Labels
			s.Caps.Labels = true
		}
		if e.Places != nil {
			a.Places = e.Places
			s.Caps.Places = true
		}
		if e.Latitude != nil && e.Longitude != nil {
			a.Latitude, a.Longitude = e.Latitude, e.Longitude
			a.AddressZH, a.AddressEN, a.CountryZH, a.CountryEN = "", "", "", ""
			a.GPSPending = false
			a.InferredGPS = e.Inferred
			s.Caps.Location = true
		}
		for _, name := range e.Albums {
			al := local[name]
			if al == nil {
				al = &model.Album{ID: fmt.Sprintf("local:%x", sha256.Sum256([]byte(name))), Name: name}
				local[name] = al
			}
			al.Count++
			a.AlbumIDs = append(a.AlbumIDs, al.ID)
			a.AlbumNames = append(a.AlbumNames, name)
			s.Caps.Albums = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range s.Assets {
		a := &s.Assets[i]
		if s.Edits[a.ID].Places == nil {
			for _, v := range []string{a.AddressZH, a.AddressEN, a.CountryZH, a.CountryEN} {
				if v != "" && !slices.Contains(a.Places, v) {
					a.Places = append(a.Places, v)
				}
			}
		}
	}
	if address != "" {
		// A local GPS override supersedes the indexed source coordinates.
		s.Assets = slices.DeleteFunc(s.Assets, func(a model.Asset) bool {
			return s.Edits[a.ID].Latitude != nil
		})
	}
	for _, al := range local {
		s.Albums = append(s.Albums, *al)
	}
	if len(local) > 0 {
		sort.Slice(s.Albums, func(i, j int) bool {
			x, y := s.Albums[i], s.Albums[j]
			if x.Name == y.Name {
				return x.ID < y.ID
			}
			return x.Name < y.Name
		})
	}
	s.Scan.Caps = s.Caps
	return s, nil
}

// ApplyEdits commits the entire selection or none. A nil entry resets that asset.
func (c *Catalog) ApplyEdits(ctx context.Context, s *Snapshot, changes map[*model.Asset]*Edit) error {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active string
	if err = tx.QueryRow("SELECT value FROM meta WHERE key='active_scan'").Scan(&active); err != nil {
		return err
	}
	if active != strconv.FormatInt(s.Scan.ID, 10) {
		return fmt.Errorf("snapshot changed, retry the edit")
	}
	for a, e := range changes {
		if e == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM local_edits WHERE asset_id=?", a.ID)
		} else {
			data, encodeErr := json.Marshal(e)
			if encodeErr != nil {
				return encodeErr
			}
			_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO local_edits(asset_id,version,data) VALUES(?,?,?)", a.ID, editVersion(a), string(data))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

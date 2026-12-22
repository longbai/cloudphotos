package catalog

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/longbai/cloudphotos/huawei/internal/model"
)

// Snapshot is a fully loaded, immutable view of one published scan.
type Snapshot struct {
	Scan   ScanInfo
	Caps   model.Capabilities
	Albums []model.Album // with member counts (present assets only)
	Edits  map[string]Edit
	Assets []model.Asset // includes assets marked Missing
}

// AlbumByID returns the album with id, or nil.
func (s *Snapshot) AlbumByID(id string) *model.Album {
	for i := range s.Albums {
		if s.Albums[i].ID == id {
			return &s.Albums[i]
		}
	}
	return nil
}

func ptrBool(n sql.NullInt64) *bool {
	if !n.Valid {
		return nil
	}
	b := n.Int64 != 0
	return &b
}

func ptrStr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	s := n.String
	return &s
}

func list(n sql.NullString) []string {
	if !n.Valid {
		return nil
	}
	out := []string{}
	_ = json.Unmarshal([]byte(n.String), &out)
	return out
}

func ptrFloat(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// loadBase returns the source snapshot without local overrides.
func (c *Catalog) loadBase(address string) (*Snapshot, error) {
	act, err := c.Active()
	if err != nil || act == nil {
		return nil, err
	}
	snap := &Snapshot{Scan: *act, Caps: act.Caps}
	binding, err := c.Binding()
	if err != nil {
		return nil, err
	}
	cloud := binding != nil && binding.Kind == KindCloud
	huaweiCloud := cloud && len(binding.Paths) == 1 && !strings.HasPrefix(binding.Paths[0], "oppo-")
	if huaweiCloud {
		// Optional gallery fields vary by account and API version. Older snapshots
		// advertised them unconditionally, including when no data was supplied.
		snap.Caps = model.Capabilities{Albums: true, CaptureTime: true, Favorite: true, Digest: act.Caps.Digest, Range: act.Caps.Range, Quality: act.Caps.Quality}
	}
	id := act.ID

	var restrict, relation string
	args := []any{id}
	if address != "" {
		restrict = ` AND (a.latitude,a.longitude) IN (SELECT latitude,longitude FROM photo_addresses WHERE address_zh=?2 OR address_en=?2 OR country_zh=?2 OR country_en=?2)`
		relation = ` AND asset_id IN (SELECT id FROM assets a WHERE scan_id=?1` + restrict + ")"
		args = append(args, address)
	}
	rows, err := c.DB.Query(`SELECT id,name,type,taken_local,taken_offset,a.latitude,a.longitude,favorite,edited,live,screenshot,has_raw,
		title,description,keywords,persons,places,labels,missing,source_key,p.address_zh,p.address_en,p.country_zh,p.country_en FROM assets a LEFT JOIN photo_addresses p USING(latitude,longitude)
 WHERE scan_id=?1`+restrict+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for rows.Next() {
		var a model.Asset
		var tl, to, title, desc, kw, pe, pl, la sql.NullString
		var lat, lon sql.NullFloat64
		var fav, ed, live, ss, raw sql.NullInt64
		var missing int
		var names [4]sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &a.Type, &tl, &to, &lat, &lon, &fav, &ed, &live, &ss, &raw,
			&title, &desc, &kw, &pe, &pl, &la, &missing, &a.SourceKey, &names[0], &names[1], &names[2], &names[3]); err != nil {
			rows.Close()
			return nil, err
		}
		a.TakenLocal, a.TakenOffset = tl.String, to.String
		a.Latitude, a.Longitude = ptrFloat(lat), ptrFloat(lon)
		a.Favorite, a.Edited, a.Live, a.Screenshot, a.HasRaw = ptrBool(fav), ptrBool(ed), ptrBool(live), ptrBool(ss), ptrBool(raw)
		a.Title, a.Description = ptrStr(title), ptrStr(desc)
		a.Keywords, a.Persons, a.Places, a.Labels = list(kw), list(pe), list(pl), list(la)
		a.AddressZH, a.AddressEN, a.CountryZH, a.CountryEN = names[0].String, names[1].String, names[2].String, names[3].String
		if len(a.Places) > 0 || a.AddressZH != "" || a.AddressEN != "" {
			snap.Caps.Places = true
		}
		a.Missing = missing != 0
		if huaweiCloud && !a.Missing {
			cap := &snap.Caps
			cap.Edited = cap.Edited || a.Edited != nil
			cap.Live = cap.Live || a.Live != nil
			cap.Screenshot = cap.Screenshot || a.Screenshot != nil
			cap.HasRaw = cap.HasRaw || a.HasRaw != nil
			cap.Title = cap.Title || a.Title != nil
			cap.Description = cap.Description || a.Description != nil
			cap.Keywords = cap.Keywords || a.Keywords != nil
			cap.Persons = cap.Persons || a.Persons != nil
			cap.Places = cap.Places || a.Places != nil
			cap.Labels = cap.Labels || a.Labels != nil
			cap.Location = cap.Location || (a.Latitude != nil && a.Longitude != nil)
		}
		idx[a.ID] = len(snap.Assets)
		snap.Assets = append(snap.Assets, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = c.DB.Query(`SELECT asset_id, album_id FROM asset_albums WHERE scan_id=?1`+relation+` ORDER BY asset_id, album_id`, args...)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for rows.Next() {
		var aid, alid string
		if err := rows.Scan(&aid, &alid); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := idx[aid]; ok {
			snap.Assets[i].AlbumIDs = append(snap.Assets[i].AlbumIDs, alid)
			if !snap.Assets[i].Missing {
				counts[alid]++
			}
		}
	}
	rows.Close()

	rows, err = c.DB.Query(`SELECT asset_id,role,name,size,sha256,quality,version,source_key,locator FROM resources WHERE scan_id=?1`+relation, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var aid string
		var r model.Resource
		var size sql.NullInt64
		var sha, ver sql.NullString
		if err := rows.Scan(&aid, &r.Role, &r.Name, &size, &sha, &r.Quality, &ver, &r.SourceKey, &r.Locator); err != nil {
			rows.Close()
			return nil, err
		}
		r.Size = -1
		if size.Valid {
			r.Size = size.Int64
		}
		r.SHA256, r.Version = sha.String, ver.String
		if i, ok := idx[aid]; ok {
			snap.Assets[i].Resources = append(snap.Assets[i].Resources, r)
		}
	}
	rows.Close()
	var cached map[string]position
	if cloud {
		cached, err = c.positions()
		if err != nil {
			return nil, err
		}
	}
	for i := range snap.Assets {
		rs := snap.Assets[i].Resources
		sort.SliceStable(rs, func(a, b int) bool { return model.RoleOrder(rs[a].Role) < model.RoleOrder(rs[b].Role) })
		a := &snap.Assets[i]
		if cloud && !a.Missing && a.Primary() != nil {
			p, checked := cached[gpsKey(a)]
			a.EXIF = p.exif
			a.EXIFPending = a.Type == model.TypePhoto && !p.checkedEXIF
			a.GPSPending = !checked && (a.Latitude == nil || a.Longitude == nil)
			if checked {
				snap.Caps.Location = true
				snap.Caps.Places = true
				if a.Places == nil {
					a.Places = []string{}
				}
			}
		}
	}

	rows, err = c.DB.Query(`SELECT id, name FROM albums WHERE scan_id=? ORDER BY name, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var al model.Album
		if err := rows.Scan(&al.ID, &al.Name); err != nil {
			return nil, err
		}
		al.Count = counts[al.ID]
		snap.Albums = append(snap.Albums, al)
	}
	names := map[string]string{}
	for _, al := range snap.Albums {
		names[al.ID] = al.Name
	}
	for i := range snap.Assets {
		a := &snap.Assets[i]
		for _, id := range a.AlbumIDs {
			if name, ok := names[id]; ok {
				a.AlbumNames = append(a.AlbumNames, name)
			}
		}
	}
	snap.Scan.Caps = snap.Caps
	return snap, rows.Err()
}

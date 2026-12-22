package photos

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// legacyWalk reads the RKVersion/RKMaster schema used by iPhoto and Photos 1–4.
func legacyWalk(root string, tx *sql.Tx, o Filter, visit func(Asset) error) error {
	cols := map[string]bool{}
	rows, err := tx.Query(`SELECT lower(m.name),lower(p.name) FROM sqlite_master m,pragma_table_info(m.name) p WHERE m.type='table' AND m.name LIKE 'RK%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return err
		}
		cols[t+"."+c] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	col := func(names ...string) string {
		for _, n := range names {
			prefix := "rkversion"
			if n[0] == 'm' {
				prefix = "rkmaster"
			}
			if cols[prefix+n[1:]] {
				return n
			}
		}
		return "NULL"
	}
	join := "v.masteruuid=m.uuid"
	if !cols["rkversion.masteruuid"] {
		join = "v.masterid=m.modelid"
	}
	fields := []string{"v.uuid", "m.imagepath", col("m.originalfilename", "v.filename"), col("v.name"), col("v.extendeddescription"), col("v.imagedate", "m.imagedate"), col("m.createdate"), col("v.imagetimezoneoffsetseconds"), col("m.width", "v.processedwidth"), col("m.height", "v.processedheight"), col("m.filesize"), col("m.uti"), col("v.mainrating"), col("v.isfavorite", "v.isflagged"), col("v.ishidden"), col("v.isintrash", "m.isintrash"), col("v.hasadjustments"), col("v.latitude", "v.exiflatitude"), col("v.longitude", "v.exiflongitude"), col("m.type", "v.type"), col("v.subtype"), col("v.burstuuid")}
	for i, x := range fields {
		fallback := "0"
		switch i {
		case 0, 1, 2, 3, 4, 11, 19, 21:
			fallback = "''"
		case 5, 6:
			continue
		case 17, 18:
			fallback = "-180"
		}
		fields[i] = "coalesce(" + x + "," + fallback + ")"
	}
	album := "''"
	keyword := "''"
	if cols["rkcustomsortorder.objectuuid"] && cols["rkcustomsortorder.containeruuid"] && cols["rkalbum.name"] {
		album = `coalesce((SELECT group_concat(g.name,char(31)) FROM RKCustomSortOrder j JOIN RKAlbum g ON j.containerUuid=g.uuid WHERE j.objectUuid=v.uuid),'')`
	}
	if cols["rkkeywordforversion.keywordid"] && cols["rkkeywordforversion.versionid"] && cols["rkkeyword.name"] {
		keyword = `coalesce((SELECT group_concat(k.name,char(31)) FROM RKKeywordForVersion j JOIN RKKeyword k ON k.modelid=j.keywordid WHERE j.versionid=v.modelid),'')`
	}
	order := " ASC"
	if o.NewestFirst {
		order = " DESC"
	}
	assets, err := tx.Query("SELECT " + strings.Join(fields, ",") + "," + album + "," + keyword + " FROM RKVersion v JOIN RKMaster m ON " + join + " ORDER BY 6" + order + ",1")
	if err != nil {
		return fmt.Errorf("legacy Photos schema: %w", err)
	}
	defer assets.Close()
	lib, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer lib.Close()
	n := 0
	for assets.Next() {
		var a Asset
		var path, kind, albums, keywords string
		var created, added sql.NullFloat64
		var offset int
		var lat, lon float64
		if err := assets.Scan(&a.UUID, &path, &a.Filename, &a.Title, &a.Description, &created, &added, &offset, &a.Width, &a.Height, &a.Size, &a.UTI, &a.Rating, &a.Favorite, &a.Hidden, &a.Deleted, &a.Edited, &lat, &lon, &kind, &a.Subtype, &a.Burst, &albums, &keywords); err != nil {
			return err
		}
		if a.UUID == "" || a.Hidden && !o.Hidden || a.Deleted && !o.Deleted && !o.DeletedOnly || !a.Deleted && o.DeletedOnly {
			continue
		}
		a.Movie = strings.EqualFold(filepath.Ext(path), ".mov") || strings.EqualFold(filepath.Ext(path), ".mp4") || kind == "VIDT" || kind == "1" || strings.Contains(a.UTI, "movie") || strings.Contains(a.UTI, "video")
		a.Live = a.Subtype == 2 && !a.Movie
		a.Panorama = a.Subtype == 1 && !a.Movie
		a.Portrait = a.Subtype == 9
		if o.Photos && a.Movie || o.Movies && !a.Movie || o.Favorite && !a.Favorite || o.Live && !a.Live {
			continue
		}
		if albums != "" {
			a.Albums = strings.Split(albums, "\x1f")
		}
		if keywords != "" {
			a.Keywords = strings.Split(keywords, "\x1f")
		}
		a.Date, a.DateSource = assetDate(created, added, offset)
		a.Added, _ = assetDate(added, sql.NullFloat64{}, offset)
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			a.Location = &[2]float64{lat, lon}
		}
		if a.Filename == "" {
			a.Filename = filepath.Base(path)
		}
		a.Missing = true
		if filepath.IsLocal(path) && !strings.HasPrefix(path, "/") {
			for _, p := range []string{filepath.Join("Masters", path), filepath.Join("Originals", path), path} {
				if st, e := lib.Stat(p); e == nil && st.Mode().IsRegular() {
					a.Path = filepath.Join(root, p)
					a.Missing = false
					break
				}
			}
		} else {
			a.Reference = true
		}
		if o.Missing && !a.Missing || !o.matches(a) || !o.extraMatches(a) {
			continue
		}
		if err := visit(a); err != nil {
			return err
		}
		n++
		if n == o.Limit {
			break
		}
	}
	return assets.Err()
}

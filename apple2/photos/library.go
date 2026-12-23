// Package photos queries Apple Photos and legacy RK databases in read-only mode.
package photos

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Asset is a media item and its available local resources.
type Asset struct {
	PreviewPath string `json:"preview_path,omitempty"`
	AAEPath     string `json:"aae_path,omitempty"`
	Details
	FolderAlbums   []string `json:"folder_albums"`
	EditedLivePath string   `json:"edited_live_path,omitempty"`
	Terms
	DateSource  string      `json:"date_source"`
	Description string      `json:"description"`
	Size        int64       `json:"size"`
	Edited      bool        `json:"edited"`
	Live        bool        `json:"live"`
	Location    *[2]float64 `json:"location,omitempty"`
	EditedPath  string      `json:"edited_path,omitempty"`
	LivePath    string      `json:"live_path,omitempty"`
	RawPath     string      `json:"raw_path,omitempty"`
	Resource    string      `json:"resource,omitempty"`
	UUID        string      `json:"uuid"`
	Filename    string      `json:"filename"`
	Title       string      `json:"title"`
	Date        time.Time   `json:"date"`
	Width       int         `json:"width"`
	Height      int         `json:"height"`
	Movie       bool        `json:"movie"`
	Favorite    bool        `json:"favorite"`
	Hidden      bool        `json:"hidden"`
	Albums      []string    `json:"albums"`
	Keywords    []string    `json:"keywords"`
	Persons     []string    `json:"persons"`
	Path        string      `json:"path"`
	Missing     bool        `json:"missing"`
}

// Resolve returns the library root and database path for a bundle or SQLite file.
func Resolve(path string) (string, string, error) {
	if path == "" {
		matches, err := Libraries()
		if err != nil {
			return "", "", err
		}
		if len(matches) != 1 {
			return "", "", fmt.Errorf("found %d libraries in ~/Pictures, specify --library", len(matches))
		}
		path = matches[0]
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	if st.IsDir() {
		dir := path
		path = filepath.Join(dir, "database", "Photos.sqlite")
		for _, name := range []string{"database/Photos.sqlite", "database/Library.apdb", "Database/apdb/Library.apdb", "database/apdb/Library.apdb"} {
			candidate := filepath.Join(dir, name)
			if _, e := os.Stat(candidate); e == nil {
				path = candidate
				break
			} else if !os.IsNotExist(e) {
				return "", "", e
			}
		}
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", err
	}
	root := filepath.Dir(path)
	if filepath.Base(root) == "apdb" {
		root = filepath.Dir(root)
	}
	if filepath.Base(root) == "database" || filepath.Base(root) == "Database" {
		root = filepath.Dir(root)
	}
	return root, path, nil
}

// Core Data renumbers both the join tables and their columns across releases.
func relation(tx *sql.Tx, suffix, left, right, query string) (string, error) {
	rows, err := tx.Query(`SELECT m.name,p.name FROM sqlite_master m, pragma_table_info(m.name) p
 WHERE m.type='table' AND m.name GLOB ?`, "Z_[0-9]*"+suffix)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	pattern := regexp.MustCompile(`^Z_[0-9]+([A-Z]+)$`)
	var table, a, b string
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return "", err
		}
		if m := pattern.FindStringSubmatch(t); m == nil || m[1] != suffix {
			continue
		}
		if t != table {
			table, a, b = t, "", ""
		}
		if m := pattern.FindStringSubmatch(c); m != nil {
			switch m[1] {
			case left:
				a = c
			case right:
				b = c
			}
		}
		if a != "" && b != "" {
			return fmt.Sprintf(query, table, b, a), nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("unsupported Photos schema: missing %s relation", suffix)
}

func assetSQL(tx *sql.Tx, o Filter) (string, error) {
	albums, err := relation(tx, "ASSETS", "ASSETS", "ALBUMS", `SELECT DISTINCT g.ZTITLE AS label FROM %s j JOIN ZGENERICALBUM g ON g.Z_PK=j.%s WHERE j.%s=a.Z_PK AND g.ZKIND=2 AND coalesce(g.ZTRASHEDSTATE,0)=0`)
	if err != nil {
		return "", err
	}
	folders, err := relation(tx, "ASSETS", "ASSETS", "ALBUMS", `SELECT DISTINCT g.path AS label FROM %s j JOIN albumPaths g ON g.id=j.%s WHERE j.%s=a.Z_PK AND g.kind=2`)
	if err != nil {
		return "", err
	}
	keywords, err := relation(tx, "KEYWORDS", "ASSETATTRIBUTES", "KEYWORDS", `SELECT DISTINCT k.ZTITLE AS label FROM %s j JOIN ZKEYWORD k ON k.Z_PK=j.%s WHERE j.%s=d.Z_PK`)
	if err != nil {
		return "", err
	}
	var modernFaces, modernAssets bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('ZDETECTEDFACE') WHERE name='ZASSETFORFACE'), EXISTS(SELECT 1 FROM sqlite_master WHERE name='ZASSET')`).Scan(&modernFaces, &modernAssets); err != nil {
		return "", err
	}
	table := "ZGENERICASSET"
	if modernAssets {
		table = "ZASSET"
	}
	face, person := "ZASSET", "ZPERSON"
	if modernFaces {
		face, person = "ZASSETFORFACE", "ZPERSONFORFACE"
	}
	persons := `SELECT DISTINCT coalesce(nullif(p.ZFULLNAME,''),p.ZDISPLAYNAME) AS label FROM ZDETECTEDFACE f JOIN ZPERSON p ON p.Z_PK=f.` + person + ` WHERE f.` + face + `=a.Z_PK`
	labels := func(q string) string {
		return "(SELECT json_group_array(label) FROM (" + q + " ORDER BY label) WHERE label<>'')"
	}
	var newAdjust bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name='ZADJUSTMENTSSTATE')", table).Scan(&newAdjust); err != nil {
		return "", err
	}
	adjustment := "a.ZHASADJUSTMENTS"
	if newAdjust {
		adjustment = "a.ZADJUSTMENTSSTATE"
	}
	details, err := detailSQL(tx, table, face, person)
	if err != nil {
		return "", err
	}
	q := `WITH RECURSIVE albumPaths(id,kind,path,depth) AS (
 SELECT g.Z_PK,g.ZKIND,replace(g.ZTITLE,'/','_'),0 FROM ZGENERICALBUM g
 WHERE g.ZKIND IN (2,4000) AND coalesce(g.ZTRASHEDSTATE,0)=0
 AND NOT EXISTS(SELECT 1 FROM ZGENERICALBUM f WHERE f.Z_PK=g.ZPARENTFOLDER AND f.ZKIND=4000)
 UNION ALL
 SELECT g.Z_PK,g.ZKIND,p.path||'/'||replace(g.ZTITLE,'/','_'),p.depth+1
 FROM ZGENERICALBUM g JOIN albumPaths p ON g.ZPARENTFOLDER=p.id
 WHERE p.depth<64 AND g.ZKIND IN (2,4000) AND coalesce(g.ZTRASHEDSTATE,0)=0
 )
 SELECT a.ZUUID,coalesce(a.ZDIRECTORY,''),coalesce(a.ZFILENAME,''),
 coalesce(nullif(d.ZORIGINALFILENAME,''),a.ZFILENAME,''),coalesce(d.ZTITLE,''),
 a.ZDATECREATED,a.ZADDEDDATE,coalesce(d.ZTIMEZONEOFFSET,0),
 coalesce(a.ZWIDTH,0),coalesce(a.ZHEIGHT,0),a.ZKIND=1,
 coalesce((SELECT ZLONGDESCRIPTION FROM ZASSETDESCRIPTION WHERE Z_PK=d.ZASSETDESCRIPTION),''),
 coalesce(d.ZORIGINALFILESIZE,0), coalesce(` + adjustment + `,0)!=0,
 coalesce(a.ZPLAYBACKSTYLE,0)=3 OR (a.ZKIND=0 AND coalesce(a.ZKINDSUBTYPE,0)=2),
 coalesce(a.ZLATITUDE,-180),coalesce(a.ZLONGITUDE,-180),
 coalesce(a.ZFAVORITE,0)!=0,coalesce(a.ZHIDDEN,0)!=0,` +
		labels(albums) + "," + labels(folders) + "," + labels(keywords) + "," + labels(persons) + "," + details +
		` FROM ` + table + ` a LEFT JOIN ZADDITIONALASSETATTRIBUTES d ON d.Z_PK=a.ZADDITIONALATTRIBUTES
 WHERE a.ZUUID IS NOT NULL`
	if len(o.UUID) > 0 {
		// Bind one JSON array so large selections do not exhaust SQLite variables.
		q += " AND a.ZUUID COLLATE NOCASE IN (SELECT value FROM json_each(?))"
	}
	if o.DeletedOnly {
		q += " AND a.ZTRASHEDSTATE!=0"
	} else if !o.Deleted {
		q += " AND coalesce(a.ZTRASHEDSTATE,0)=0"
	}
	if !o.Hidden {
		q += " AND coalesce(a.ZHIDDEN,0)=0"
	}
	if o.Favorite {
		q += " AND a.ZFAVORITE=1"
	}
	if o.Photos {
		q += " AND a.ZKIND=0"
	}
	if o.Movies {
		q += " AND a.ZKIND=1"
	}
	if o.NewestFirst {
		return q + " ORDER BY a.ZDATECREATED DESC,a.Z_PK DESC", nil
	}
	return q + " ORDER BY a.ZDATECREATED,a.Z_PK", nil
}

func walk(root, path string, o Filter, visit func(Asset) error) error {
	var terms searchIndex
	if o.Search || o.Address != "" || len(o.Label) > 0 || len(o.Place) > 0 {
		var err error
		terms, err = readSearch(path)
		if err != nil {
			return err
		}
	}
	db, err := openDatabase(path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var legacy bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='RKVersion')").Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		return legacyWalk(root, tx, o, visit)
	}
	query, err := assetSQL(tx, o)
	if err != nil {
		return err
	}
	var args []any
	if len(o.UUID) > 0 {
		ids, err := json.Marshal(o.UUID)
		if err != nil {
			return err
		}
		args = append(args, string(ids))
		// UUIDs use ASCII. SQLite already applied the case-insensitive filter.
		o.UUID = nil
	}
	rows, err := tx.Query(query, args...)
	if err != nil {
		return fmt.Errorf("reading Photos schema: %w", err)
	}
	defer rows.Close()
	originals := filepath.Join(root, "originals")
	files, err := os.OpenRoot(originals)
	if err == nil {
		defer files.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	lib, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer lib.Close()
	idx := resourceIndex{lib, map[string]map[string]string{}}
	n := 0
	for rows.Next() {
		var a Asset
		var details string
		var dir, file, albums, folders, keywords, persons string
		var created, added sql.NullFloat64
		var lat, lon float64
		var offset int
		if err := rows.Scan(&a.UUID, &dir, &file, &a.Filename, &a.Title, &created, &added, &offset, &a.Width, &a.Height, &a.Movie, &a.Description, &a.Size, &a.Edited, &a.Live, &lat, &lon, &a.Favorite, &a.Hidden, &albums, &folders, &keywords, &persons, &details); err != nil {
			return err
		}
		for _, v := range []struct {
			raw string
			dst *[]string
		}{{albums, &a.Albums}, {folders, &a.FolderAlbums}, {keywords, &a.Keywords}, {persons, &a.Persons}} {
			if err := json.Unmarshal([]byte(v.raw), v.dst); err != nil {
				return err
			}
		}
		if err := json.Unmarshal([]byte(details), &a.Details); err != nil {
			return err
		}
		a.Added, _ = assetDate(added, sql.NullFloat64{}, offset)
		a.Reference = a.Reference || filepath.IsAbs(dir) || len(dir) > 0 && dir[0] == '/'
		a.Date, a.DateSource = assetDate(created, added, offset)
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			a.Location = &[2]float64{lat, lon}
		}
		a.Terms = terms[strings.ToUpper(a.UUID)]
		if !o.matches(a) {
			continue
		}
		a.Missing = true
		if filepath.IsLocal(dir) && filepath.IsLocal(file) && filepath.Base(file) == file {
			rel := filepath.Join(dir, file)
			a.Path = filepath.Join(originals, rel)
			if files != nil {
				st, err := files.Stat(rel)
				if err != nil && !os.IsNotExist(err) {
					return err
				}
				a.Missing = err != nil || !st.Mode().IsRegular()
			}
		}
		if err := idx.find(&a); err != nil {
			return err
		}
		if o.Live && !a.Live || o.Missing && !a.Missing || !o.extraMatches(a) {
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
	return rows.Err()
}

func Libraries() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "Pictures")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	matches := []string{}
	for _, e := range entries {
		if e.IsDir() && (filepath.Ext(e.Name()) == ".photoslibrary" || filepath.Ext(e.Name()) == ".photolibrary") {
			matches = append(matches, filepath.Join(dir, e.Name()))
		}
	}
	return matches, nil
}

// Photos stores seconds since 2001 UTC. Some libraries contain dates outside
// the range of RFC3339, so prefer the import date in that case.
func assetDate(created, added sql.NullFloat64, offset int) (time.Time, string) {
	if offset <= -86400 || offset >= 86400 {
		offset = 0
	}
	for _, v := range []struct {
		seconds sql.NullFloat64
		source  string
	}{{created, "created"}, {added, "added"}} {
		s := v.seconds.Float64
		if !v.seconds.Valid || s < -64000000000 || s > 253000000000 {
			continue
		}
		t := time.Unix(978307200+int64(s), int64((s-float64(int64(s)))*1e9)).Round(time.Microsecond).In(time.FixedZone("", offset))
		if t.Year() > 0 && t.Year() <= 9999 {
			return t, v.source
		}
	}
	return time.Time{}, "unknown"
}

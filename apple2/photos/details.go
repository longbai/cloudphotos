package photos

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Face describes a detected face in normalized image coordinates.
type Face struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Size float64 `json:"size"`
}

// Details contains metadata available in newer Photos schemas.
type Details struct {
	InCloud      bool `json:"in_cloud"`
	SharedMoment bool `json:"shared_moment,omitempty"`
	Syndicated   bool `json:"syndicated,omitempty"`

	Orientation   int            `json:"orientation,omitempty"`
	Added         time.Time      `json:"added"`
	Deleted       bool           `json:"deleted"`
	UTI           string         `json:"uti,omitempty"`
	Burst         string         `json:"burst_uuid,omitempty"`
	Subtype       int            `json:"subtype"`
	Rating        int            `json:"rating"`
	Duration      float64        `json:"duration,omitempty"`
	Score         float64        `json:"score,omitempty"`
	CloudID       string         `json:"cloud_id,omitempty"`
	Shared        bool           `json:"shared,omitempty"`
	SharedLibrary bool           `json:"shared_library,omitempty"`
	Reference     bool           `json:"reference,omitempty"`
	Spatial       bool           `json:"spatial,omitempty"`
	Portrait      bool           `json:"portrait,omitempty"`
	Selfie        bool           `json:"selfie,omitempty"`
	HDR           bool           `json:"hdr,omitempty"`
	Panorama      bool           `json:"panorama,omitempty"`
	Screenshot    bool           `json:"screenshot,omitempty"`
	Timezone      string         `json:"timezone,omitempty"`
	Faces         []Face         `json:"faces,omitempty"`
	Comments      []string       `json:"comments,omitempty"`
	Likes         int            `json:"likes,omitempty"`
	Exif          map[string]any `json:"exif,omitempty"`
}

func detailSQL(tx *sql.Tx, table, face, person string) (string, error) {
	cols := map[string]bool{}
	rows, err := tx.Query(`SELECT m.name,p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type='table' AND m.name IN (?, 'ZADDITIONALASSETATTRIBUTES','ZEXTENDEDATTRIBUTES','ZDETECTEDFACE','ZCLOUDMASTER','ZCLOUDSHAREDCOMMENT')`, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return "", err
		}
		cols[t+"."+c] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// Only constant identifiers can enter SQL. Optional columns default to NULL.
	col := func(names ...string) string {
		for _, name := range names {
			t := map[byte]string{'a': table, 'd': "ZADDITIONALASSETATTRIBUTES", 'x': "ZEXTENDEDATTRIBUTES"}[name[0]]
			if cols[t+name[1:]] {
				return name
			}
		}
		return "NULL"
	}
	props := []string{}
	add := func(name, expr string) { props = append(props, "'"+name+"',"+expr) }
	flag := func(name, expr string) { add(name, "json(CASE WHEN "+expr+" THEN 'true' ELSE 'false' END)") }
	flag("deleted", "a.ZTRASHEDSTATE!=0")
	add("orientation", col("a.ZORIENTATION"))
	add("uti", col("a.ZUNIFORMTYPEIDENTIFIER"))
	add("burst_uuid", col("a.ZAVALANCHEUUID"))
	add("rating", col("a.ZRATING"))
	add("duration", col("a.ZDURATION"))
	add("score", col("a.ZOVERALLAESTHETICSCORE", "a.ZCURATIONSCORE"))
	add("subtype", "a.ZKINDSUBTYPE")
	add("timezone", col("d.ZTIMEZONENAME"))
	add("cloud_id", col("a.ZCLOUDASSETGUID"))
	if cols["ZCLOUDMASTER.ZCLOUDLOCALSTATE"] && cols[table+".ZMASTER"] {
		flag("in_cloud", "(SELECT ZCLOUDLOCALSTATE FROM ZCLOUDMASTER WHERE Z_PK=a.ZMASTER)=3")
	}
	flag("shared_moment", col("a.ZMOMENTSHARE")+" IS NOT NULL")
	flag("syndicated", col("a.ZSYNDICATIONSTATE")+">0")
	flag("shared", col("a.ZCLOUDBATCHPUBLISHDATE")+" IS NOT NULL")
	flag("shared_library", col("a.ZLIBRARYSCOPE")+" IS NOT NULL")
	flag("reference", col("a.ZSAVEDASSETTYPE")+"=10")
	flag("spatial", col("a.ZSPATIALTYPE")+">0")
	flag("portrait", col("a.ZDEPTHTYPE", "a.ZDEPTHSTATE")+"!=0")
	flag("selfie", col("d.ZCAMERACAPTUREDEVICE", "a.ZDERIVEDCAMERACAPTUREDEVICE")+"=1")
	flag("hdr", col("a.ZCUSTOMRENDEREDVALUE")+"=3 OR "+col("a.ZHDRTYPE")+">0")
	flag("panorama", "a.ZKINDSUBTYPE=1 OR "+col("a.ZCUSTOMRENDEREDVALUE")+"=6")
	flag("screenshot", "a.ZKINDSUBTYPE=10 OR "+col("a.ZISDETECTEDSCREENSHOT")+"=1")
	if cols["ZDETECTEDFACE.ZCENTERX"] && cols["ZDETECTEDFACE.ZCENTERY"] && cols["ZDETECTEDFACE.ZSIZE"] {
		add("faces", fmt.Sprintf(`json((SELECT json_group_array(json_object('x',f.ZCENTERX,'y',f.ZCENTERY,'size',f.ZSIZE,'name',coalesce(nullif(p.ZFULLNAME,''),p.ZDISPLAYNAME))) FROM ZDETECTEDFACE f LEFT JOIN ZPERSON p ON f.%s=p.Z_PK WHERE f.%s=a.Z_PK))`, person, face))
	}
	if cols["ZCLOUDSHAREDCOMMENT.ZCOMMENTEDASSET"] && cols["ZCLOUDSHAREDCOMMENT.ZCOMMENTTEXT"] {
		add("comments", `json((SELECT json_group_array(ZCOMMENTTEXT) FROM ZCLOUDSHAREDCOMMENT WHERE ZCOMMENTEDASSET=a.Z_PK AND ZCOMMENTTEXT IS NOT NULL))`)
	}
	if cols["ZCLOUDSHAREDCOMMENT.ZLIKEDASSET"] {
		add("likes", "(SELECT count(*) FROM ZCLOUDSHAREDCOMMENT WHERE ZLIKEDASSET=a.Z_PK)")
	}
	if cols["ZEXTENDEDATTRIBUTES.ZASSET"] {
		tags := []string{}
		for _, item := range []string{"Make:CAMERAMAKE", "Model:CAMERAMODEL", "LensModel:LENSMODEL", "ISO:ISO", "FNumber:APERTURE", "ExposureTime:SHUTTERSPEED", "FocalLength:FOCALLENGTH", "Flash:FLASHFIRED", "WhiteBalance:WHITEBALANCE", "MeteringMode:METERINGMODE", "FPS:FPS", "Codec:CODEC", "BitRate:BITRATE", "ExposureBias:EXPOSUREBIAS", "FocalLengthIn35mmFormat:FOCALLENGTHIN35MM"} {
			k, v, _ := strings.Cut(item, ":")
			if cols["ZEXTENDEDATTRIBUTES.Z"+v] {
				tags = append(tags, "'"+k+"',x.Z"+v)
			}
		}
		add("exif", "json((SELECT json_object("+strings.Join(tags, ",")+") FROM ZEXTENDEDATTRIBUTES x WHERE x.ZASSET=a.Z_PK LIMIT 1))")
	}
	return "json_object(" + strings.Join(props, ",") + ")", nil
}

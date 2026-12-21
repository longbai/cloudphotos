package gps2city

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// ImportGeoNames merges populated places from a GeoNames ZIP.
// GeoNames dumps use unquoted tab-separated records. Only populated places
// have a useful city-level interpretation for nearby photos.
func ImportGeoNames(db, file string) (int, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	var data *zip.File
	for _, f := range z.File {
		if strings.EqualFold(path.Ext(f.Name), ".txt") && !strings.EqualFold(path.Base(f.Name), "readme.txt") {
			if data != nil {
				return 0, fmt.Errorf("expected one GeoNames .txt file")
			}
			data = f
		}
	}
	if data == nil {
		return 0, fmt.Errorf("missing GeoNames .txt file")
	}
	r, err := data.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 2<<20)
	return importPoints(db, func() (Place, []string, error) {
		for sc.Scan() {
			v := strings.Split(sc.Text(), "\t")
			if len(v) != 19 {
				return Place{}, nil, fmt.Errorf("expected 19 GeoNames columns")
			}
			if v[6] != "P" || v[7] == "PPLH" || v[7] == "PPLQ" || v[7] == "PPLX" {
				continue
			}
			lat, e1 := strconv.ParseFloat(v[4], 64)
			lon, e2 := strconv.ParseFloat(v[5], 64)
			if e1 != nil || e2 != nil || !valid(lat, lon) {
				return Place{}, nil, fmt.Errorf("invalid GeoNames coordinates")
			}
			aliases := strings.Split(v[3], ",")
			p := Place{Country: v[8], EN: v[2], Lat: lat, Lon: lon, Radius: 25000}
			if p.EN == "" {
				p.EN = v[1]
			}
			// The compact dump has no language tags. Keep all aliases for lookup.
			for _, alias := range aliases {
				if alias != "" && strings.IndexFunc(alias, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) < 0 {
					p.ZH = alias
					break
				}
			}
			return p, append(aliases, v[1]), nil
		}
		if err := sc.Err(); err != nil {
			return Place{}, nil, err
		}
		return Place{}, nil, io.EOF
	})
}

// Countries returns the country in simplified Chinese and English.
func (p Place) Countries() (string, string) {
	r, err := language.ParseRegion(p.Country)
	if err != nil || !r.IsCountry() {
		return "", ""
	}
	return display.SimplifiedChinese.Regions().Name(r), display.English.Regions().Name(r)
}

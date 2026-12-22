# gps2city

A shared offline reverse-geocoding Go package backed by SQLite. Given WGS84 latitude and longitude, `gps2city` resolves nearby cities, countries, Chinese administrative districts, or custom places—and looks up coordinates by place name or alias—without sending photos, GPS coordinates, or account data to external services.

## Go API Usage

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/longbai/cloudphotos/gps2city"
)

func main() {
    path, err := gps2city.DefaultPath()
    if err != nil {
        log.Fatal(err)
    }
    // Pass a local GeoNames ZIP or UTF-8 CSV as the third argument when offline.
    if _, err = gps2city.Initialize(context.Background(), path, ""); err != nil {
        log.Fatal(err)
    }
    book, err := gps2city.Open(path)
    if err != nil {
        log.Fatal(err)
    }
    defer book.Close()
    p, err := book.Reverse(13.75398, 100.50144)
    if err != nil {
        log.Fatal(err)
    }
    if p != nil {
        zh, en := p.Countries()
        fmt.Println(zh, p.ZH, en, p.EN)
    }
    matches, err := book.Lookup("Kuala Lumpur")
    if err != nil {
        log.Fatal(err)
    }
    for _, m := range matches {
        fmt.Println(m.Country, m.Lat, m.Lon)
    }
}
```

- `DefaultPath` always returns `~/.cloudphotos/addresses.sqlite`.
- `Initialize` reuses an existing database; when creating one, it imports the caller-supplied file first, otherwise `~/.cloudphotos/cache/cities15000.zip` (or `cities15000.zip` next to `db`), downloading and caching GeoNames `cities15000.zip` only if absent.
- `ImportFile` merges a GeoNames ZIP or UTF-8 CSV atomically (`ImportCSV` accepts any `io.Reader`), deduplicating by `(country, name_zh, name_en, latitude, longitude)` and rolling back completely on invalid rows.
- Open one `Book` per scan or lookup batch and close it afterward. Callers may cache `Book.Revision` to invalidate derived per-catalog address tables when new places are imported.
- `Reverse` uses a 3D Cartesian R-tree and great-circle distance (`nil, nil` when outside match radii). `Lookup` matches names and aliases case-insensitively. `DistanceKM` computes great-circle distance in kilometers. `Address` resolves Chinese provincial/prefectural/county polygon boundaries offline.
- GeoNames populated places use a 25 km match radius by default and select the nearest populated center (border areas, suburbs, mountains, and islands are approximate; street-level geocoding is out of scope). Because compact GeoNames dumps omit language tags, `ZH` picks the first pure-Han alias when available and `EN` uses the ASCII name; import custom CSVs when exact bilingual labels are needed.

## CSV Format

UTF-8 CSV with `latitude` and `longitude` columns and at least one of `name_zh` or `name_en`. Optional `country` (ISO-3166 alpha-2), `|`-separated `aliases`, and `radius_m` (default `500`, range `(0, 100000]`):

```csv
country,name_zh,name_en,latitude,longitude,aliases,radius_m
TH,,Bangkok,13.75398,100.50144,Krung Thep,25000
MY,,Kuala Lumpur,3.1412,101.68653,KL,25000
```

## Data Sources

- [GeoNames](https://www.geonames.org/) [dump archives](https://download.geonames.org/export/dump/) licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Country archives such as `TH.zip` or `MY.zip` can be imported to add smaller towns.
- Embedded Chinese district polygons (`districts.gz`) are simplified from [AreaCity](https://github.com/xiangyuecn/AreaCity-JsSpider-StatsGov/releases/tag/2025.251231.260403) `ok_geo.csv` under the [MIT License](LICENSE-AreaCity). Rebuild with `python3 generate.py /path/to/ok_geo.csv`. Coordinates are projected to approximate GCJ-02 solely during polygon hit-testing while original WGS84 coordinates remain untouched in SQLite.

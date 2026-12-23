# cloudphotos apple2

A Go CLI inspired by [OSXPhotos](https://github.com/RhetTbull/osxphotos) for querying Apple Photos libraries, organizing and exporting media by metadata, comparing libraries, and verifying backups.

## Quick Start

Requires Go 1.27.5 or newer and shares the root `go.mod`. Build from the repository root and add the binary directory to `PATH`:

```sh
CGO_ENABLED=0 go build -o cloudphotos ./cmd/cloudphotos
export PATH="$PWD:$PATH"
cloudphotos apple2 version
cloudphotos apple2 list
cloudphotos apple2 info
cloudphotos apple2 query --favorite --limit 5 --json
cloudphotos apple2 export ~/Desktop/PhotosBackup --export-by-date --dry-run
cloudphotos apple2 help export
```

By default, `cloudphotos apple2` selects the sole `.photoslibrary` bundle under `~/Pictures`. When multiple libraries exist, pass `-l` or `--library` with the `.photoslibrary` directory or `database/Photos.sqlite`. SQLite connections are strictly read-only (auxiliary WAL/SHM files may be opened by SQLite). Ensure the database and WAL files are copied consistently when snapshotting an active library. On macOS, `operation not permitted` indicates that the host terminal needs **Full Disk Access** (and **Photos** access for PhotoKit) under **System Settings -> Privacy & Security** (quit and reopen a new terminal window after granting access), or pass a readable standalone library copy.

**Strictly Read-Only**: `cloudphotos apple2` only reads Apple Photos and iCloud Photos. It never imports, deletes, edits, or writes back to the source library. Exports, snapshots, saved configs, and verification manifests are written only to user-specified local paths.

## Platforms and Dependencies

SQLite uses pure-Go `modernc.org/sqlite` and builds with `CGO_ENABLED=0` without external SQLite, Python, or C toolchains. Run `scripts/build.sh` to build cloudphotos for macOS, Linux, and Windows (`amd64` and `arm64`). Only the macOS builds include `apple2`.

| Workflow | macOS | Windows / Linux |
| --- | --- | --- |
| Query, stats, search, snapshots, compare, local export, verify | Supported | Supported |
| ExifTool metadata embedding on exported copies | Requires ExifTool | Requires ExifTool |
| Photos.app selection, PhotoKit, iCloud download, Finder tags | Requires macOS permissions | Unavailable |
| `install`, `uninstall`, `run`, `repl` | Optional Python 3 | Optional Python 3 |

To inspect a library on another platform, copy the full `.photoslibrary` bundle preserving `database`, `originals`, and `resources`. Database-only copies support metadata queries without media export; external referenced files and undownloaded iCloud assets are not included automatically.

```powershell
$env:CGO_ENABLED = '0'
go build -o cloudphotos.exe ./cmd/cloudphotos
.\cloudphotos.exe apple info -l 'D:\Backup\Photos Library.photoslibrary'
.\cloudphotos.exe apple export 'D:\Export' -l 'D:\Backup\Photos Library.photoslibrary' --dry-run
```

```sh
cloudphotos apple2 query --library '/mnt/photos/Photos Library.photoslibrary' --favorite --json
```

## Public Go Packages

The CLI entrypoint lives in `cmd/cloudphotos` and Apple argument handling lives in `apple2/cli`. The underlying packages can be imported directly:

| Package | Entrypoints |
| --- | --- |
| `photos` | `Resolve`, `Query`, `Walk`, `Filter`, `Asset`, `Snapshot`, `Grep`, `CompareBy` |
| `exporter` | `Run`, `Options`, `Processing`, `Render`, `Catalog`, `History` |
| `mac` | `Request`, `Apply`, `Bridge` |
| `dbfile` | `Open`, `OpenSnapshotSource` |

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/longbai/cloudphotos/apple2/photos"
)

func main() {
    root, db, err := photos.Resolve(os.Args[1])
    if err != nil {
        log.Fatal(err)
    }
    filter := photos.Filter{Favorite: true, Limit: 5}
    err = photos.Walk(root, db, filter, func(a photos.Asset) error {
        fmt.Println(a.UUID, a.Filename, a.Path)
        return nil
    })
    if err != nil {
        log.Fatal(err)
    }
}
```

`photos.Query` returns a slice; `Walk` streams matching assets and stops on callback error. Duplicate detection first groups candidates by file size and hashes same-sized originals with SHA-256. Advanced filters live on `photos.Filter{Advanced: photos.Advanced{Year: 2025}}`.

## Advanced Queries and Database Tools

```sh
LIB="$HOME/Pictures/Photos Library.photoslibrary"
cloudphotos apple2 query --duplicate --json
cloudphotos apple2 query --year 2024 --from-time 09:00 --to-time 18:00 --not-favorite
cloudphotos apple2 query --added-in-last 7d --newest-first --not-missing
cloudphotos apple2 query --regex '(?i)london|paris' --search-info
cloudphotos apple2 query --exif 'Model=iPhone 6s' --query-eval 'width > 2000 && !movie'
cloudphotos apple2 query --uuid-from-file ids.txt --json
cloudphotos apple2 snap before.sqlite -l "$LIB"
cloudphotos apple2 diff before.sqlite "$LIB" --json
cloudphotos apple2 compare "$LIB" /Volumes/Backup/Photos.photoslibrary --signature sha256
cloudphotos apple2 grep -i 'london' -l before.sqlite
cloudphotos apple2 debug-dump -l "$LIB"
```

- `--deleted` includes Recently Deleted items; `--deleted-only` selects only trashed items; `--hidden` selects only hidden items. `--duplicate` returns all members of groups with byte-identical local originals.
- Supports `--screenshot`, `--screen-recording`, `--selfie`, `--portrait`, `--panorama`, `--spatial`, `--slow-mo`, `--time-lapse`, `--burst`, `--hdr`, `--has-raw`, `--rating`, `--is-reference`, `--shared-library`, `--shared-moment`, `--cloudasset`, `--incloud`, and more (see `--help`).
- When present in the database, JSON output includes EXIF tags, normalized face regions, ratings, comments, and likes; the optional search index provides OCR text, activities, and events.
- `--query-eval` uses Expr syntax over JSON field names. `--query-function PROGRAM` invokes an executable per candidate with single-item JSON on stdin and expects `true` or `false` on stdout (run trusted programs only).
- Snapshots create standalone SQLite metadata copies without media or search indexes. `--signature` accepts `uuid`, `sha256`, or a template.
- Legacy iPhoto/Aperture databases (`database/Library.apdb` and `Database/apdb/Library.apdb`) support basic `RKVersion`/`RKMaster` metadata and local originals.

## Export Jobs and Recovery

```sh
DEST="$HOME/Desktop/PhotosBackup"
cloudphotos apple2 export "$DEST" --original-only --report export.csv --progress
cloudphotos apple2 export "$DEST" --exportdb --update --retry 2 --retry-wait 3s --continue-on-error
cloudphotos apple2 exportdb history "$DEST" --json
cloudphotos apple2 exportdb errors "$DEST"
cloudphotos apple2 export "$DEST" --update-errors --retry 2
cloudphotos apple2 export "$DEST" --update --cleanup --dry-run
cloudphotos apple2 export "$DEST" --favorite --directory '{created.year}' --save-config favorite.json --config-only
cloudphotos apple2 export "$DEST" --load-config favorite.json --dry-run
```

- Exports preserve original file formats without transcoding or resizing. `--export-aae` copies existing `.aae` sidecars without synthesizing adjustments.
- `--only-new` skips occupied filenames; `--force-update` writes a new copy; `--touch-file` sets file modification times; `--export-as-hardlink` creates same-filesystem hard links (**warning**: hard links share the underlying inode, so modifying either path alters the original).
- `--report` writes a new CSV report, `--progress` shows per-item progress, and `--continue-on-error` aggregates failures. `--update-errors` retries failed or missing `(UUID, resource)` entries recorded by `--exportdb`.
- **Cleanup deletes destination files**: `--cleanup` deletes only previously tracked regular files whose recorded SHA-256 still matches disk and that are no longer selected after a complete run with zero missing or failed items. Preview with `--dry-run` first.
- `--post-command PROGRAM` passes the exported path and UUID to an external program. macOS also supports `--finder-tag-keywords` and `--xattr-template NAME=TEMPLATE`. Only load trusted JSON config files.
- `template` without a pattern starts interactive preview (`:q` to quit). Supports `{created.strftime(%Y-%m-%d)}`, `{exif.Model}`, `{title|replace(old,new)}`, `{title|regex(pattern,replacement)}`, `{keyword|filter(startswith A)}`, `{title|truncate(30)}`.

## CLI Utilities

`cloudphotos completion bash|zsh|fish|powershell` emits shell completion scripts. `theme plain|dark|light` configures terminal help styling. `update --check` checks for newer Go module releases and `update --dry-run` previews upgrades.

## Querying and Comparing Libraries

```sh
LIB="$HOME/Pictures/Photos Library.photoslibrary"
cloudphotos apple2 -l "$LIB" albums
cloudphotos apple2 keywords -l "$LIB" --json
cloudphotos apple2 persons -l "$LIB" --album 'Trips'
cloudphotos apple2 query -l "$LIB" --keyword Kids --keyword Family --person Katie --json
cloudphotos apple2 dump -l "$LIB" --from-date 2024-01-01 --to-date 2024-12-31
cloudphotos apple2 query -l "$LIB" --only-movies --min-size 200MB
cloudphotos apple2 query -l "$LIB" --edited --missing --json
cloudphotos apple2 labels -l "$LIB"
cloudphotos apple2 places -l "$LIB"
cloudphotos apple2 dbversion -l "$LIB"
cloudphotos apple2 orphans -l "$LIB" --json
cloudphotos apple2 compare "$LIB" /Volumes/Backup/Photos.photoslibrary --json
```

- `list` discovers libraries under `~/Pictures`. `info` counts matching photos, videos, favorites, hidden items, and missing local originals (excluding hidden and trashed items by default). `albums`, `keywords`, and `persons` aggregate counts by name.
- `query` prints timestamp, UUID, filename, and original path by default, or `--json` / `--csv` (`--count` prints match counts only). `dump` defaults to CSV (`|`-joined multi-value columns). Dates use the capture timezone, falling back to import time (`date_source: "added"`) or `"unknown"`.
- `--album`, `--keyword`, `--person`, `--uuid`, and `--label` match case-insensitively; repeated values of the same flag combine with OR, while distinct flags combine with AND. `--place`, `--name`, `--title`, and `--description` match substrings.
- `--from-date` and `--to-date` accept `YYYY-MM-DD` (inclusive); `--from` (inclusive) and `--before` (exclusive) match shared `cloudphotos` flags.
- `--search-info` loads `database/search/psi.sqlite` or `leo.sqlite` (`labels` and `places` enable it automatically).
- `dbversion` reports library UUID, Core Data metadata version, and asset table name. `compare` diffs visible UUIDs and metadata without comparing media bytes. `orphans` lists untracked files under `originals` without deleting anything.

## Thumbnails and Previews

```sh
cloudphotos apple2 some --place Beijing --only-photos --limit 12 --json
cloudphotos apple2 thumb --local-only --offset 12 --limit 12 --json
cloudphotos apple2 thumb --large --id "$ID" --json
```

`thumb`, `some`, and `thumbnail` accept query filters (default 12 per page, max 100; `--large` requires `--id`, `--uuid`, or `--uuid-from-file`). JSON output returns absolute paths in `items[].path`, `source`, `cached`, `failed`, and per-item `error`.

Existing JPEG derivatives inside the Photos library bundle are returned directly in read-only mode (preferring the smallest derivative `>= 320px` on the long edge, or the largest derivative for `--large`). When absent locally and `--local-only` is not set, macOS PhotoKit requests a 320px or 1920px display rendition from the verified system library and caches PNGs under `~/.cloudphotos/apple/thumbnail/` and `~/.cloudphotos/apple/cache/large/`.

## Export and Verification

Use `--only-photos --original-only` to export unmodified primary photo originals only, adding `--download-missing` on macOS to fetch undownloaded iCloud originals via PhotoKit:

```sh
cloudphotos apple2 export ~/Pictures/Beijing/Apple --place Beijing --only-photos --original-only --download-missing
```

```sh
DEST="$HOME/Desktop/PhotosBackup"
cloudphotos apple2 export "$DEST" --export-by-date --sidecar json --update --exportdb
cloudphotos apple2 exportdb list "$DEST" --json
cloudphotos apple2 exportdb verify "$DEST"
cloudphotos apple2 template '{created.year}/{place.name.country,Unknown}/{title,{original_name}}' --limit 5
cloudphotos apple2 export ~/Desktop/Travel --album 'Trips' \
  --directory '{created.year}/{created.mm}' --filename '{original_name}-{uuid}' --sidecar xmp
```

Exports never write inside the source Photos library.

| Flag | Behavior |
| --- | --- |
| `--skip-original`, `--skip-edited`, `--skip-live`, `--skip-raw` | Exclude the corresponding resource role |
| `--skip-original-if-edited` | Omit original when the asset has adjustments |
| `--edited-suffix _EDIT` | Customize edited filename suffix (default `_edited`) |
| `--export-by-date` | Organize into `YYYY/MM/DD` directories (mutually exclusive with `--directory`) |
| `--sidecar json` / `--sidecar xmp` | Write `IMG.jpg.json` or `IMG.jpg.xmp` (may contain paths, GPS, and person names) |
| `--update` | Compare size and SHA-256 (plus selected sidecars), skipping identical files and saving new copies on change |
| `--exportdb` | Record SHA-256 checksums in `.applephotos-export.sqlite` inside `DEST` |
| `--download-missing` | Fetch missing cloud resources via macOS PhotoKit into a temporary staging folder before export |
| `--exiftool` | Write XMP title, description, keywords, and date into a temporary staged copy via ExifTool |

### Templates

`--filename` preserves file extensions automatically; `--directory` renders relative subpaths:

- Asset & file tokens: `{original_name}`, `{original_filename}`, `{ext}`, `{uuid}`, `{title}`, `{description}`, `{favorite}`, `{edited}`, `{live}`, `{resource}`
- Time tokens: `{created.date}`, `{created.year}`, `{created.month}`, `{created.mm}`, `{created.dd}`, `{created.hour}`, `{created.minute}`, `{created.second}`
- Multi-value tokens: `{folder_album}`, `{album}`, `{keyword}`, `{person}`, `{label}` (when a directory template consists solely of one collection token, an output copy is written per value, or `_unknown` when empty)
- Place & filter syntax: `{place}`, `{place.name.country}`, `|lower`, `|upper`, `|strip`, fallback `{title,{original_name}}`, conditional `{favorite?#,}`

## macOS System Integration

Run `preflight` first to verify SQLite readability (`database_readable`), active Photos.app library matching via `lsof` (`active`), and optional PhotoKit authorization (`--photokit` -> `photokit_ready`). After granting **Full Disk Access** and **Photos** access in macOS **System Settings -> Privacy & Security**, quit and open a new terminal window before running `cloudphotos apple2`.

```sh
cloudphotos apple2 preflight -l "$LIB" --photokit
cloudphotos apple2 smart-albums --json
cloudphotos apple2 shared-albums --uuid
cloudphotos apple2 query --smart-album 'Favorites' --json
cloudphotos apple2 export "$DEST" -l "$LIB" --download-missing --use-photos-export --export-aae --dry-run
cloudphotos apple2 uuid --selected
cloudphotos apple2 inspect -l "$LIB" --watch --interval 2s
cloudphotos apple2 inspect -l "$LIB" --interactive
cloudphotos apple2 show --album 'Trips/Shanghai'
cloudphotos apple2 show --folder 'Trips'
```

`inspect --interactive` supports `n` (next), `p` (previous), `r` (reload selection), `s` (reveal in Photos.app), and `q` (quit).

Standard Go builds compile the PhotoKit Swift helper lazily with `swiftc`. Running `scripts/package-macos.sh arm64` or `scripts/package-macos.sh amd64` bundles a precompiled `cloudphotos-bridge` binary verified by SHA-256 alongside `cloudphotos` (signed ad-hoc by default, or with `SIGN_IDENTITY` / `NOTARY_PROFILE` for distribution). PhotoKit requests `.readWrite` authorization solely because Apple's `PHAccessLevel` offers only `.addOnly` and `.readWrite`; the helper contains zero library mutation calls.

## Testing and Place Lookups

```sh
go vet ./...
go test -race -cover ./...
OSXPHOTOS_TESTS=/absolute/path/to/osxphotos/tests go test ./apple2/cli -run TestUpstream -v
```

`cloudphotos apple2 query --address Beijing --only-photos --json` matches exact place or country names in the native Apple Photos search index (`--place` performs substring matching) without requiring the shared `gps2city` database.

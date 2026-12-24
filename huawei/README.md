# cloudphotos huawei

Read-only Go CLI for Huawei Cloud Gallery (experimental direct cloud client), supporting album browsing, combined metadata filtering, duplicate detection, path template previews, incremental original exports, and offline backup verification.

## Read-Only Queries and Automatic Refresh

Every read checks the upstream cloud revision and count first, backfilling new items and unfinished metadata reads before applying filters. Refresh failures emit a warning on stderr and fall back to the last published local snapshot.

```sh
cloudphotos huawei albums -s
cloudphotos huawei query --place Beijing --only-photos --count
cloudphotos huawei query --near 30.259,120.139 --radius-km 2 --limit 10 --details
cloudphotos huawei export ~/Pictures/Huawei --favorite --export-by-date --dry-run
```

## QR Sign-In

Pure Go terminal QR authentication (no browser required):

```sh
go build -o cloudphotos ./cmd/cloudphotos
export PATH="$PWD:$PATH"
cloudphotos huawei auth login
cloudphotos huawei auth status --verify
```

`auth login` verifies and reuses an existing profile session first (attempting a session re-init on an initial 401), displaying a QR code only when no session exists or expiry is confirmed. Pass `--qr` or `--qr-png` to force a fresh QR sign-in. On your Huawei phone, open **Settings -> Huawei ID -> Scan**, scan the terminal QR code, and confirm. Expired QR codes rotate automatically; press `Ctrl+C` to cancel. If terminal rendering is clipped, `--qr-png` writes a `0600` temporary PNG and removes it upon rotation or exit. Never share QR codes, logs, or sessions.

Sessions are persisted only after remote account verification and profile binding checks. `auth logout` deletes only the selected profile's `session.json`.

## Local Storage Layout

Default configuration directory: `$HOME/.cloudphotos/huawei/` (override with `--config-dir`). Additional profiles isolate sessions, catalogs, and preview caches under `profiles/<name>/` while sharing `~/.cloudphotos/addresses.sqlite` (see [../README.md](../README.md)):

| Path | Contents |
| --- | --- |
| `session.json` | Cookies and CSRF token (`0600`) |
| `catalog.sqlite` | Library snapshot, typed EXIF columns, GPS, and bilingual addresses |
| `thumbnail/` | Small JPEG previews and video posters |
| `cache/large/` | 1920px JPEG previews |
| `cache/` | Temporary QR PNGs and atomic preview staging files |

Exported media, `.cloudphotos/manifest.sqlite`, and resumable `.part` files live inside the user-specified export destination.

## Common Workflows

`auth login` indexes media listings and reads photo EXIF and video GPS via bounded byte-range requests (pass `--skip-scan` to sign in without scanning). Interrupted metadata scans resume automatically from SQLite state.

```sh
cloudphotos huawei auth login
cloudphotos huawei info
cloudphotos huawei places
cloudphotos huawei query --place Beijing --details
cloudphotos huawei export ~/Pictures/Beijing --place Beijing --only-photos --dry-run
cloudphotos huawei albums
cloudphotos huawei query --album 'Camera' --year 2025 --format jsonl
cloudphotos huawei export ~/Pictures/Huawei --album 'Camera' --year 2025 --sidecar json --dry-run
cloudphotos huawei export ~/Pictures/Huawei --album 'Camera' --year 2025 --sidecar json --update
cloudphotos huawei verify ~/Pictures/Huawei
```

## Thumbnail Selection Before Large Preview

```sh
cloudphotos huawei query --address Chumphon --only-photos --count
cloudphotos huawei some --address Chumphon --only-photos --newest-first --limit 12 --offset 0 --json
cloudphotos huawei thumb --large --id "$ID" --json
```

`some` and `thumbnail` are aliases for `thumb` (default 12 items, max 100; `--local-only` reads cached JPEGs without network access).

## City, Country, and Offline Archive Commands

The shared gazetteer (`~/.cloudphotos/addresses.sqlite`) initializes automatically on first cloud metadata scan or address lookup (preferring `--address-file` or `~/.cloudphotos/cache/cities15000.zip` before downloading GeoNames `cities15000.zip`):

```sh
cloudphotos huawei address init
cloudphotos huawei query --address Thailand --only-photos --count
cloudphotos huawei query --address "Kuala Lumpur" --details --json
cloudphotos huawei address lookup Bangkok
cloudphotos huawei address reverse 13.75398,100.50144
cloudphotos huawei query --address Bangkok --radius-km 10 --only-photos
cloudphotos huawei address import /path/to/TH.zip
cloudphotos huawei address import /path/to/places.csv
cloudphotos huawei address refresh --profile other
```

Export unmodified primary photo originals with `--only-photos --original-only`:

```sh
cloudphotos huawei export ~/Pictures/Beijing/Huawei --place Beijing --only-photos --original-only
```

Local directories or official takeout ZIP archives can also be indexed in an isolated offline profile without logging in:

```sh
cloudphotos huawei --profile offline import ~/Downloads/gallery.zip --digest
cloudphotos huawei compare default offline
cloudphotos huawei --profile offline info
cloudphotos huawei --profile offline export ~/Pictures/HuaweiOffline --update
```

## Metadata Concurrency and Direct EXIF SQL

`auth login` and `scan` default to 2 concurrent metadata workers (`1..12`, configurable via `HUAWEIPHOTOS_METADATA_WORKERS` or `--metadata-workers`). After a successful metadata read for an asset ID, empty optional tags never trigger re-reads.

```sh
export HUAWEIPHOTOS_METADATA_WORKERS=2
cloudphotos huawei scan --metadata-workers 2
```

Check `with_camera`, `with_lens`, and `metadata_pending` via `cloudphotos huawei info --json`, or inspect EXIF fields via `cloudphotos huawei query --only-photos --details --json`. EXIF columns sit directly on `assets` (`NULL` when absent):

```sql
SELECT name, camera_model, lens_model, focal_length_mm, focal_length_35mm,
       digital_zoom_ratio, aperture, exposure_seconds, iso
FROM assets
WHERE scan_id = (SELECT value FROM meta WHERE key = 'active_scan')
  AND type = 'photo' AND missing = 0 AND aperture <= 2.0
ORDER BY taken_local DESC;
```

`digital_zoom_ratio` reflects the EXIF digital zoom tag and must not be interpreted as optical zoom. Focal lengths are stored in millimeters and exposure time in seconds.

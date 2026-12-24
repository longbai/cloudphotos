# OPPO Cloud Photos

Read-only client for the [OPPO Cloud web gallery](https://cloud.oppo.com/module.html#/photo). Chrome or Chromium on macOS or Linux is used **only** during initial sign-in (or after session expiry) to complete web gallery authorization, closing immediately once the session is handed off. Session checks, full-library scans, previews, and original downloads all run directly over HTTPS in Go (`CLOUDPHOTOS_CHROME` overrides the browser executable path).

```sh
cloudphotos oppo auth login
cloudphotos oppo auth status
cloudphotos oppo scan
cloudphotos oppo info --json
cloudphotos oppo albums --json
cloudphotos oppo query --only-photos --limit 10 --details --json
cloudphotos oppo thumb --only-photos --limit 3 --json
cloudphotos oppo thumb --id "$ID" --large --json
cloudphotos oppo export "$DEST" --id "$ID" --original-only --json
cloudphotos oppo verify "$DEST" --json
```

- By default, `auth login` loads the official login flow in an isolated Chrome profile, renders the QR code in the terminal for scanning with an OPPO phone, completes Photos authorization in that same window, and closes Chrome automatically. Pass `auth login --browser` only when manual sign-in without terminal QR extraction is needed, and `--skip-scan` to sign in without immediate indexing.
- Default profile data lives under `~/.cloudphotos/oppo/`; use `--profile <name>` for additional accounts (see [../README.md](../README.md)) and do not run concurrent logins against the same profile. `auth logout` removes `session.json` (`0600`) and the dedicated Chrome directory while preserving `catalog.sqlite` and cached previews. Commands never launch a browser automatically when a session expires.
- Scans paginate albums, album members, and photo listings for the currently selected web data source, preserving the last published snapshot if listing fails. Dates prefer capture timestamps and fall back to web date groups; listing GPS coordinates take precedence, while bounded byte-range requests extract photo EXIF and video GPS for offline reverse-geocoding via `~/.cloudphotos/addresses.sqlite` (`--address-file` supplies a local GeoNames ZIP/CSV).
- Interrupted metadata scans resume automatically on the next read. When an upstream storage node ignores `Range` requests beyond offset 0, items requiring trailer ranges report an incomplete read and retry later.
- Every read checks the upstream listing first, warning and using the saved snapshot if refresh fails. Exports stream originals into staging files verified and committed atomically under `DEST/.cloudphotos/manifest.sqlite` (full-stream retries without byte-range resumption).
- Opt-in bridge tests: `CLOUDPHOTOS_TEST_CHROME=1 go test ./oppo -v` tests the isolated Chrome bridge against a local mock server; `CLOUDPHOTOS_TEST_HOME=1 CLOUDPHOTOS_TEST_QR_REFRESH=1 go test ./oppo -run TestInspectHome -count=1` verifies live portal QR rotation without scanning.

## Camera and Lens EXIF

Metadata is indexed once per asset ID in each profile. Absent GPS, camera, or lens tags remain `NULL` without triggering re-reads. Inspect `with_camera`, `with_lens`, and `metadata_pending` via `cloudphotos oppo info --json`, or per-item details via `cloudphotos oppo query --only-photos --details --json`:

```sql
SELECT name, camera_model, lens_model, focal_length_mm, focal_length_35mm,
       digital_zoom_ratio, aperture, exposure_seconds, iso
FROM assets
WHERE scan_id = (SELECT value FROM meta WHERE key = 'active_scan')
  AND type = 'photo' AND missing = 0 AND aperture <= 2.0
ORDER BY taken_local DESC;
```

`digital_zoom_ratio` comes from the EXIF digital zoom tag and does not represent optical zoom. Focal lengths use millimeters and exposure times use seconds.

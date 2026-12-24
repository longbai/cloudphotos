# Baidu Netdisk Camera Albums

Supports only `来自: <device>/DCIM/Camera` and `来自：<device>/DCIM/Camera` directories directly under the Baidu Netdisk root. Each matching device directory maps to one album. `cloudphotos baidu` paginates the root directory, checks exact camera subpaths, and indexes only photo and video files directly inside `DCIM/Camera`—skipping subdirectories, non-media files, and all other Netdisk folders.

## QR Sign-In

```sh
cloudphotos baidu auth login
cloudphotos baidu auth status
cloudphotos baidu albums --json
```

By default, Go requests the official Baidu Netdisk QR code directly and renders it in the terminal without launching Chrome. Scan with the Baidu Netdisk mobile app and confirm on your phone. Unscanned QR codes rotate automatically after 90 seconds between completed poll requests; once scanned, rotation pauses while waiting for phone confirmation (up to 15 minutes total).

If Baidu requires extra web verification, run `cloudphotos baidu auth login --browser` on macOS or Linux to open an isolated Chrome window (`CLOUDPHOTOS_CHROME` overrides the Chromium executable path). The browser closes automatically once account identity is verified.

`auth login` indexes camera albums by default (performing bounded byte-range reads on originals during initial metadata indexing). Pass `--skip-scan` to sign in without scanning, then run `cloudphotos baidu scan` later.

Default profile data lives in `~/.cloudphotos/baidu/`. Never share `session.json` or `baidu-browser/`. Use `--profile <name>` for additional accounts (see [../README.md](../README.md)). `auth logout` removes local credentials and the dedicated browser profile for the selected profile while preserving `catalog.sqlite` and cached previews.

## Querying and Exporting

```sh
cloudphotos baidu info --json
cloudphotos baidu query --album "$DEVICE" --only-photos --limit 10 --details --json
cloudphotos baidu query --address Beijing --only-photos --count
cloudphotos baidu thumb --only-photos --limit 12 --json
cloudphotos baidu export "$DEST" --id "$ID" --original-only
cloudphotos baidu verify "$DEST"
```

`DEVICE` is the device album name from `albums`, `ID` comes from `query`, and `DEST` is a local export directory. Previews use server-generated thumbnails only and never substitute for originals. Exports write only local copies and `DEST/.cloudphotos/manifest.sqlite`.

Reads automatically check the remote camera listing first. Asset records and EXIF columns are stored in `~/.cloudphotos/baidu/catalog.sqlite` (or under `profiles/<name>/`). After a successful metadata read for an asset ID, missing GPS, camera, or lens tags never trigger re-reads. Existing coordinates are reverse-geocoded offline through the shared `~/.cloudphotos/addresses.sqlite` gazetteer. Date filters use EXIF `DateTimeOriginal` only (remaining empty when absent rather than falling back to Netdisk server modification times). Failed refreshes keep the last published snapshot intact.

Directory pagination and original download parameters follow [BaiduPCS-Go's directory preparation](https://github.com/qjfoidnh/BaiduPCS-Go/blob/main/baidupcs/prepare.go) and [PCS download endpoints](https://github.com/qjfoidnh/BaiduPCS-Go/blob/main/baidupcs/download.go).

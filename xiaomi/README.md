# Xiaomi Cloud Photos

## Terminal QR Sign-In

```sh
cloudphotos xiaomi auth login
cloudphotos xiaomi auth status --json
cloudphotos xiaomi --profile work auth login
cloudphotos xiaomi --profile work auth logout
```

`auth login` runs the [Xiaomi Account QR sign-in](https://account.xiaomi.com/fe/service/login/qrcode?_locale=zh_CN) flow for Xiaomi Cloud in pure Go, rendering the QR code directly in the terminal without a browser. Scan with the Xiaomi phone Scanner app and confirm on your phone. QR codes refresh automatically upon server expiry (up to 15 minutes total; `Ctrl+C` cancels).

Before saving credentials, `cloudphotos xiaomi` verifies read-only access to the Xiaomi Cloud album list and checks profile account binding. Sessions are stored with `0600` permissions at `~/.cloudphotos/xiaomi/session.json` (or `~/.cloudphotos/xiaomi/profiles/<name>/session.json`). Never share QR codes or `session.json`; use distinct `--profile` names for multiple accounts.

`auth status` checks Xiaomi Cloud gallery access online. `auth logout` removes only the selected profile's `session.json`. `auth login` indexes albums automatically unless `--skip-scan` is passed.

## Scanning, Querying, and Exporting

```sh
cloudphotos xiaomi scan --json
cloudphotos xiaomi albums --json
cloudphotos xiaomi query --only-photos --details --limit 10 --json
cloudphotos xiaomi query --address Beijing --count --json
cloudphotos xiaomi thumb --limit 6 --json
cloudphotos xiaomi thumb --large --id "$ID" --json
cloudphotos xiaomi export "$DEST" --id "$ID" --original-only --json
cloudphotos xiaomi verify "$DEST" --json
```

Select `ID` from `query` (`items[].id`) and specify a local export directory `DEST`. Previews fetch server thumbnails; exports read originals through Xiaomi's signed storage tickets with byte-range resumption and manifest verification. All cloud operations are strictly read-only.

Queries, previews, and exports check upstream album and asset listings first, performing bounded byte-range metadata probes only for new, changed, or previously unfinished items. Coordinates prefer album listing metadata and fall back to original file headers. Typed EXIF columns (`camera_model`, `lens_model`, `focal_length_mm`, `aperture`, etc.) live in `~/.cloudphotos/xiaomi/catalog.sqlite`, and reverse-geocoding shares `~/.cloudphotos/addresses.sqlite`.

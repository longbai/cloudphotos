---
name: cloudphotos
description: Query, preview, download originals, and verify backups across iCloud Photos Web (apple), macOS native Apple Photos (apple2), Xiaomi Cloud Photos, Baidu Netdisk camera backups, OPPO Cloud Photos, and Huawei Cloud Gallery via cloudphotos. Use only when the user asks to inspect, search, preview, or export photo libraries.
---

# cloudphotos

## Mandatory Command Execution Rules (Applies to Every Command and Provider)

- **Never chain or pipe commands**: Never join any commands (`apple`, `apple2`, `baidu`, `huawei`, `oppo`, `xiaomi`, top-level `query`, build commands, or helper checks) with pipes (`|`), `&&`, `||`, `;`, command substitutions, or multi-line batch scripts. Never pipe `cloudphotos` output directly into `jq`, `grep`, `head`, `xargs`, or other tools, because piping hides non-zero exit codes and stderr diagnostics and makes failures impossible to debug.
- **Run strictly one command at a time and confirm OK before the next**: Execute **one** single command per shell invocation. Wait for it to finish, verify that its exit code is `0`, and inspect stdout and stderr (refresh warnings, `failed`, `missing`, and per-item `error` fields) to confirm it succeeded before running the next command. Stop immediately and troubleshoot if any step returns a non-zero exit code or error.
- **Invoke the binary path directly without temporary shell variables**: Run `cloudphotos` directly when it is on `PATH`; otherwise invoke `"${CODEX_HOME:-$HOME/.codex}/skills/cloudphotos/scripts/run"` directly as the executable path of a single command. Never chain `CP=... && "$CP" ...`. Examples below write `cloudphotos` for that executable.

## Libraries, Permissions, and Sign-In

Select `apple`, `apple2` (macOS only), `baidu`, `huawei`, `oppo`, or `xiaomi` based on the user's request and context. Run only the single listing command needed for the target library:

```sh
cloudphotos apple list --json
```

- When querying multiple libraries, run one command per provider sequentially (confirming each step OK before running the next), preserve the provider name and asset IDs, and export each provider into a separate directory. Never assume identical filenames refer to the same photo.
- The wrapper script checks `CLOUDPHOTOS_BIN`, then `./cloudphotos` in the repository root, then `PATH`. If the binary is missing and source code is present, run `go build -o cloudphotos ./cmd/cloudphotos` from the repository root as its own standalone step and confirm it succeeds first.
- All providers are permanently read-only. Reads automatically check for upstream changes; coordinates come only from the source library or original media and remain empty when absent. Never send private photos, GPS coordinates, credentials, or signed download URLs to external services.
- Use `--profile` to select a provider-local profile (`default` when omitted; the bound account is determined by that profile's saved session). Keep `--profile` and `--config-dir` consistent across sign-in, query, preview, and export.
- **Apple (`apple`, pure-Go iCloud Photos Web on macOS, Linux, and Windows)** requires **Access iCloud Data on the Web**. Reuse the saved session. For interactive sign-in, run `cloudphotos apple auth login` in the user's visible terminal. Add `--china` for mainland China. When prompted, the user approves the sign-in on a trusted device and enters the six-digit code in the terminal. Only the user should type `sms` to request a text if needed. A preset `APPLE_2FA_CODE` skips the device prompt. Never ask for or log passwords, verification codes, cookies, or session data.
  - Login indexes the library by default. If `--skip-scan` was used and no index exists, run `cloudphotos apple scan` with the same profile before querying. A successful `auth status` only confirms access.
  - The scan reads EXIF from original media and stores available fields directly in the `assets` table of the profile catalog (default `~/.cloudphotos/apple/catalog.sqlite`). Missing tags remain SQL `NULL`. Check `cloudphotos apple info --json` for `metadata_pending` and use `cloudphotos apple query --only-photos --details --json` for camera, lens, exposure, focal length, capture time, and location fields.
- **Apple2 (`apple2`, macOS native Photos library and PhotoKit, macOS only)**: Under macOS **System Settings -> Privacy & Security**, the terminal or host app running the command must be granted **Full Disk Access** (required to read `Photos.sqlite` and local library files; missing access fails with `operation not permitted`) and **Photos** access (required for PhotoKit previews, `--download-missing` iCloud downloads, and smart/shared albums; missing access fails with `Photos access denied`), plus **Automation -> Photos** when reading current Photos.app selections or revealing items. **After enabling permissions in System Settings, the user must completely quit the terminal app and open a brand-new terminal window before running commands**—existing terminal sessions and unauthorized background agent host processes retain their old TCC context and will continue to fail.
- **Xiaomi**: Run `cloudphotos xiaomi auth login` as a single command in the user's visible terminal, ask the user to scan the terminal QR code with a Xiaomi phone and confirm, and let indexing run automatically. Never copy or forward QR codes or sessions.
- **Baidu**: Supports only `来自: <device>/DCIM/Camera` (and full-width colon `来自：<device>/DCIM/Camera`) under the Baidu Netdisk root. Run `cloudphotos baidu auth login` as a single command for terminal QR sign-in with the Baidu Netdisk app; pass `--browser` only when extra web verification is required. Never copy QR codes or sessions into chat or logs.
- **Huawei**: Query existing local indexes directly without re-scanning or prompting for login. When no session exists or verification confirms expiry, run `cloudphotos huawei auth login` in the user's visible terminal and ask the user to scan via Huawei phone **Settings -> Huawei ID -> Scan**. Never ask for raw cookies or expose QR codes, sessions, or signed links.
- **OPPO**: Query existing indexes first. For initial or expired sign-in on macOS or Linux, run `cloudphotos oppo auth login`, ask the user to scan the latest terminal QR code with an OPPO phone and confirm, and complete album authorization in the dedicated Chrome window (use `auth login --browser` only for manual sign-in). Chrome closes automatically once authorized, and subsequent refreshes, previews, and downloads run purely in Go. Never output `session.json` or ask for passwords, verification codes, or cookies.
- Apple (`apple`), Baidu, Huawei, OPPO, and Xiaomi index photo EXIF columns (`query --only-photos --details --json` shows camera, lens, and address; `info --json` shows `metadata_pending`). After a successful metadata read for an asset ID, empty optional fields are not re-probed.
- Libraries are isolated. Query one library with `cloudphotos oppo query --address Beijing --only-photos --json` (substituting the requested provider), or query multiple default libraries in parallel with `cloudphotos query --providers huawei,oppo --address Beijing --count --json`. Apple2 (macOS native) uses its native Photos place index; Apple (`apple`), Baidu, Huawei, OPPO, and Xiaomi share `~/.cloudphotos/addresses.sqlite`.

## Querying and Selecting Photos (Run One Step at a Time)

Replace `<provider>` with `apple`, `apple2` (macOS only), `baidu`, `huawei`, `oppo`, or `xiaomi`, running only the steps needed and confirming each command OK before the next:

1. Check library counts and `metadata_pending`:

```sh
cloudphotos <provider> info --json
```

2. Count total matches first (without `--limit`) and confirm exit code `0`:

```sh
cloudphotos <provider> query --place Beijing --only-photos --count --json
```

3. Fetch a page of matching metadata and inspect `items[].id`, `name`, and `type`:

```sh
cloudphotos <provider> query --place Beijing --from 2025-01-01 --before 2026-01-01 --limit 12 --json
```

4. When visual selection is needed, fetch one page of thumbnails, check `failed` and per-item `error`, and view valid `items[].path` files:

```sh
cloudphotos <provider> thumb --place Beijing --only-photos --limit 12 --offset 0 --json
```

5. Fetch a larger preview for a chosen `ID` where supported. Skip this step for `apple`. Both preview modes use the same iCloud JPEG thumbnail, with no local resizing or original download. Report missing thumbnails as unavailable. Export originals only when requested.

```sh
cloudphotos <provider> thumb --large --id "$ID" --json
```

- Stop at `query` when counts or metadata are sufficient. Filter albums with `--album`; `--from` is inclusive and `--before` is exclusive. Place matching depends on indexed names—run `places --json` separately or try alternate language names when needed.
- `thumb` (aliases `some` and `thumbnail`) defaults to 12 items (max 100); add `--local-only` to avoid network requests. Page forward one command at a time using `offset + count` until reaching `total` or empty results. Video previews show only the poster frame and previews are never originals.
- For `apple2` (macOS native) with multiple libraries, pass `--library "$LIB"`. If macOS denies access, distinguish the current agent process from an authorized terminal: after granting permissions and **quitting and opening a new authorized terminal**, run `cloudphotos apple2 preflight --photokit` as a single command to verify `database_readable`, `active`, and `photokit_ready`. Never repeatedly trigger permission prompts in an unauthorized session or treat permission errors as an empty library.

## Exporting and Verifying (Run One Step at a Time)

Export only when requested by the user. Verify target `ID`s, destination path, and filters first, and never combine dry-run, export, and verification into a single shell command:

1. Run a standalone `--dry-run` first for large selections or unconfirmed paths and check `summary.plan`:

```sh
cloudphotos <provider> export "$DEST" --id "$ID" --original-only --dry-run --json
```

2. After confirming the dry-run output OK, run the single export command for the target provider (add `--download-missing --exportdb` on `apple2` when needed; `apple`, `baidu`, `huawei`, `oppo`, and `xiaomi` use `cloudphotos <provider> export "$DEST" --id "$ID" --original-only --json`):

```sh
cloudphotos apple2 export "$DEST" --id "$ID" --original-only --download-missing --exportdb --json
```

3. After confirming `summary.written`, `skipped`, `failed` (and `missing` on `apple2`), run verification as its own command:

```sh
cloudphotos <provider> verify "$DEST" --json
```

`--original-only` exports only the unmodified primary original; omit it when backing up paired Live Photo videos, RAW companions, and edited renders. Never treat missing items as successful exports and do not transcode files automatically.

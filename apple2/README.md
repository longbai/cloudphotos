# apple2 (iCloud Photos Web)

Pure-Go, read-only, cross-platform iCloud Photos Web provider for `cloudphotos`.

## Availability

- **macOS (`darwin`)**: Both `apple` (native PhotoKit / local Photos library) and `apple2` (iCloud Photos Web) are registered.
- **Linux and Windows (`!darwin`)**: Only `apple2` is registered (native `apple` is macOS-only).

## Requirements

- An Apple ID with **Access iCloud Data on the Web** enabled in iCloud settings.
- Accounts with Advanced Data Protection blocking web data access cannot use CloudKit Web Services.
- Built with pure Go (`CGO_ENABLED=0`).

## Authentication

```sh
cloudphotos apple2 auth login --apple-id you@example.com --password-stdin
```

- Uses Apple SRP-6a (`s2k` / `s2k_fo`) and supports 6-digit two-factor verification codes (via prompt or `APPLE2_2FA_CODE`).
- Pass `--china` for iCloud China Mainland (`setup.icloud.com.cn`).
- Sessions are stored per profile in `~/.cloudphotos/apple2/session.json` with `0600` permissions on POSIX systems.
- Run `cloudphotos apple2 auth logout` to remove the local session file.

## Read-Only Guarantee

`apple2` only queries CloudKit Web Services (`records/query`, `zones/list`) and downloads previews/originals from trusted Apple HTTPS hosts. It never creates, modifies, or deletes albums or media items.

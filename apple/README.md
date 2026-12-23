# apple (iCloud Photos Web)

Pure-Go, read-only, cross-platform iCloud Photos Web provider for `cloudphotos`.

## Availability

- **macOS (`darwin`)**: Both `apple` (iCloud Photos Web) and `apple2` (native PhotoKit / local Photos library) are registered.
- **Linux and Windows (`!darwin`)**: Only `apple` is registered (native `apple2` is macOS-only).

## Requirements

- An Apple ID with **Access iCloud Data on the Web** enabled in iCloud settings.
- Accounts with Advanced Data Protection blocking web data access cannot use CloudKit Web Services.
- Built with pure Go (`CGO_ENABLED=0`).

## Authentication

```sh
cloudphotos apple auth login --apple-id you@example.com --password-stdin
```

- Uses Apple SRP-6a (`s2k` / `s2k_fo`) and supports 6-digit two-factor verification codes (via prompt or `APPLE_2FA_CODE`).
- Interactive verification requests a trusted-device notification when Apple offers it. Allow the sign-in on a trusted device and enter the code in the terminal. Type `sms` only to request a text on the default trusted number. A preset `APPLE_2FA_CODE` skips the notification request.
- Queries reuse the saved session. A new login can reuse the trust token for the same Apple ID, region and profile. Apple may still require verification.
- Pass `--china` for iCloud China Mainland (`setup.icloud.com.cn`).
- Sessions are stored per profile in `~/.cloudphotos/apple/session.json` with `0600` permissions on POSIX systems.
- Run `cloudphotos apple auth logout` to remove the local session file.

## Previews

Both `thumb` and `thumb --large` request the iCloud JPEG thumbnail. If the thumbnail is missing, the command reports it as unavailable. Preview requests never download originals or resize images locally.

## Read-Only Guarantee

`apple` only queries CloudKit Web Services (`records/query`, `zones/list`) and downloads previews/originals from trusted Apple HTTPS hosts. It never creates, modifies, or deletes albums or media items.

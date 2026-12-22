# cloudphotos Development Guidelines

This document applies to the entire repository. Before making changes, determine whether the work belongs in a provider adapter, a shared package, or CLI command assembly.

## Language Policy

- Only the top-level `README.md` uses Chinese. All other documentation (including `AGENTS.md`, skills, and sub-package `README.md` files), source comments, and CLI messages/errors must be written in English.
- Keep non-English literals in code or tests only when required by an upstream protocol or web DOM (for example, Baidu Netdisk's `来自:` / `来自：` camera directory prefixes and OPPO's Chinese portal selectors) or when testing UTF-8 / bilingual place names.

## Permanently Read-Only Libraries

- Every provider is strictly forbidden from creating, editing, or deleting albums or assets, and from modifying album membership, favorites, titles, timestamps, locations, or EXIF tags. Do not simulate edits with local override tables, copy metadata across libraries, or infer missing locations from neighboring assets. Never read legacy local edits as a data source.
- Locations come solely from the cloud service, original media files, or the Apple Photos system library. Existing coordinates may be reverse-geocoded offline; missing coordinates must remain empty. Writing local auth state, configuration, derived catalog indexes, the shared gazetteer, preview caches, and user-requested export copies/manifests is permitted; writing back to any source library is forbidden.
- Before reading a library, automatically check that source once for upstream changes, backfill missing or unfinished metadata reads, and then apply filters. A standalone `sync` command is forbidden. Apple opens the system Photos library directly on each read to inspect current visible content. Multi-provider parallel queries refresh each selected library independently. Offline sources, explicit cache-only requests (`--local-only`), `--help`, and offline backup verification (`verify`) must not access the network. Queries must never initiate interactive login automatically. Refresh failures must emit a warning, and account mismatches must stop execution immediately.

## Dependency Direction

- `cmd/cloudphotos` assembles provider commands, normalizes process exit codes, and hosts cross-provider integration tests. Only this layer may import multiple provider packages simultaneously.
- `apple/`, `baidu/`, `huawei/`, `oppo/`, and `xiaomi/` are mutually independent. Each provider may import only its own packages, shared packages, and external dependencies. Cross-provider imports, copying another provider's business logic, or implementing/testing one provider inside another provider's directory are forbidden.
- Shared packages must never import provider packages, nor branch on provider names, account prefixes, file paths, or concrete client types. Provider entrypoints supply connector functions and explicit capabilities; shared code depends only on narrow interfaces it directly consumes.
- When adding a new provider, implement the shared interfaces in its own top-level directory, register it in `cmd/cloudphotos`, and add it to the provider list in `cmd/cloudphotos/boundaries_test.go`.

## Client Interfaces

- Every provider implements `internal/cloud.Client`. Originals are read through `OpenStream`, previews are fetched in batches through `Previews`, and resources are released via `Close`. `Previews` results correspond 1-to-1 with input resources in order, preserving per-item errors. Callers close every stream. Clients without byte-range download support reject non-zero offsets. Previews must never substitute for originals.
- Code that only downloads originals depends on `cloud.Downloader`. New optional capabilities should be modeled as small interfaces rather than forcing unrelated providers to implement no-op methods. Keep compile-time interface assertions next to each adapter.
- Cloud libraries backed by a local SQLite snapshot implement `internal/gallery/source.IndexedClient` for pagination, albums, resources, and bounded metadata reads. Providers with a reliable upstream revision may additionally implement `RevisionClient`. Apple uses the native Photos SQLite database and PhotoKit directly without duplicating cloud pagination or a second SQLite catalog.
- Sign-in, authorization, session renewal, request signing, parameters, and provider response parsing stay inside each provider package. Deliver authenticated clients through `internal/gallery/cli.Connector`, verifying account binding before persisting any session. Baidu fetches and renders official QR codes in the terminal using pure Go by default, launches a browser only when `--browser` is explicitly passed, authenticates via Baidu Netdisk app scan confirmation, and restricts scope strictly to root `来自: <device>/DCIM/Camera` (supporting full-width colon `来自：`). OPPO renders the QR code in the terminal first, completes album authorization in the same dedicated Chrome window, and closes the browser immediately; scanning, querying, previews, and downloads all run in Go.

## Shared Code Ownership

- When two or more providers require the same logic, extract that logic and its unit tests into a well-scoped shared package. Keep only protocol-specific differences in provider adapters. Never create cross-provider dependencies or provider-switching utility packages for reuse.
- `internal/cloud` defines media interfaces and atomic preview cache writes. `internal/gallery/transfer` handles streaming downloads, retries, SHA-256 digests, destination locks, and atomic no-overwrite commits. `exporter`, `planner`, and `manifest` handle export execution, planning, and verification ledgers respectively.
- `internal/gallery/source` handles generic media metadata parsing and offline directory/ZIP sources, `model` defines neutral data structures, `catalog` manages SQLite snapshots and metadata columns, and `cli` orchestrates shared commands. Dedicated Chrome process management and pipe IPC live in `internal/chrome`, atomic session writes in `internal/storage`, terminal QR rendering in `internal/qr`, and shared JSON/count output formatting in `internal/clioutput`.
- Identical user operations must keep consistent command names and flag semantics across providers. Provider-specific flags belong only on that provider's entrypoint.

## Data and Privacy

- The shared address database always uses `gps2city.DefaultPath()`, fixed at `~/.cloudphotos/addresses.sqlite`. Do not select gazetteer paths by provider, profile, environment variable, or `--config-dir`, and do not probe or migrate legacy per-provider address databases. Apple may query its native system place index directly. Every provider supports exact `--address` matching and substring `--place` matching.
- Catalogs, accounts, browser profiles, and preview caches remain isolated per provider and profile. Cloud libraries and Apple Photos libraries are strictly read-only. Never commit or log real user photos, coordinates, QR payloads, sessions, signed URLs, or local databases in source files, logs, test fixtures, or pull requests.
- Each asset's EXIF fields are stored directly as typed columns on the `assets` table of that provider's own `catalog.sqlite`, without summary databases or cross-provider views. Multi-provider queries access each library concurrently and return results grouped by provider; cross-database `JOIN` or `ATTACH` is forbidden. Never serialize EXIF into JSON or BLOB columns. Represent missing values as SQL `NULL`, distinguishing unchecked items (`metadata_key IS NULL`) from completed probes with no tags (`metadata_key IS NOT NULL`). Keep secondary indexes focused on address and latitude/longitude lookups; do not add secondary indexes on low-frequency EXIF columns such as camera, lens, focal length, or aperture. Adding an EXIF field requires updating parsing, persistence, snapshot loading, query output, and unit tests together.
- Record metadata read state per file version. Once a version is read without error, it is complete—empty optional tags must never trigger re-reads. Probe metadata only for new files, changed versions, or previously incomplete reads. Standalone GPS-only scan commands are forbidden.
- Store physical focal length and 35mm equivalent focal length in millimeters (`mm`) and exposure time in seconds (`s`). Digital zoom ratio, optical zoom factor, and focal length have distinct meanings and must never be substituted for one another.

## Verification

- Run `go test ./cmd/cloudphotos -run TestProviderBoundaries` to verify provider import isolation. Unit and integration tests must use temporary `HOME` directories, synthetic media, and mock servers without depending on personal accounts.
- When modifying shared packages, verify all consuming providers. When touching catalog/index code, test direct SQL filtering, repeated scans, preservation of prior snapshots on scan failure, and missing-field handling. When touching authentication or downloads, test account isolation and failure paths.
- Before committing, run `gofmt`, `go test ./...`, `go vet ./...`, and `git diff --cached --check`. Live cloud verification may only run within scopes explicitly authorized by the user.

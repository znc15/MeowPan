# MeowPan Project Memory

Last Updated: 2026-12-19

## Product and entry points

- MeowPan is a self-hosted drive. A fresh instance has zero users; the first password registration or eligible OAuth signup becomes administrator. Complete setup privately. The API and worker can run together or separately. The SPA supports embedded, external and API-only deployments. See [README](README.md) and [OCI deployment](deploy/oci/README.md).
- Scope: [design plan](MeowPan-Design-Plan.md), P01–P21 and P23. P22 is the vendor's iOS volume licence. The 2026-12-19 upgrade starts at `1fe7417` and supersedes the earlier v1.0.0 release.
- [OpenAPI](api/openapi.yaml) defines 230 API operations, mirrored in `server/web/openapi.yaml` by `scripts/build-release.mjs`. Root routes include `/dav/`, `/d/` and OAuth callbacks. See [integration](api/v2-upgrade.md) and [administration](api/admin-console.md).
- Client: `app/src/App.tsx`, `lib/store.tsx`, `lib/useFileListing.ts` and `pages/admin/` under `app/src`. `/browse` paginates on the server. The topbar sets an explicit policy only after manual selection. Appearance preferences use `meowpan_prefs_v1` and `PATCH /auth/me`. Chinese/English coverage includes home, navigation, search and settings. The PWA caches the shell only.
- Workspace: use the avatar to reach profile, settings (`/settings`) and admin. Built-in categories and named collections are in the sidebar and mobile picker. `/browse` accepts `category_id`, returns `page.category_ids`; membership is independent of tags. The topbar distinguishes automatic and manual storage, and hosts language/theme controls. File, transfer and sharing defaults sync via `PATCH /auth/me`.
- [Windows x64 sync](desktop/README.md) supports full sync and NTFS Cloud Files on demand. The client scans every 10 seconds and retries whole files. Place `MeowPan.Sync.exe` alongside the server or set `MEOWPAN_WINDOWS_SYNC_PATH` before starting it.

## Decisions and data semantics

- 16 administrator-managed storage drivers. Legacy `/drive` requires admin. Group grants, folder preferences and weighted selection govern new writes, including collaboration uploads. Folder links resolve inherited preferences and verify actual file and object policies. Downloads use a per-response group speed limit.
- Sharing covers ACLs, incoming/default shares, delegated read-only links, submission review, paid access and revocation. Public requests refresh expired owner benefits. Anonymous reporters can query status and timestamps through `/reports/{id}` after revocation. Admin audit archives use UTC cutoffs and NDJSON export.
- Multiple local accounts, named Logto/OIDC providers, QQ binding, email domain rules, notifications and Webhooks. Aria2/qBittorrent jobs can import from shared mounts; legacy Aria2 node-only mode remains available. ZIP, image, media, ePub, OBJ and WOPI integrations live in `server/internal/files`.
- `/billing` and `/admin/billing` use CNY cents and decimal GB/TB. Products grant benefits on verified payment, point debit or dual manual review. 100 points = CNY 1. Share orders snapshot the revenue split (default 80%, frozen for 7 days). Unsubmitted pending orders follow repricing; paid, in-flight and reviewed orders retain their amounts.
- Paired SQLite and PostgreSQL migrations 001–016 run at startup. Before upgrading, back up database, objects and key configuration together. Migration 011 counts retained versions against quota and repairs object references. Trash still consumes quota. Cross-policy migrations defer orphan cleanup for 24 hours. Migration 013 revokes direct links on trash. Migration 016 adds private file categories that keep membership through trash/restore; deleting a category preserves all items.

## Verification and next deployment

- `npm run check` passed including 230/230 method/path parity and uncached Go tests. Windows amd64 and Linux amd64/arm64 embedded builds are in `dist/release/`. Windows client: `desktop/build.ps1` and `desktop/test.ps1`. Local Windows has no C compiler for `-race`.
- Chromium with isolated SQLite exercised pagination over 10,000 files, retry of missing upload parts, storage migration, account switching, announcements, moderation, receipts, checkout repricing and audit export/deletion. The Windows client exercised conflicts, recovery and native placeholder hydration. PostgreSQL 16.2 ran all migrations; pg_dump/pg_restore into a new database with restored local objects preserved two versions, edited content and revoked status.
- OCI staging runs the embedded Linux ARM64 build under `meowpan.service` with SQLite. Preserve the existing environment file, data directory and listener across upgrades. The Windows client requires HTTPS or a loopback address. For TLS behind OpenResty, match the public HTTPS origin and use an explicit trusted proxy IP. The proxy overwrites X-Real-IP.
- Before production, verify target storage and CORS, external identity providers, SMTP/Webhooks, download mounts, ONLYOFFICE callbacks, merchant settlement/refunds and any multi-instance deployment. Current external service tests use isolated counterparts. Windows distribution is unsigned.

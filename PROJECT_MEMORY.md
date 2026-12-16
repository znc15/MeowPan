# MeowPan Project Memory

Last Updated: 2026-12-16

## Goal & Scope
- Deliver MeowPan (netdisk with administrator-managed cloud storage) aligned with `MeowPan-Design-Plan.md` plus V2 enhancements:
  1. First registered user automatically becomes system admin (both password registration and first OAuth login, serialized via Postgres advisory lock / SQLite tx; fresh instances start with 0 users and `needs_setup: true`).
  2. Cloudreve-style single-binary embedded SPA (`-tags embedweb`, `server/web/embed.go`) AND standalone decoupled frontend support (`--web-mode=embedded|external|api-only`, `MEOWPAN_WEB_DIST`, `VITE_API_BASE_URL`, `MEOWPAN_COOKIE_SAMESITE=none`).
  3. MD3 motion (instant theme switching without an overlay, global `.md-ripple-wave` ripple, `.md-view-enter` + `.md-stagger` view/card transitions, `.cv-overlay-enter`, smooth desktop `#inspector.inspector-collapsed` & directional `--insp-dir` tab slides, toast/modal transitions, all honoring `prefers-reduced-motion`).
  4. Oracle Cloud Infrastructure (OCI US-West `us-sanjose-1` / `us-phoenix-1`) multi-arch deployment (`linux/arm64` Ampere A1 & `linux/amd64`): `Dockerfile`, `docker-compose.oci.yml`, `deploy/oci/Caddyfile`, `meowpan.service`, `install-oci.sh` (OS iptables 80/443 unlock), `nginx-standalone-frontend.conf`, `.env.oci.example`, `deploy/oci/README.md`, `.github/workflows/release.yml`.
  5. Backend V2 (2026-12-16): 16 policy drivers in `local_node`, `object_storage` and `cloud_drive`. Legacy /drive routes require admin. Public login providers are Google, GitHub and Entra; database settings override environment credentials without restart.
  6. Frontend V2 (2026-12-16): stage 2 integrated per `api/v2-upgrade.md`. Storage is administrator-managed at `/admin/storages`; login providers live in `/admin/settings` and billing in `/admin/billing`. `/profile` includes security, API tokens, WebDAV, stats and events. Prices are CNY cents, quotas use decimal GB/TB; seed packs await pricing. Payment is simulated; magnet payloads stay on Aria2.

## Architecture & Key Entrypoints
- **OpenAPI 3.1 Contract**: `api/openapi.yaml` (140/140 `/api/v1` operations in 100% route parity with Go handlers, compiled into single binary via `server/web/openapi.go`, verified by `scripts/check-openapi.mjs`). Stage 2 added `POST /auth/change-password` alongside the existing password PATCH and enabled `avatar_text` in `PATCH /auth/me`.
- **Admin console (2026-12-16)**: `app/src/pages/admin/` is the lazy standalone `/admin` shell with 11 modules. `AdminGate` waits for bootstrap, redirects guests through a validated local path and denies non-admin roles before mounting data components. The original 38 operations use `api.admin` in `app/src/lib/api.ts` per `api/admin-console.md`; users are paginated. Trash keeps quota until permanent deletion.
- **Appearance (2026-12-16)**: `app/index.html` resolves the first paint; `app/src/lib/appearance.ts` and `store.tsx` sync `meowpan_prefs_v1` (legacy `meowpan_ui_prefs_v1`), system theme changes, tabs and account preferences via `PATCH /auth/me`. The topbar is the only workspace storage switcher.
- **Database**: `server/internal/db/db.go` applies ordered embedded migrations tracked in `schema_migrations`. Both 002 scripts add group permissions and `system_settings`. The paired 003_complete_netdisk.sql migrations add security, direct links and billing grants; active settings and provider switches are resolved in `server/internal/db/settings.go`.
- **Build & Packaging**:
  - `npm run check` / `npm run check:fix`: unified Prettier, ESLint, `tsc -b`, `gofmt`, `go vet`, OpenAPI parity, Go tests.
  - `npm run build:all` / `npm run build:oci:arm64` / `npm run build:oci:amd64` / `npm run build:api-only`: powered by `scripts/build-release.mjs`.
- **GitHub Repository**: `https://github.com/znc15/MeowPan` (created & pushed in logical Conventional Commit batches with `.githooks/` enabled).

- **V2 verification**: `server/cmd/meowpan/upgrade_test.go` covers the composed HTTP service. SQLite legacy upgrade and PostgreSQL SQL replay + pgx journey (isolated PGlite) passed. Cloud and RPC counterparts were HTTP fixtures.
- **V2 UI verification (2026-12-16)**: checks and production build passed. Chromium against isolated SQLite exercised role gates, MFA login, tokens, WebDAV accounts, local policy creation, billing, HTTP download via SSE, directory upload, ZIP, text versions and direct links. `app/src/lib/storageCallback.ts` strips the OAuth return query before bootstrap; only non-secret wizard fields are saved in sessionStorage. One-time API/DAV credentials stay in the active dialog.

## Remaining External Production Verification
- Real PostgreSQL 15+ multi-instance deployment & backup/restore drill (`MEOWPAN_DATABASE_URL=postgres://...`, `MEOWPAN_ENV=production`, `MEOWPAN_MASTER_KEY`).
- Real OCI Object Storage / S3 / OSS / COS / R2 / Upyun / WebDAV endpoints & real Google / OneDrive / Dropbox / Box / Yandex OAuth credentials.

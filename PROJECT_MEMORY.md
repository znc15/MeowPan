# MeowPan Project Memory

Last Updated: 2026-12-15

## Goal & Scope
- Deliver MeowPan (Cloudreve-like netdisk + multi-cloud drive authorized workspaces) aligned with `MeowPan-Design-Plan.md` plus V2 enhancements:
  1. First registered user automatically becomes system admin (both password registration and first OAuth login, serialized via Postgres advisory lock / SQLite tx; fresh instances start with 0 users and `needs_setup: true`).
  2. Cloudreve-style single-binary embedded SPA (`-tags embedweb`, `server/web/embed.go`) AND standalone decoupled frontend support (`--web-mode=embedded|external|api-only`, `MEOWPAN_WEB_DIST`, `VITE_API_BASE_URL`, `MEOWPAN_COOKIE_SAMESITE=none`).
  3. Full prototype MD3 animation parity (`#theme-wipe-overlay` diagonal sweep, global `.md-ripple-wave` ripple, `.md-view-enter` + `.md-stagger` view/card transitions, `.cv-overlay-enter`, smooth desktop `#inspector.inspector-collapsed` & directional `--insp-dir` tab slides, toast/modal transitions, all honoring `prefers-reduced-motion`).
  4. Oracle Cloud Infrastructure (OCI US-West `us-sanjose-1` / `us-phoenix-1`) multi-arch deployment (`linux/arm64` Ampere A1 & `linux/amd64`): `Dockerfile`, `docker-compose.oci.yml`, `deploy/oci/Caddyfile`, `meowpan.service`, `install-oci.sh` (OS iptables 80/443 unlock), `nginx-standalone-frontend.conf`, `.env.oci.example`, `deploy/oci/README.md`, `.github/workflows/release.yml`.
  5. Complete Cloudreve 12-driver storage policy matrix (`local`, `s3`/OCI S3, `oss`, `cos`, `obs`, `r2`, `b2`, `qiniu`, `upyun`, `remote`, `webdav`, `onedrive` + Admin CRUD) AND 6 external cloud drive workspaces (`google_drive`, `onedrive`, `dropbox`, `box`, `yandex_disk`, `webdav_drive`).

## Architecture & Key Entrypoints
- **OpenAPI 3.1 Contract**: `api/openapi.yaml` (70/70 `/api/v1` operations in 100% route parity with Go handlers, compiled into single binary via `server/web/openapi.go`, verified by `scripts/check-openapi.mjs`).
- **Build & Packaging**:
  - `npm run check` / `npm run check:fix`: unified Prettier, ESLint, `tsc -b`, `gofmt`, `go vet`, OpenAPI 70/70 parity, Go tests.
  - `npm run build:all` / `npm run build:oci:arm64` / `npm run build:oci:amd64` / `npm run build:api-only`: powered by `scripts/build-release.mjs`.
- **GitHub Repository**: `https://github.com/znc15/MeowPan` (created & pushed in logical Conventional Commit batches with `.githooks/` enabled).

## Remaining External Production Verification
- Real PostgreSQL 15+ multi-instance deployment & backup/restore drill (`MEOWPAN_DATABASE_URL=postgres://...`, `MEOWPAN_ENV=production`, `MEOWPAN_MASTER_KEY`).
- Real OCI Object Storage / S3 / OSS / COS / R2 / Upyun / WebDAV endpoints & real Google / OneDrive / Dropbox / Box / Yandex OAuth credentials.

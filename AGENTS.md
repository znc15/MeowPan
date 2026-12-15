# MeowPan Project Rules & Engineering Guide

## Architecture
- **Frontend (`app/`)**: Vite 6 + React 19 + TypeScript + Tailwind CSS 3.4.17 + Lucide React 0.460.0.
  - Base Material Design 3 tokens live in `app/src/styles/tokens.css` (do not alter base palette anchors).
  - Semantic status colors (success/warn/error/info) live in `app/src/styles/radix-semantic.css` using Radix UI Colors.
  - Unified API client in `app/src/lib/api.ts`; application state & URL sync in `app/src/lib/store.tsx`.
- **Backend (`server/`)**: Go standard HTTP (`net/http`), dual PostgreSQL (`pgx/v5/stdlib`) + embedded pure-Go SQLite (`modernc.org/sqlite`), single binary supporting `--role=all|api|worker`.
  - Contract source of truth: `api/openapi.yaml` (OpenAPI 3.1, `/api/v1` prefix, `lower_snake_case`, decimal integer byte strings, RFC 3339 UTC timestamps, signed cursor pagination, unified error envelope).
  - Storage drivers: `LocalDriver` + AWS SigV4 `S3Driver` behind `domain.StorageRegistry`.
  - OAuth2/OIDC + Google Drive v3: `drive.file` least-privilege scope, AES-256-GCM envelope-encrypted token vault, singleflight token refresh, disconnect-blocks-local-first state machine.

## Verification Commands
- Full read-only check (format, lint, typecheck, gofmt, go vet, OpenAPI contract, Go race tests):
  ```bash
  npm run check
  ```
- Format & auto-fix then verify:
  ```bash
  npm run check:fix
  ```
- Local full-stack run:
  ```bash
  npm run dev:server   # Go API + worker on http://127.0.0.1:8080
  npm run dev:web      # Vite dev server on http://localhost:5183 (proxies /api, /oauth, /metrics)
  ```

## Conventions
- Conventional Commits enforced via `.githooks/commit-msg` (`feat|fix|refactor|test|docs|ci|chore(scope): subject`).
- Never log secrets, tokens, cookies, extraction codes, or signed URLs.
- UI copy uses spacing or `/` instead of middle dot `·`, avoids filler rule text, and distinguishes `null` / "暂无数据" from `0`.

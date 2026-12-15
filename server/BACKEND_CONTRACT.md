# MeowPan Backend Implementation Contract

Reference spec: `K:\MeowPan\MeowPan-Design-Plan.md` (Sections 2.5, 4, 5, 7, 8) and `K:\MeowPan\api\openapi.yaml`.

## Shared Packages (Read-Only for Parallel Workers)
- `github.com/meowpan/server/internal/config`
- `github.com/meowpan/server/internal/domain` (`types.go` + `contracts.go`)
- `github.com/meowpan/server/internal/db` (always use `database.Exec/Query/QueryRow/WithTx` with `?` placeholders so both SQLite and PostgreSQL work identically!)
- `github.com/meowpan/server/internal/httpwrap` (`WriteJSON`, `WriteList`, `WriteNoContent`, `WriteError`, `DecodeJSON`, `EncodeCursor`, `DecodeCursor`, `HashScope`, `CheckIdempotency`, `SaveIdempotency`, `ReadBodyAndRestore`, `ValidateOrigin`, `RequestID`, `TraceID`, `Metrics`)

## Strict Rules
1. Do NOT modify files outside your assigned package(s), and do NOT modify `go.mod`, `internal/config`, `internal/domain`, `internal/db`, `internal/httpwrap`, or `migrations/`.
2. Use Go standard library `net/http` (Go 1.22+ pattern routing like `POST /api/v1/auth/login`, `r.PathValue("id")`).
3. Every response MUST conform to Section 4.3:
   - Success item: `httpwrap.WriteJSON(w, r, status, data)`
   - Success list: `httpwrap.WriteList(w, r, status, data, page)`
   - Error: `httpwrap.WriteError(w, r, apiErr)` using exact codes in `domain.Code*`
   - Byte counts in JSON: decimal integer strings (`domain.FormatBytesString`)
   - Timestamps: RFC 3339 UTC (`domain.NowUTC()`)
4. Zero secrets in logs/responses (never log passwords, tokens, cookies, extract codes, signed URLs, or verifier strings).
5. Write thorough `*_test.go` tests using `db.Open(":memory:")` + `Migrate` + `SeedDefaults` and verify `go test -race ./...` passes cleanly for your package(s)!

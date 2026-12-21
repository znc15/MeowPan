package httpwrap

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type ctxKey string

const (
	ctxKeyRequestID ctxKey = "request_id"
	ctxKeyTraceID   ctxKey = "trace_id"
)

// Metrics tracks live latency samples, request counts, and 5xx errors for Admin Monitoring & /metrics.
type Metrics struct {
	mu           sync.Mutex
	totalReqs    atomic.Int64
	error5xxReqs atomic.Int64
	latenciesMs  []int64
	maxSamples   int
	statusCounts map[int]int64
	cache        atomic.Pointer[cache.Cache]
}

// UseCache attaches the two-tier cache so /metrics exports cache hit/miss/error counters.
func (m *Metrics) UseCache(c *cache.Cache) {
	if m == nil {
		return
	}
	m.cache.Store(c)
}

func NewMetrics() *Metrics {
	return &Metrics{
		maxSamples:   2048,
		statusCounts: make(map[int]int64),
	}
}

func (m *Metrics) Observe(status int, durMs int64) {
	m.totalReqs.Add(1)
	if status >= 500 {
		m.error5xxReqs.Add(1)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusCounts[status]++
	if len(m.latenciesMs) >= m.maxSamples {
		copy(m.latenciesMs, m.latenciesMs[1:])
		m.latenciesMs[len(m.latenciesMs)-1] = durMs
	} else {
		m.latenciesMs = append(m.latenciesMs, durMs)
	}
}

// Snapshot returns P95 latency ms, error rate (0..1), and total request count.
func (m *Metrics) Snapshot() (p95Ms float64, errorRate float64, total int64, err5xx int64) {
	total = m.totalReqs.Load()
	err5xx = m.error5xxReqs.Load()
	if total > 0 {
		errorRate = float64(err5xx) / float64(total)
	}
	m.mu.Lock()
	samples := make([]int64, len(m.latenciesMs))
	copy(samples, m.latenciesMs)
	m.mu.Unlock()
	if len(samples) == 0 {
		return 0, errorRate, total, err5xx
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	idx := int(float64(len(samples)-1) * 0.95)
	return float64(samples[idx]), errorRate, total, err5xx
}

// RenderPrometheus outputs Prometheus text exposition format without high-cardinality labels.
func (m *Metrics) RenderPrometheus(w http.ResponseWriter, _ *http.Request) {
	p95, errRate, total, err5xx := m.Snapshot()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = fmt.Fprintf(w, "# HELP meowpan_http_requests_total Total HTTP requests handled.\n# TYPE meowpan_http_requests_total counter\nmeowpan_http_requests_total %d\n", total)
	_, _ = fmt.Fprintf(w, "# HELP meowpan_http_errors_5xx_total Total HTTP 5xx responses.\n# TYPE meowpan_http_errors_5xx_total counter\nmeowpan_http_errors_5xx_total %d\n", err5xx)
	_, _ = fmt.Fprintf(w, "# HELP meowpan_http_request_latency_p95_ms HTTP P95 request latency in milliseconds.\n# TYPE meowpan_http_request_latency_p95_ms gauge\nmeowpan_http_request_latency_p95_ms %.2f\n", p95)
	_, _ = fmt.Fprintf(w, "# HELP meowpan_http_error_rate HTTP 5xx error ratio.\n# TYPE meowpan_http_error_rate gauge\nmeowpan_http_error_rate %.6f\n", errRate)
	var st cache.Stats
	if c := m.cache.Load(); c != nil {
		st = c.Stats()
	}
	_, _ = fmt.Fprintf(w, "# HELP meowpan_cache_hits_total Total cache hits by tier.\n# TYPE meowpan_cache_hits_total counter\nmeowpan_cache_hits_total{tier=\"l1\"} %d\nmeowpan_cache_hits_total{tier=\"l2\"} %d\n", st.L1Hits, st.L2Hits)
	_, _ = fmt.Fprintf(w, "# HELP meowpan_cache_misses_total Total cache misses.\n# TYPE meowpan_cache_misses_total counter\nmeowpan_cache_misses_total %d\n", st.Misses)
	_, _ = fmt.Fprintf(w, "# HELP meowpan_cache_redis_errors_total Total Redis cache errors.\n# TYPE meowpan_cache_redis_errors_total counter\nmeowpan_cache_redis_errors_total %d\n", st.RedisErrors)
}

// Logger returns a structured JSON logger writing to stdout.
func NewLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// RequestID retrieves request_id from context.
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok && v != "" {
		return v
	}
	return "req-" + uuid.NewString()
}

// TraceID retrieves trace_id from context.
func TraceID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyTraceID).(string); ok && v != "" {
		return v
	}
	return ""
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Middleware attaches X-Request-Id, security headers, origin checks, logging, and metrics.
func Middleware(logger *slog.Logger, metrics *Metrics, allowedOrigins []string, trustedProxy string) func(http.Handler) http.Handler {
	proxy, _ := netip.ParseAddr(trustedProxy)
	originSet := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		originSet[strings.TrimRight(o, "/")] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		// Compression wraps the handler once; the per-request writer decides
		// from the actual status and Content-Type whether to compress.
		compressed := Compress(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
			if reqID == "" || len(reqID) > 128 {
				reqID = "req-" + uuid.NewString()
			}
			traceID := strings.TrimSpace(r.Header.Get("X-Trace-Id"))
			if traceID == "" {
				traceID = strings.ReplaceAll(uuid.NewString(), "-", "")
			}

			w.Header().Set("X-Request-Id", reqID)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

			// CORS handling for explicitly allowed origins
			origin := strings.TrimRight(r.Header.Get("Origin"), "/")
			if origin != "" {
				if _, ok := originSet[origin]; ok {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Access-Control-Allow-Credentials", "true")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token, X-Request-Id, If-Match, If-Range, Range, Idempotency-Key, X-Upload-Batch")
					w.Header().Set("Access-Control-Expose-Headers", "Content-Range, Accept-Ranges, ETag")
					w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
					w.Header().Set("Vary", "Origin")
				}
			}
			if r.Method == http.MethodOptions && !strings.HasPrefix(r.URL.Path, "/dav/") {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			ctx := context.WithValue(r.Context(), ctxKeyRequestID, reqID)
			ctx = context.WithValue(ctx, ctxKeyTraceID, traceID)
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			request := r.WithContext(ctx)
			// Authentication and share limits use the client address, not the local reverse proxy.
			if proxy.IsValid() {
				if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && peer.Addr().Unmap() == proxy.Unmap() {
					if client, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
						request.RemoteAddr = netip.AddrPortFrom(client, 0).String()
					}
				}
			}
			compressed.ServeHTTP(rec, request)

			durMs := time.Since(start).Milliseconds()
			if metrics != nil {
				metrics.Observe(rec.status, durMs)
			}
			if logger != nil {
				// Redact sensitive share tokens in URL path and never log query strings (P0-02).
				logger.Info("http_request",
					"timestamp", time.Now().UTC().Format(time.RFC3339Nano),
					"service", "api",
					"method", r.Method,
					"path", sanitizeLogPath(r.URL.Path),
					"status", rec.status,
					"duration_ms", durMs,
					"request_id", reqID,
					"trace_id", traceID,
				)
			}
		})
	}
}

// sanitizeLogPath masks bearer share tokens in public share paths so they never enter logs (P0-02).
func sanitizeLogPath(p string) string {
	if strings.HasPrefix(p, "/d/") {
		return "/d/[REDACTED]"
	}
	const prefix = "/api/v1/public/shares/"
	if strings.HasPrefix(p, prefix) {
		rest := strings.TrimPrefix(p, prefix)
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			return prefix + "[REDACTED]" + rest[idx:]
		}
		return prefix + "[REDACTED]"
	}
	if strings.HasPrefix(p, "/s/") {
		return "/s/[REDACTED]"
	}
	return p
}

// ValidateOrigin ensures browser requests with Origin/Referer originate ONLY from an explicitly allowed Origin (P0-04).
func ValidateOrigin(r *http.Request, allowedOrigins []string) bool {
	origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
	if origin == "" {
		ref := strings.TrimSpace(r.Header.Get("Referer"))
		if ref == "" {
			// Non-browser API/test clients without Origin or Referer
			return true
		}
		u, err := url.Parse(ref)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return false
		}
		origin = u.Scheme + "://" + u.Host
	}
	for _, allowed := range allowedOrigins {
		if strings.EqualFold(strings.TrimRight(allowed, "/"), origin) {
			return true
		}
	}
	return false
}

// RequireOrigin enforces Origin validation on public mutating routes (P0-04).
func RequireOrigin(allowedOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
				if !ValidateOrigin(r, allowedOrigins) {
					WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "请求来源未获授权", false))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// WriteJSON writes a standard success response `{ "data": ..., "request_id": ... }`.
func WriteJSON(w http.ResponseWriter, r *http.Request, status int, data any) {
	reqID := RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", reqID)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"data":       data,
		"request_id": reqID,
	})
}

// WriteList writes a paginated success response `{ "data": [...], "page": {...}, "request_id": ... }`.
func WriteList(w http.ResponseWriter, r *http.Request, status int, data any, page domain.PageMeta) {
	reqID := RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", reqID)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"data":       data,
		"page":       page,
		"request_id": reqID,
	})
}

// WriteNoContent writes 204 No Content with X-Request-Id header only.
func WriteNoContent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Request-Id", RequestID(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

// WriteError writes the unified error envelope per Section 4.3.
func WriteError(w http.ResponseWriter, r *http.Request, err *domain.APIError) {
	if err == nil {
		err = domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "服务器内部错误", true)
	}
	reqID := RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Request-Id", reqID)
	if err.RetryAfterSeconds != nil && *err.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(*err.RetryAfterSeconds))
	}
	if err.HTTPStatus == http.StatusBadRequest && len(err.FieldErrors) == 0 {
		copyErr := *err
		copyErr.FieldErrors = map[string]string{"request": err.Message}
		err = &copyErr
	}
	status := err.HTTPStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"request_id": reqID,
		"error":      err,
	})
}

// DecodeJSON decodes up to 2 MiB JSON body into dst, rejecting oversize or trailing data (P2-02).
func DecodeJSON(r *http.Request, dst any) *domain.APIError {
	defer func() { _ = r.Body.Close() }()
	const maxBody = 2 * 1024 * 1024
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体读取失败", false)
	}
	if len(raw) > maxBody {
		return domain.NewAPIError(http.StatusRequestEntityTooLarge, domain.CodeInvalidArgument, "请求体超出大小限制", false)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体不能为空", false)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求参数格式无效", false)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "请求体包含多余内容", false)
	}
	return nil
}

// CursorPayload holds signed pagination state bound to user, scope, sort, and filters per Section 4.3.
type CursorPayload struct {
	UserID     string `json:"u"`
	ScopeHash  string `json:"s"`
	Offset     int    `json:"o"`
	BeforeTime string `json:"t,omitempty"`
	BeforeID   string `json:"i,omitempty"`
	ExpiresAt  int64  `json:"e"`
}

// EncodeCursor signs and encodes a pagination cursor valid for 30 minutes.
func EncodeCursor(secret []byte, userID, scopeHash string, offset int) string {
	return EncodePosition(secret, CursorPayload{UserID: userID, ScopeHash: scopeHash, Offset: offset})
}

func EncodePosition(secret []byte, payload CursorPayload) string {
	payload.ExpiresAt = time.Now().UTC().Add(30 * time.Minute).Unix()
	raw, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// DecodeCursor verifies signature, expiry, user, and scope binding.
func DecodeCursor(secret []byte, token, userID, scopeHash string) (int, *domain.APIError) {
	pos, err := DecodePosition(secret, token, userID, scopeHash)
	return pos.Offset, err
}

func DecodePosition(secret []byte, token, userID, scopeHash string) (CursorPayload, *domain.APIError) {
	if strings.TrimSpace(token) == "" {
		return CursorPayload{}, nil
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return CursorPayload{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeCursorExpired, "分页游标无效或已过期，请刷新列表", false)
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	sig, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		return CursorPayload{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeCursorExpired, "分页游标无效或已过期，请刷新列表", false)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return CursorPayload{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeCursorExpired, "分页游标签名无效，请刷新列表", false)
	}
	var payload CursorPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return CursorPayload{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeCursorExpired, "分页游标解析失败，请刷新列表", false)
	}
	if time.Now().UTC().Unix() > payload.ExpiresAt || payload.UserID != userID || payload.ScopeHash != scopeHash || payload.Offset < 0 {
		return CursorPayload{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeCursorExpired, "分页游标已过期或筛选条件已变更，请重新加载", false)
	}
	return payload, nil
}

// HashScope deterministically hashes structured query filter/sort parameters for cursor binding (P2-03).
func HashScope(parts ...string) string {
	encoded, _ := json.Marshal(parts)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:12])
}

// CheckIdempotency checks Idempotency-Key (24h dedup; 409 on same key + different payload hash).
// Returns (cachedStatus, cachedBody, found, apiErr).
func CheckIdempotency(ctx context.Context, database *db.DB, actorID, method, path, idemKey string, body []byte) (int, []byte, bool, *domain.APIError) {
	idemKey = strings.TrimSpace(idemKey)
	if idemKey == "" {
		return 0, nil, false, nil
	}
	sum := sha256.Sum256(body)
	reqHash := hex.EncodeToString(sum[:])

	var savedHash string
	var statusCode int
	var respBody string
	var expiresStr string
	err := database.QueryRow(ctx, `
		SELECT request_hash, status_code, response_body, expires_at
		FROM idempotency_keys
		WHERE idem_key = ? AND actor_id = ? AND method = ? AND path = ?
	`, idemKey, actorID, method, path).Scan(&savedHash, &statusCode, &respBody, &expiresStr)
	if err == sql.ErrNoRows {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "幂等记录查询失败", true)
	}
	if exp, parseErr := time.Parse(time.RFC3339Nano, expiresStr); parseErr == nil && time.Now().UTC().After(exp) {
		_, _ = database.Exec(ctx, `DELETE FROM idempotency_keys WHERE idem_key = ? AND actor_id = ? AND method = ? AND path = ?`, idemKey, actorID, method, path)
		return 0, nil, false, nil
	}
	if savedHash != reqHash {
		return 0, nil, false, domain.NewAPIError(http.StatusConflict, domain.CodeIdempotencyClash, "幂等键已被其他请求参数使用", false)
	}
	return statusCode, []byte(respBody), true, nil
}

// SaveIdempotency records the serialized response for 24 hours.
func SaveIdempotency(ctx context.Context, database interface {
	Exec(context.Context, string, ...any) (sql.Result, error)
}, actorID, method, path, idemKey string, reqBody []byte, statusCode int, respBody []byte) error {
	idemKey = strings.TrimSpace(idemKey)
	if idemKey == "" {
		return nil
	}
	sum := sha256.Sum256(reqBody)
	reqHash := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour).Format(time.RFC3339Nano)
	return db.Changed(database.Exec(ctx, `
		INSERT INTO idempotency_keys (idem_key, actor_id, method, path, request_hash, status_code, response_body, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(idem_key, actor_id, method, path) DO NOTHING
	`, idemKey, actorID, method, path, reqHash, statusCode, string(respBody), exp, now.Format(time.RFC3339Nano)))
}

// ReadBodyAndRestore reads body bytes (max 2 MiB) and restores r.Body so handlers can decode JSON normally.
func ReadBodyAndRestore(r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return raw, nil
}

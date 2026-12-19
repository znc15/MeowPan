package domain

import (
	"context"
	"io"
	"net/http"
	"time"
)

type principalCtxKey struct{}

// Principal represents the authenticated actor extracted from session cookie.
type Principal struct {
	TokenScope string
	UserID     string
	Email      string
	Name       string
	Role       string
	GroupID    string
	SessionID  string
	CSRFToken  string
	LastAuthAt time.Time
}

// ContextWithPrincipal stores Principal in context.
func ContextWithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalCtxKey{}, p)
}

// PrincipalFromContext retrieves Principal from context (nil if unauthenticated).
func PrincipalFromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalCtxKey{}).(*Principal)
	return p
}

// AuthService defines the cross-module contract implemented by internal/auth.
type AuthService interface {
	// Middleware authenticates session cookie, enforces idle/abs TTL, and injects Principal.
	RequireAuth(next http.Handler) http.Handler
	// OptionalAuth attaches Principal when a valid session cookie is present.
	OptionalAuth(next http.Handler) http.Handler
	// RequireRole checks that authenticated Principal has one of allowed roles.
	RequireRole(roles ...string) func(http.Handler) http.Handler
	// RequireCSRF validates Origin header + X-CSRF-Token on mutating requests.
	RequireCSRF(next http.Handler) http.Handler
	// VerifyRecentAuth checks if Principal re-authenticated within maxAge.
	VerifyRecentAuth(p *Principal, maxAge time.Duration) bool
	// CreateSessionForUser issues a new rotated session cookie & returns (sessionID, csrfToken, error).
	CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error)
	// GetUserByID loads a full User DTO.
	GetUserByID(ctx context.Context, userID string) (*User, *APIError)
	// ReserveQuota atomically reserves bytes keyed by operationID (idempotent).
	ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *APIError
	// CommitQuota atomically moves reserved bytes into used bytes (idempotent).
	CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *APIError
	// ReleaseQuota releases reserved bytes on cancel/expiry (idempotent).
	ReleaseQuota(ctx context.Context, userID, operationID string) *APIError
	// AdjustUsedQuota increments or decrements quota_used_bytes (e.g. copy or permanent purge).
	AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *APIError
}

// DriverCapabilities describes supported operations on a storage backend.
type DriverCapabilities struct {
	Multipart  bool `json:"multipart"`
	Range      bool `json:"range"`
	Copy       bool `json:"copy"`
	Presign    bool `json:"presign"`
	StreamRead bool `json:"stream_read"`
	Delete     bool `json:"delete"`
	Probe      bool `json:"probe"`
}

// CompletedPart identifies a single uploaded part for multipart completion.
type CompletedPart struct {
	PartNo    int
	ETag      string
	SizeBytes int64
	SHA256    string
}

// ObjectMeta holds finalized object metadata returned by a storage driver.
type ObjectMeta struct {
	StorageKey string
	SizeBytes  int64
	ETag       string
	SHA256     string
}

// ProbeResult reports live storage backend health and latency.
type ProbeResult struct {
	PolicyID  string `json:"policy_id"`
	Driver    string `json:"driver"`
	Healthy   bool   `json:"healthy"`
	LatencyMs int64  `json:"latency_ms"`
	Message   string `json:"message,omitempty"`
	CheckedAt string `json:"checked_at"`
}

// StorageDriver defines the unified storage contract per Section 4.2.
type StorageDriver interface {
	Kind() string
	Capabilities() DriverCapabilities
	InitMultipart(ctx context.Context, storageKey, mimeType string) (driverUploadID string, err error)
	PutPart(ctx context.Context, storageKey, driverUploadID string, partNo int, r io.Reader, size int64) (etag string, sha256Hex string, written int64, err error)
	CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []CompletedPart) (*ObjectMeta, error)
	AbortMultipart(ctx context.Context, storageKey, driverUploadID string) error
	PutObject(ctx context.Context, storageKey, mimeType string, r io.Reader, size int64) (*ObjectMeta, error)
	OpenRange(ctx context.Context, storageKey string, offset, length int64) (rc io.ReadCloser, totalSize int64, err error)
	CopyObject(ctx context.Context, srcKey, dstKey string) (*ObjectMeta, error)
	DeleteObject(ctx context.Context, storageKey string) error
	PresignGet(ctx context.Context, storageKey string, ttl time.Duration) (string, error)
	Probe(ctx context.Context) (latencyMs int64, err error)
}

// StorageRegistry resolves StorageDrivers for configured policies.
type StorageRegistry interface {
	DriverForPolicy(ctx context.Context, policyID string) (StorageDriver, *StoragePolicyInfo, *APIError)
	ListPolicies(ctx context.Context) ([]StoragePolicyInfo, *APIError)
	ProbePolicy(ctx context.Context, policyID string) (*ProbeResult, *APIError)
}

// DriverForIO skips quota aggregation when a caller only needs a live driver.
func DriverForIO(ctx context.Context, registry StorageRegistry, id string) (StorageDriver, *APIError) {
	if r, ok := registry.(interface {
		DriverForIO(context.Context, string) (StorageDriver, *APIError)
	}); ok {
		return r.DriverForIO(ctx, id)
	}
	driver, _, ae := registry.DriverForPolicy(ctx, id)
	return driver, ae
}

// JobEnqueuer allows modules to enqueue asynchronous jobs into the PostgreSQL/SQLite job table.
type JobEnqueuer interface {
	Enqueue(ctx context.Context, userID, kind string, payload map[string]any, requestID string) (string, error)
}

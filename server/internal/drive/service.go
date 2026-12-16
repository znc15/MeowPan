package drive

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/oauth"
)

// Service implements Google Drive token management, the M3 action table,
// retry/rate limiting, and the disconnect state machine.
type Service struct {
	db         *db.DB
	cfg        *config.Config
	authSvc    domain.AuthService
	vault      *oauth.Vault
	jobs       domain.JobEnqueuer
	httpClient *http.Client

	// Tunables (override in tests before issuing requests).
	RetryBase         time.Duration
	RetryMax          time.Duration
	MaxRetries        int
	RefreshSkew       time.Duration
	MaxConcurrency    int
	RateLimitPerSec   float64
	RateBurst         int
	UploadChunkSize   int64
	MaxRevokeAttempts int

	mu        sync.Mutex
	connLocks map[string]*sync.Mutex
	connSems  map[string]chan struct{}
	bucket    *tokenBucket
}

// NewService constructs a Drive service.
func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, vault *oauth.Vault, jobs domain.JobEnqueuer, httpClient *http.Client) *Service {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	s := &Service{
		db:                database,
		cfg:               cfg,
		authSvc:           authSvc,
		vault:             vault,
		jobs:              jobs,
		httpClient:        httpClient,
		RetryBase:         time.Second,
		RetryMax:          32 * time.Second,
		MaxRetries:        5,
		RefreshSkew:       120 * time.Second,
		MaxConcurrency:    3,
		RateLimitPerSec:   20,
		RateBurst:         50,
		MaxRevokeAttempts: 5,
		connLocks:         make(map[string]*sync.Mutex),
		connSems:          make(map[string]chan struct{}),
	}
	s.bucket = newTokenBucket(20, 50)
	return s
}

// RegisterRoutes registers all Drive HTTP endpoints.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/drive/providers", s.requireAuth(s.handleListProviders))
	mux.Handle("GET /api/v1/drive/connections", s.requireAuth(s.handleListConnections))
	mux.Handle("POST /api/v1/drive/connections/webdav", s.requireCSRF(s.handleCreateWebDAVConnection))
	mux.Handle("POST /api/v1/drive/connections/{id}/disconnect", s.requireCSRF(s.handleDisconnect))
	mux.Handle("POST /api/v1/drive/connections/{id}/picker-token", s.requireCSRF(s.handlePickerToken))
	mux.Handle("POST /api/v1/drive/connections/{id}/picker-items", s.requireCSRF(s.handlePickerItems))
	mux.Handle("GET /api/v1/drive/connections/{id}/files", s.requireAuth(s.handleListFiles))
	mux.Handle("POST /api/v1/drive/connections/{id}/folders", s.requireCSRF(s.handleCreateFolder))
	mux.Handle("POST /api/v1/drive/connections/{id}/upload", s.requireCSRF(s.handleUpload))
	mux.Handle("GET /api/v1/drive/connections/{id}/files/{file_id}/download", s.requireAuth(s.handleDownload))
	mux.Handle("PATCH /api/v1/drive/connections/{id}/files/{file_id}", s.requireCSRF(s.handleUpdateFile))
	mux.Handle("POST /api/v1/drive/connections/{id}/files/{file_id}/copy", s.requireCSRF(s.handleCopyFile))
	mux.Handle("DELETE /api/v1/drive/connections/{id}/files/{file_id}", s.requireCSRF(s.handleDeleteFile))
	mux.Handle("GET /api/v1/drive/connections/{id}/quota", s.requireAuth(s.handleQuota))
}

func (s *Service) requireAuth(h http.HandlerFunc) http.Handler {
	if s.authSvc == nil {
		return h
	}
	return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin)(h))
}

func (s *Service) requireCSRF(h http.HandlerFunc) http.Handler {
	if s.authSvc == nil {
		return h
	}
	return s.authSvc.RequireAuth(s.authSvc.RequireRole(domain.RoleAdmin)(s.authSvc.RequireCSRF(h)))
}

type connection struct {
	ID                string
	UserID            string
	ProviderKey       string
	RemoteSubject     string
	RemoteEmail       string
	RemoteName        string
	ScopesJSON        string
	Status            string
	TokenCiphertext   string
	TokenNonce        string
	WrappedDEK        string
	KeyVersion        string
	RecordVersion     int
	AccessExpiresAt   sql.NullString
	RefreshLeaseUntil sql.NullString
	RevokeAttempts    int
	LastErrorCode     string
	CreatedAt         string
	UpdatedAt         string
}

const connectionColumns = `id, user_id, provider_key, remote_subject, remote_email, remote_name, scopes_json,
	status, token_ciphertext, token_nonce, wrapped_dek, key_version, record_version,
	access_expires_at, refresh_lease_until, revoke_attempts, last_error_code, created_at, updated_at`

func scanConnection(scanner interface{ Scan(dest ...any) error }) (*connection, error) {
	var c connection
	err := scanner.Scan(
		&c.ID, &c.UserID, &c.ProviderKey, &c.RemoteSubject, &c.RemoteEmail, &c.RemoteName, &c.ScopesJSON,
		&c.Status, &c.TokenCiphertext, &c.TokenNonce, &c.WrappedDEK, &c.KeyVersion, &c.RecordVersion,
		&c.AccessExpiresAt, &c.RefreshLeaseUntil, &c.RevokeAttempts, &c.LastErrorCode, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Service) loadConnectionByID(ctx context.Context, id string) (*connection, error) {
	row := s.db.QueryRow(ctx, `SELECT `+connectionColumns+` FROM cloud_connections WHERE id = ?`, id)
	return scanConnection(row)
}

func (s *Service) getOwnedConnection(ctx context.Context, r *http.Request) (*connection, *domain.APIError) {
	principal := domain.PrincipalFromContext(ctx)
	if principal == nil || principal.UserID == "" {
		return nil, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "请先登录", false)
	}
	id := r.PathValue("id")
	conn, err := s.loadConnectionByID(ctx, id)
	if err == sql.ErrNoRows {
		return nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	if err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
	}
	if conn.UserID != principal.UserID {
		return nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	// Disconnect stays accessible even when this provider is administratively disabled.
	if r.Pattern != "POST /api/v1/drive/connections/{id}/disconnect" {
		allowed, err := db.DriveAllowed(ctx, s.db, s.cfg, conn.ProviderKey, principal.UserID)
		if err != nil {
			return nil, domain.NewAPIError(500, domain.CodeInternalError, "读取云盘设置失败", true)
		}
		if !allowed {
			return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "此云盘接入已停用", false)
		}
	}
	return conn, nil
}

func (c *connection) scopes() []string {
	var out []string
	if err := json.Unmarshal([]byte(c.ScopesJSON), &out); err != nil {
		return []string{}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func (c *connection) toDTO() domain.CloudConnectionDTO {
	dto := domain.CloudConnectionDTO{
		ID:            c.ID,
		ProviderKey:   c.ProviderKey,
		RemoteSubject: c.RemoteSubject,
		RemoteEmail:   c.RemoteEmail,
		RemoteName:    c.RemoteName,
		Scopes:        c.scopes(),
		Status:        c.Status,
		LastErrorCode: c.LastErrorCode,
		CreatedAt:     c.CreatedAt,
		UpdatedAt:     c.UpdatedAt,
	}
	if c.AccessExpiresAt.Valid && c.AccessExpiresAt.String != "" {
		v := c.AccessExpiresAt.String
		dto.AccessExpiresAt = &v
	}
	return dto
}

func connectionBlockedError(conn *connection) *domain.APIError {
	switch conn.Status {
	case domain.ConnConnected:
		return nil
	case domain.ConnDisconnecting:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "该云盘连接正在断开，操作已阻止", false)
	case domain.ConnDisconnected:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "该云盘连接已断开，请重新连接", false)
	case domain.ConnReauthReq:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, providerDisplayName(conn.ProviderKey)+" 授权已失效，请重新连接", false)
	default:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "该云盘连接尚未就绪，请重新连接", false)
	}
}

func (s *Service) ensureConnected(conn *connection) *domain.APIError {
	if conn == nil {
		return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	return connectionBlockedError(conn)
}

func (s *Service) connMutex(connID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.connLocks[connID]
	if !ok {
		m = &sync.Mutex{}
		s.connLocks[connID] = m
	}
	return m
}

func (s *Service) connSemaphore(connID string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	sem, ok := s.connSems[connID]
	limit := s.MaxConcurrency
	if limit <= 0 {
		limit = 3
	}
	if !ok || cap(sem) != limit {
		if !ok {
			sem = make(chan struct{}, limit)
			s.connSems[connID] = sem
		} else {
			// Limit changed before first use; preserve existing if active.
			if len(sem) == 0 {
				sem = make(chan struct{}, limit)
				s.connSems[connID] = sem
			}
		}
	}
	return sem
}

func (s *Service) driveBaseURL() string {
	base := ""
	if s.cfg != nil {
		base = strings.TrimRight(s.cfg.GoogleDrive.DriveAPIBaseURL, "/")
	}
	if base == "" {
		base = "https://www.googleapis.com/drive/v3"
	}
	return base
}

// uploadBaseURL returns the resumable upload endpoint base. It reads the
// configured DriveUploadBaseURL, derives /upload/drive/v3 from DriveAPIBaseURL
// when unset, and defaults to Google's production upload endpoint.
func (s *Service) uploadBaseURL() string {
	if s.cfg != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.cfg.GoogleDrive.DriveUploadBaseURL), "/"); base != "" {
			return base
		}
		if api := strings.TrimRight(strings.TrimSpace(s.cfg.GoogleDrive.DriveAPIBaseURL), "/"); api != "" {
			if strings.HasSuffix(api, "/drive/v3") {
				return strings.TrimSuffix(api, "/drive/v3") + "/upload/drive/v3"
			}
			return api + "/upload/drive/v3"
		}
	}
	return "https://www.googleapis.com/upload/drive/v3"
}

func (s *Service) audit(ctx context.Context, action, actorID, actorRole, targetType, targetID, level string, details map[string]any) {
	if level == "" {
		level = "info"
	}
	s.db.RecordAudit(ctx, domain.AuditEventDTO{
		Level:      level,
		Service:    "drive",
		Action:     action,
		ActorID:    actorID,
		ActorRole:  actorRole,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  httpwrap.RequestID(ctx),
		TraceID:    httpwrap.TraceID(ctx),
		Details:    details,
	})
}

func parseTime(s string) (time.Time, bool) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func escapeDriveQueryValue(v string) string {
	// Escape backslash first, then single quote, per Google Drive query syntax.
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `'`, `\'`)
	return v
}

func (s *Service) providerKeyConfig(ctx context.Context) (clientID, clientSecret, tokenURL, revokeURL string) {
	return s.providerKeyConfigFor(ctx, providerGoogleDrive)
}

// providerKeyConfigFor resolves OAuth client credentials, token endpoint, and
// revoke endpoint for any OAuth-backed drive provider.
func (s *Service) providerKeyConfigFor(ctx context.Context, providerKey string) (clientID, clientSecret, tokenURL, revokeURL string) {
	if s.cfg != nil {
		switch providerKey {
		case providerOneDrive:
			clientID = s.cfg.OneDriveDrive.ClientID
			clientSecret = s.cfg.OneDriveDrive.ClientSecret
			tokenURL = s.cfg.OneDriveDrive.TokenURL
			revokeURL = s.cfg.OneDriveDrive.RevokeURL
		case providerDropbox:
			clientID = s.cfg.DropboxDrive.ClientID
			clientSecret = s.cfg.DropboxDrive.ClientSecret
			tokenURL = s.cfg.DropboxDrive.TokenURL
			revokeURL = s.cfg.DropboxDrive.RevokeURL
		case providerBox:
			clientID = s.cfg.BoxDrive.ClientID
			clientSecret = s.cfg.BoxDrive.ClientSecret
			tokenURL = s.cfg.BoxDrive.TokenURL
			revokeURL = s.cfg.BoxDrive.RevokeURL
		case providerYandexDisk:
			clientID = s.cfg.YandexDrive.ClientID
			clientSecret = s.cfg.YandexDrive.ClientSecret
			tokenURL = s.cfg.YandexDrive.TokenURL
			revokeURL = s.cfg.YandexDrive.RevokeURL
		default:
			clientID = s.cfg.GoogleDrive.ClientID
			clientSecret = s.cfg.GoogleDrive.ClientSecret
			tokenURL = s.cfg.GoogleDrive.TokenURL
			revokeURL = s.cfg.GoogleDrive.RevokeURL
		}
	}
	var rowClientID, rowSecretRef, rowTokenURL, rowRevokeURL string
	err := s.db.QueryRow(ctx, `
		SELECT client_id, secret_ref, token_url, revoke_url FROM oauth_providers WHERE provider_key = ?
	`, providerKey).Scan(&rowClientID, &rowSecretRef, &rowTokenURL, &rowRevokeURL)
	if err == nil {
		if rowClientID != "" {
			clientID = rowClientID
		}
		if rowTokenURL != "" {
			tokenURL = rowTokenURL
		}
		if rowRevokeURL != "" {
			revokeURL = rowRevokeURL
		}
		if strings.HasPrefix(rowSecretRef, "env:") {
			if v := strings.TrimSpace(os.Getenv(strings.TrimPrefix(rowSecretRef, "env:"))); v != "" {
				clientSecret = v
			}
		}
	}
	if tokenURL == "" {
		switch providerKey {
		case providerOneDrive:
			tokenURL = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
		case providerDropbox:
			tokenURL = "https://api.dropboxapi.com/oauth2/token"
		case providerBox:
			tokenURL = "https://api.box.com/oauth2/token"
		case providerYandexDisk:
			tokenURL = "https://oauth.yandex.com/token"
		default:
			tokenURL = "https://oauth2.googleapis.com/token"
		}
	}
	if revokeURL == "" {
		switch providerKey {
		case providerDropbox:
			revokeURL = "https://api.dropboxapi.com/2/auth/token/revoke"
			if s.cfg != nil {
				if api := strings.TrimRight(strings.TrimSpace(s.cfg.DropboxDrive.DriveAPIBaseURL), "/"); api != "" {
					revokeURL = api + "/auth/token/revoke"
				}
			}
		case providerBox:
			revokeURL = "https://api.box.com/oauth2/revoke"
		case providerOneDrive, providerYandexDisk:
			revokeURL = ""
		default:
			revokeURL = "https://oauth2.googleapis.com/revoke"
		}
	}
	return clientID, clientSecret, tokenURL, revokeURL
}

func fmtAAD(userID, providerKey, connID string, version int) string {
	return fmt.Sprintf("%s|%s|%s|%d", userID, providerKey, connID, version)
}

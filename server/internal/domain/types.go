package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Roles per Section 2.5 and 4.2.
const (
	RoleUser     = "user"
	RoleOperator = "operator"
	RoleAdmin    = "admin"
)

// Standard API Error Codes per Section 4.3.
const (
	CodeInvalidArgument    = "INVALID_ARGUMENT"
	CodeSessionExpired     = "SESSION_EXPIRED"
	CodePermissionDenied   = "PERMISSION_DENIED"
	CodeResourceNotFound   = "RESOURCE_NOT_FOUND"
	CodeNameConflict       = "NAME_CONFLICT"
	CodeQuotaExceeded      = "QUOTA_EXCEEDED"
	CodeVersionConflict    = "VERSION_CONFLICT"
	CodeDriveReauthReq     = "DRIVE_REAUTH_REQUIRED"
	CodeRateLimited        = "RATE_LIMITED"
	CodeProviderError      = "PROVIDER_ERROR"
	CodeStorageUnavailable = "STORAGE_UNAVAILABLE"
	CodeCursorExpired      = "CURSOR_EXPIRED"
	CodeIdempotencyClash   = "IDEMPOTENCY_CONFLICT"
	CodeInternalError      = "INTERNAL_ERROR"
)

// Unified Job States per Section 2.5.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobPaused    = "paused"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCanceled  = "canceled"
)

// Cloud Connection States per Section 5.2.
const (
	ConnDisconnected  = "disconnected"
	ConnPending       = "pending"
	ConnConnected     = "connected"
	ConnReauthReq     = "reauth_required"
	ConnDisconnecting = "disconnecting"
)

// APIError models the unified error object in Section 4.3.
type APIError struct {
	HTTPStatus        int               `json:"-"`
	Code              string            `json:"code"`
	Message           string            `json:"message"`
	Params            map[string]any    `json:"params,omitempty"`
	FieldErrors       map[string]string `json:"field_errors,omitempty"`
	Retryable         bool              `json:"retryable"`
	RetryAfterSeconds *int              `json:"retry_after_seconds,omitempty"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewAPIError builds an APIError with explicit status, code, message, and retryable flag.
func NewAPIError(status int, code, message string, retryable bool) *APIError {
	return &APIError{
		HTTPStatus: status,
		Code:       code,
		Message:    message,
		Retryable:  retryable,
	}
}

// PageMeta is included on cursor-paginated list responses.
type PageMeta struct {
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
	Total      *int64  `json:"total,omitempty"`
}

// NullableReason distinguishes unknown / not_synced / unlimited / not_applicable from 0.
type NullableMetric struct {
	Value  *string `json:"value"`
	Reason string  `json:"reason,omitempty"`
}

// FormatBytesString converts int64 bytes to decimal integer string per Section 4.3.
func FormatBytesString(n int64) string {
	return strconv.FormatInt(n, 10)
}

// ParseBytesString parses a decimal integer byte string.
func ParseBytesString(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}

// NowUTC returns current RFC 3339 UTC timestamp string.
func NowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// User represents an authenticated or managed user account.
type User struct {
	ID                 string         `json:"id"`
	Email              string         `json:"email"`
	Name               string         `json:"name"`
	Bio                string         `json:"bio"`
	AvatarText         string         `json:"avatar_text"`
	AvatarBg           string         `json:"avatar_bg"`
	AvatarURL          string         `json:"avatar_url,omitempty"`
	GroupID            string         `json:"group_id"`
	GroupName          string         `json:"group_name,omitempty"`
	Role               string         `json:"role"`
	Status             string         `json:"status"`
	TwoFAEnabled       bool           `json:"two_fa_enabled"`
	QuotaLimitBytes    string         `json:"quota_limit_bytes"`
	QuotaUsedBytes     string         `json:"quota_used_bytes"`
	QuotaReservedBytes string         `json:"quota_reserved_bytes"`
	Preferences        map[string]any `json:"preferences"`
	LastIP             string         `json:"last_ip"`
	CreatedAt          string         `json:"created_at"`
	UpdatedAt          string         `json:"updated_at"`
}

// SessionInfo models a user session visible in Profile / Security.
type SessionInfo struct {
	ID            string `json:"id"`
	Device        string `json:"device"`
	IPMasked      string `json:"ip_masked"`
	Current       bool   `json:"current"`
	RememberMe    bool   `json:"remember_me"`
	LastSeenAt    string `json:"last_seen_at"`
	IdleExpiresAt string `json:"idle_expires_at"`
	ExpiresAt     string `json:"expires_at"`
	CreatedAt     string `json:"created_at"`
}

// StoragePolicyInfo represents a storage policy.
type StoragePolicyInfo struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Label            string          `json:"label"`
	Remark           string          `json:"remark,omitempty"`
	Driver           string          `json:"driver"`
	Region           string          `json:"region"`
	Endpoint         string          `json:"endpoint"`
	Bucket           string          `json:"bucket,omitempty"`
	Prefix           string          `json:"prefix,omitempty"`
	MaxFileSizeBytes string          `json:"max_file_size_bytes"`
	QuotaTotalBytes  string          `json:"quota_total_bytes"`
	QuotaUsedBytes   string          `json:"quota_used_bytes"`
	Capabilities     map[string]bool `json:"capabilities"`
	Options          map[string]any  `json:"options,omitempty"`
	IsDefault        bool            `json:"is_default"`
	Enabled          bool            `json:"enabled"`
}

// NodeDTO is the API representation of a file or folder.
type NodeDTO struct {
	ID          string            `json:"id"`
	ParentID    string            `json:"parent_id"`
	DisplayName string            `json:"display_name"`
	Kind        string            `json:"kind"`      // folder | file
	FileType    string            `json:"file_type"` // folder | image | pdf | doc | code | video | archive
	MediaKind   string            `json:"media_kind,omitempty"`
	Version     int               `json:"version"`
	PolicyID    string            `json:"policy_id"`
	PolicyName  string            `json:"policy_name,omitempty"`
	SizeBytes   string            `json:"size_bytes"`
	SHA256      string            `json:"sha256"`
	ETag        string            `json:"etag"`
	MimeType    string            `json:"mime_type"`
	Tags        []string          `json:"tags"`
	CustomMeta  map[string]string `json:"custom_meta"`
	Starred     bool              `json:"starred"`
	Locked      bool              `json:"locked"`
	FolderColor string            `json:"folder_color,omitempty"`
	FolderEmoji string            `json:"folder_emoji,omitempty"`
	DeletedAt   *string           `json:"deleted_at,omitempty"`
	PurgeAt     *string           `json:"purge_at,omitempty"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

// ShareDTO is the API representation of an owner's share link.
type ShareDTO struct {
	UploadOnly    bool    `json:"upload_only,omitempty"`
	IsCollection  bool    `json:"is_collection,omitempty"`
	ItemCount     *int    `json:"item_count,omitempty"`
	ID            string  `json:"id"`
	NodeID        string  `json:"node_id"`
	NodeName      string  `json:"node_name"`
	NodeKind      string  `json:"node_kind"`
	FileType      string  `json:"file_type"`
	SizeBytes     string  `json:"size_bytes"`
	PolicyName    string  `json:"policy_name"`
	Token         string  `json:"token,omitempty"`        // Returned on creation
	ExtractCode   string  `json:"extract_code,omitempty"` // Returned once on creation/reset
	URL           string  `json:"url"`
	HasPassword   bool    `json:"has_password"`
	AllowPreview  bool    `json:"allow_preview"`
	AllowDownload bool    `json:"allow_download"`
	ExpiresAt     *string `json:"expires_at"`
	RevokedAt     *string `json:"revoked_at,omitempty"`
	Views         int64   `json:"views"`
	Downloads     int64   `json:"downloads"`
	CreatedAt     string  `json:"created_at"`
}

// JobDTO is the API representation of a background job.
type JobDTO struct {
	ID           string         `json:"id"`
	UserID       string         `json:"user_id"`
	Kind         string         `json:"kind"`
	Status       string         `json:"status"`
	Stage        string         `json:"stage"`
	Attempt      int            `json:"attempt"`
	MaxAttempts  int            `json:"max_attempts"`
	Progress     int            `json:"progress"`
	Payload      map[string]any `json:"payload,omitempty"`
	Result       map[string]any `json:"result,omitempty"`
	ErrorCode    string         `json:"error_code,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
	RequestID    string         `json:"request_id,omitempty"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
}

// CloudConnectionDTO represents a user's external cloud drive connection (e.g. Google Drive).
type CloudConnectionDTO struct {
	ID              string   `json:"id"`
	ProviderKey     string   `json:"provider_key"`
	RemoteSubject   string   `json:"remote_subject"`
	RemoteEmail     string   `json:"remote_email"`
	RemoteName      string   `json:"remote_name"`
	Scopes          []string `json:"scopes"`
	Status          string   `json:"status"`
	LastErrorCode   string   `json:"last_error_code,omitempty"`
	AccessExpiresAt *string  `json:"access_expires_at,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// AuditEventDTO represents a redacted audit/monitoring log entry.
type AuditEventDTO struct {
	FileOperationID string         `json:"-"`
	ID              string         `json:"id"`
	OccurredAt      string         `json:"occurred_at"`
	Level           string         `json:"level"`
	Service         string         `json:"service"`
	StorageBackend  string         `json:"storage_backend,omitempty"`
	Action          string         `json:"action"`
	ActorID         string         `json:"actor_id"`
	ActorRole       string         `json:"actor_role"`
	TargetType      string         `json:"target_type,omitempty"`
	TargetID        string         `json:"target_id,omitempty"`
	RequestID       string         `json:"request_id"`
	TraceID         string         `json:"trace_id,omitempty"`
	ErrorCode       string         `json:"error_code,omitempty"`
	DurationMs      int64          `json:"duration_ms"`
	Details         map[string]any `json:"details,omitempty"`
}

// GroupOptions stores rich, extensible per-group capabilities and limits.
type GroupOptions struct {
	AllowViewShares          *bool    `json:"allow_view_shares,omitempty"`
	ShareFreePaid            bool     `json:"share_free_paid,omitempty"`
	AllowAnonymousWriteShare bool     `json:"allow_anonymous_write_share,omitempty"`
	MaxShareCount            int      `json:"max_share_count,omitempty"`
	MaxShareExpiryDays       int      `json:"max_share_expiry_days,omitempty"`
	AllowArchiveCompress     *bool    `json:"allow_archive_compress,omitempty"`
	AllowArchiveExtract      *bool    `json:"allow_archive_extract,omitempty"`
	AllowSelectOfflineNode   *bool    `json:"allow_select_offline_node,omitempty"`
	AllowedOfflineNodeIDs    []string `json:"allowed_offline_node_ids,omitempty"`
	MaxWalkFiles             int      `json:"max_walk_files,omitempty"`
	MaxVersions              int      `json:"max_versions,omitempty"`
	ServerArchiveDownload    *bool    `json:"server_archive_download,omitempty"`
	DirectLinkEnabled        *bool    `json:"direct_link_enabled,omitempty"`
	DirectLinkBatchLimit     int      `json:"direct_link_batch_limit,omitempty"`
	DirectLinkRedirect       *bool    `json:"direct_link_redirect,omitempty"`
	DirectLinkReuse          *bool    `json:"direct_link_reuse,omitempty"`
	AllowDirDirectLink       bool     `json:"allow_dir_direct_link,omitempty"`
	UploadSpeedLimitKBPS     int      `json:"upload_speed_limit_kbps,omitempty"`
	MaxConcurrentUploads     int      `json:"max_concurrent_uploads,omitempty"`
	AllowedExtensions        []string `json:"allowed_extensions,omitempty"`
	BlockedExtensions        []string `json:"blocked_extensions,omitempty"`
	AllowAdvancedDelete      bool     `json:"allow_advanced_delete,omitempty"`
	CustomNote               string   `json:"custom_note,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

// DefaultGroupOptions returns backward-compatible defaults for groups with empty options_json.
func DefaultGroupOptions() GroupOptions {
	return GroupOptions{
		AllowViewShares:        boolPtr(true),
		AllowArchiveCompress:   boolPtr(true),
		AllowArchiveExtract:    boolPtr(true),
		AllowSelectOfflineNode: boolPtr(true),
		MaxWalkFiles:           100000,
		ServerArchiveDownload:  boolPtr(true),
		DirectLinkEnabled:      boolPtr(true),
		DirectLinkBatchLimit:   10,
		DirectLinkRedirect:     boolPtr(true),
		DirectLinkReuse:        boolPtr(true),
		MaxConcurrentUploads:   3,
		AllowedOfflineNodeIDs:  []string{},
		AllowedExtensions:      []string{},
		BlockedExtensions:      []string{},
	}
}

// ParseGroupOptions decodes options_json on top of backward-compatible defaults.
func ParseGroupOptions(raw string) GroupOptions {
	opts := DefaultGroupOptions()
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return opts
	}
	_ = json.Unmarshal([]byte(raw), &opts)
	if opts.AllowViewShares == nil {
		opts.AllowViewShares = boolPtr(true)
	}
	if opts.AllowArchiveCompress == nil {
		opts.AllowArchiveCompress = boolPtr(true)
	}
	if opts.AllowArchiveExtract == nil {
		opts.AllowArchiveExtract = boolPtr(true)
	}
	if opts.AllowSelectOfflineNode == nil {
		opts.AllowSelectOfflineNode = boolPtr(true)
	}
	if opts.ServerArchiveDownload == nil {
		opts.ServerArchiveDownload = boolPtr(true)
	}
	if opts.DirectLinkEnabled == nil {
		opts.DirectLinkEnabled = boolPtr(true)
	}
	if opts.DirectLinkRedirect == nil {
		opts.DirectLinkRedirect = boolPtr(true)
	}
	if opts.DirectLinkReuse == nil {
		opts.DirectLinkReuse = boolPtr(true)
	}
	if opts.MaxWalkFiles <= 0 {
		opts.MaxWalkFiles = 100000
	}
	if opts.MaxConcurrentUploads <= 0 {
		opts.MaxConcurrentUploads = 3
	}
	if opts.AllowedOfflineNodeIDs == nil {
		opts.AllowedOfflineNodeIDs = []string{}
	}
	if opts.AllowedExtensions == nil {
		opts.AllowedExtensions = []string{}
	}
	if opts.BlockedExtensions == nil {
		opts.BlockedExtensions = []string{}
	}
	return opts
}

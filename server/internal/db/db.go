package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/argon2"
	"modernc.org/sqlite"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/migrations"
)

// SQLite's LOWER only folds ASCII. Match the Unicode lowercasing in db.ContainsPattern.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("meowpan_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		name, ok := args[0].(string)
		if !ok {
			return nil, nil
		}
		return strings.ToLower(name), nil
	})
}

// Dialect represents the underlying SQL engine.
type Dialect string

const (
	DialectPostgres Dialect = "postgres"
	DialectSQLite   Dialect = "sqlite"
)

// DB wraps *sql.DB with dialect-aware query rebinding and helper transactions.
type DB struct {
	SQL     *sql.DB
	Dialect Dialect
	writeMu sync.Mutex // serializes SQLite write transactions to prevent SQLITE_BUSY in race tests
	cache   atomic.Pointer[cache.Cache]
}

// UseCache attaches an optional Two-Tier Cache for hot read paths and post-commit invalidation.
func (d *DB) UseCache(c *cache.Cache) {
	if d == nil {
		return
	}
	d.cache.Store(c)
}

// Cache returns the attached Two-Tier Cache, or nil when running uncached.
func (d *DB) Cache() *cache.Cache {
	if d == nil {
		return nil
	}
	return d.cache.Load()
}

// UserAuthVersionKey returns the cache key holding the per-user session invalidation generation.
func UserAuthVersionKey(userID string) string {
	return "uauth:" + userID
}

// AvatarCacheKey returns the cache key holding a user's processed avatar blob.
func AvatarCacheKey(userID string) string {
	return "avatar:" + userID
}

// InvalidateSettingsWithCache evicts site settings and OAuth provider caches.
func InvalidateSettingsWithCache(ctx context.Context, c *cache.Cache) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.Delete(ctx, settingsCacheKey)
	c.Delete(ctx, publicProvidersCacheKey)
	c.Delete(ctx, captchaCacheKey)
	c.DeletePrefix(ctx, "providers:")
}

// InvalidateSettings evicts site settings and OAuth provider caches on d.
func (d *DB) InvalidateSettings(ctx context.Context) {
	if d == nil {
		return
	}
	InvalidateSettingsWithCache(ctx, d.Cache())
}

// InvalidateUserAuthWithCache bumps the per-user auth generation across L1, L2 Redis, and peer instances.
func InvalidateUserAuthWithCache(ctx context.Context, c *cache.Cache, userID string) {
	if c == nil || userID == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ver := fmt.Sprintf("%d-%s", time.Now().UTC().UnixNano(), uuid.NewString()[:8])
	c.SetAndPublish(ctx, UserAuthVersionKey(userID), []byte(ver), 24*time.Hour, 7*24*time.Hour)
}

// InvalidateUserAuth bumps the per-user auth generation on d's cache.
func (d *DB) InvalidateUserAuth(ctx context.Context, userID string) {
	if d == nil {
		return
	}
	InvalidateUserAuthWithCache(ctx, d.Cache(), userID)
}

// InvalidateAvatarWithCache evicts a user's cached avatar blob.
func InvalidateAvatarWithCache(ctx context.Context, c *cache.Cache, userID string) {
	if c == nil || userID == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.Delete(ctx, AvatarCacheKey(userID))
}

// InvalidateAvatar evicts a user's cached avatar blob on d's cache.
func (d *DB) InvalidateAvatar(ctx context.Context, userID string) {
	if d == nil {
		return
	}
	InvalidateAvatarWithCache(ctx, d.Cache(), userID)
}

// Open connects to PostgreSQL (postgres:// or postgresql://) or pure-Go SQLite.
func Open(databaseURL string) (*DB, error) {
	lower := strings.ToLower(strings.TrimSpace(databaseURL))
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		conn, err := sql.Open("pgx", databaseURL)
		if err != nil {
			return nil, fmt.Errorf("open postgres: %w", err)
		}
		conn.SetMaxOpenConns(25)
		conn.SetMaxIdleConns(10)
		conn.SetConnMaxLifetime(30 * time.Minute)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.PingContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("ping postgres: %w", err)
		}
		return &DB{SQL: conn, Dialect: DialectPostgres}, nil
	}

	// SQLite local file or :memory:
	dsn := databaseURL
	if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
		dir := filepath.Dir(dsn)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("mkdir db dir: %w", err)
			}
		}
		// WAL with NORMAL sync, IMMEDIATE transactions (so cross-process read-to-write
		// upgrades honor busy_timeout instead of returning instant SQLITE_BUSY), and a
		// 256 MiB mmap window keeps concurrent uploads and split api/worker processes
		// fast while staying crash-safe.
		dsn = fmt.Sprintf("file:%s?_txlock=immediate&_pragma=busy_timeout(15000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32768)&_pragma=mmap_size(268435456)", filepath.ToSlash(dsn))
	} else if dsn == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=busy_timeout(15000)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)"
	}

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single connection for :memory: shared stability; eight readers for file WAL.
	if strings.Contains(dsn, ":memory:") || strings.Contains(dsn, "mode=memory") {
		conn.SetMaxOpenConns(1)
	} else {
		conn.SetMaxOpenConns(8)
		conn.SetMaxIdleConns(8)
	}
	if _, err := conn.Exec("PRAGMA foreign_keys = ON;"); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("sqlite pragma foreign_keys: %w", err)
	}
	return &DB{SQL: conn, Dialect: DialectSQLite}, nil
}

// Close closes the underlying database pool.
func (d *DB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	return d.SQL.Close()
}

// Rebind translates '?' placeholders to '$1, $2, ...' for PostgreSQL.
func (d *DB) Rebind(query string) string {
	if d.Dialect != DialectPostgres {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	inSingle := false
	idx := 1
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			inSingle = !inSingle
			out.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle {
			out.WriteString(fmt.Sprintf("$%d", idx))
			idx++
			continue
		}
		out.WriteByte(ch)
	}
	return out.String()
}

// Exec executes a query with automatic placeholder rebinding.
func (d *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if d.Dialect == DialectSQLite {
		d.writeMu.Lock()
		defer d.writeMu.Unlock()
	}
	return d.SQL.ExecContext(ctx, d.Rebind(query), args...)
}

// Query executes a query returning rows with automatic placeholder rebinding.
func (d *DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.SQL.QueryContext(ctx, d.Rebind(query), args...)
}

// QueryRow executes a single-row query with automatic placeholder rebinding.
func (d *DB) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return d.SQL.QueryRowContext(ctx, d.Rebind(query), args...)
}

// Tx wraps *sql.Tx with Rebind support and post-commit cache invalidation hooks.
type Tx struct {
	*sql.Tx
	dialect       Dialect
	dirtySettings bool
	dirtyUserAuth []string
}

// MarkSettingsDirty schedules site settings and provider cache invalidation once this transaction commits.
func (t *Tx) MarkSettingsDirty() {
	if t != nil {
		t.dirtySettings = true
	}
}

// MarkUserAuthDirty schedules per-user auth version invalidation once this transaction commits.
func (t *Tx) MarkUserAuthDirty(userID string) {
	if t != nil && userID != "" {
		t.dirtyUserAuth = append(t.dirtyUserAuth, userID)
	}
}

func (t *Tx) ForUpdate(query string) string {
	if t.dialect == DialectPostgres {
		return query + " FOR UPDATE"
	}
	return query
}

func (t *Tx) Rebind(query string) string {
	if t.dialect != DialectPostgres {
		return query
	}
	tmp := DB{Dialect: DialectPostgres}
	return tmp.Rebind(query)
}

func (t *Tx) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.Tx.ExecContext(ctx, t.Rebind(query), args...)
}

func (t *Tx) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.Tx.QueryContext(ctx, t.Rebind(query), args...)
}

func (t *Tx) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return t.Tx.QueryRowContext(ctx, t.Rebind(query), args...)
}

// WithTx executes fn inside a database transaction.
func (d *DB) WithTx(ctx context.Context, fn func(tx *Tx) error) error {
	if d.Dialect == DialectSQLite {
		d.writeMu.Lock()
		defer d.writeMu.Unlock()
	}
	rawTx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	tx := &Tx{Tx: rawTx, dialect: d.Dialect}
	if err := fn(tx); err != nil {
		_ = rawTx.Rollback()
		return err
	}
	if err := rawTx.Commit(); err != nil {
		return err
	}
	if tx.dirtySettings {
		d.InvalidateSettings(ctx)
	}
	if len(tx.dirtyUserAuth) > 0 {
		seen := make(map[string]struct{}, len(tx.dirtyUserAuth))
		for _, uid := range tx.dirtyUserAuth {
			if _, dup := seen[uid]; dup {
				continue
			}
			seen[uid] = struct{}{}
			d.InvalidateUserAuth(ctx, uid)
		}
	}
	return nil
}

// Migrate applies the embedded schema for the active dialect.
func (d *DB) Migrate(ctx context.Context) error {
	paths, err := fs.Glob(migrations.FS, string(d.Dialect)+"/*.sql")
	if err != nil || len(paths) == 0 {
		return fmt.Errorf("missing migrations for %s", d.Dialect)
	}
	return d.WithTx(ctx, func(tx *Tx) error {
		if d.Dialect == DialectPostgres {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(77656978)`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
			return err
		}
		// Glob returns sorted filenames. Legacy installations can safely replay 001's IF NOT EXISTS.
		for _, path := range paths {
			version := filepath.Base(path)
			res, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version,applied_at) VALUES(?,?) ON CONFLICT(version) DO NOTHING`, version, domain.NowUTC())
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			raw, err := migrations.FS.ReadFile(path)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(raw)); err != nil {
				return fmt.Errorf("apply migration %s: %w", path, err)
			}
		}
		tx.MarkSettingsDirty()
		return nil
	})
}

// HashPasswordArgon2id creates an Argon2id hash per Section 4.2 (64 MiB, 3 iterations, 1 thread).
func HashPasswordArgon2id(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// SeedDefaults ensures default policies, groups, OAuth provider registry entries, and an initial admin user exist.
func (d *DB) SeedDefaults(ctx context.Context, cfg *config.Config) error {
	now := domain.NowUTC()
	localCaps := `{"multipart":true,"range":true,"copy":true,"presign":false,"stream_read":true,"delete":true,"probe":true}`
	s3Caps := `{"multipart":true,"range":true,"copy":true,"presign":true,"stream_read":true,"delete":true,"probe":true}`

	return d.WithTx(ctx, func(tx *Tx) error {
		// 1. Default local storage policy
		_, err := tx.Exec(ctx, `
			INSERT INTO storage_policies (id, name, label, driver, region, endpoint, bucket, prefix, secret_ref, max_file_size_bytes, allowed_mime_types, capabilities_json, is_default, enabled, quota_total_bytes, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, 0, 1, ?, ?, ?)
			ON CONFLICT(id) DO NOTHING
		`, "pol-local", "本地 SSD", "本地存储 NVMe SSD", "local", "local", filepath.Join(cfg.DataDir, "objects"), "", "", "", cfg.MaxUploadBytes, localCaps, int64(500)*1024*1024*1024, now, now)
		if err != nil {
			return fmt.Errorf("seed local policy: %w", err)
		}

		// The environment manages the built-in S3 entry until the administrator
		// edits it. A removed entry must not reappear after a restart.
		var managed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM system_settings WHERE key='policy:pol-s3')`).Scan(&managed); err != nil {
			return err
		}
		if !managed {
			s3Enabled := 0
			s3Endpoint := "s3.example.com"
			s3Bucket := "meowpan-bucket"
			s3Region := "auto"
			if cfg.S3.Enabled {
				s3Enabled = 1
				s3Endpoint = cfg.S3.Endpoint
				s3Bucket = cfg.S3.Bucket
				s3Region = cfg.S3.Region
			}
			_, err = tx.Exec(ctx, `
			INSERT INTO storage_policies (id, name, label, driver, region, endpoint, bucket, prefix, secret_ref, max_file_size_bytes, allowed_mime_types, capabilities_json, is_default, enabled, quota_total_bytes, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, 0, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET endpoint=excluded.endpoint,bucket=excluded.bucket,region=excluded.region,
 enabled=excluded.enabled,updated_at=excluded.updated_at WHERE storage_policies.is_default=0
		`, "pol-s3", "S3 兼容存储", "S3 兼容对象存储", "s3", s3Region, s3Endpoint, s3Bucket, cfg.S3.Prefix, "env:MEOWPAN_S3", cfg.MaxUploadBytes, s3Caps, s3Enabled, int64(2000)*1024*1024*1024, now, now)
			if err != nil {
				return fmt.Errorf("seed s3 policy: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE storage_policies SET enabled=1,is_default=1 WHERE id='pol-local' AND NOT EXISTS (SELECT 1 FROM storage_policies WHERE is_default=1 AND enabled=1)`); err != nil {
			return err
		}

		// 2. Default groups
		_, err = tx.Exec(ctx, `
			INSERT INTO groups (id, name, default_policy_id, quota_limit_bytes, max_file_size_bytes, trash_retention_days, share_enabled, created_at)
			VALUES ('grp-admin', '管理员', 'pol-local', ?, ?, ?, 1, ?)
			ON CONFLICT(id) DO NOTHING
		`, int64(500)*1000*1000*1000, cfg.MaxUploadBytes, cfg.TrashRetentionDays, now)
		if err != nil {
			return fmt.Errorf("seed admin group: %w", err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO groups (id, name, default_policy_id, quota_limit_bytes, max_file_size_bytes, trash_retention_days, share_enabled, created_at)
			VALUES ('grp-user', '标准用户', 'pol-local', ?, ?, ?, 1, ?)
			ON CONFLICT(id) DO NOTHING
		`, int64(50)*1000*1000*1000, cfg.MaxUploadBytes, cfg.TrashRetentionDays, now)
		if err != nil {
			return fmt.Errorf("seed user group: %w", err)
		}

		// Repair legacy groups that referred to a disabled or deleted policy.
		if _, err := tx.Exec(ctx, `UPDATE groups SET default_policy_id=(SELECT id FROM storage_policies WHERE is_default=1)
 WHERE NOT EXISTS(SELECT 1 FROM storage_policies p WHERE p.id=groups.default_policy_id AND p.enabled=1)`); err != nil {
			return err
		}

		// 3. Initial admin user: ONLY seed when MEOWPAN_ADMIN_PASSWORD is explicitly provided;
		// otherwise fresh instances start with 0 users and the FIRST registered user becomes admin.
		var count int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
			return err
		}
		if count == 0 && cfg.AdminPasswordExplicit {
			hash, err := HashPasswordArgon2id(cfg.AdminPassword)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, created_at, updated_at)
				VALUES ('usr-admin', ?, '管理员', 'MeowPan 系统管理员', 'AD', '#0B57D0', ?, 'grp-admin', 'admin', 'active', ?, 0, 0, '{}', ?, ?)
				ON CONFLICT(email) DO NOTHING
			`, strings.ToLower(cfg.AdminEmail), hash, int64(500)*1000*1000*1000, now, now)
			if err != nil {
				return fmt.Errorf("seed admin user: %w", err)
			}
		}

		// 4. OAuth provider registry entries (Google Login, Google Drive, Entra ID, GitHub)
		type provSeed struct {
			key, name, purpose, protocol, issuer, authURL, tokenURL, userInfoURL, jwksURL, revokeURL, clientID, secretRef, redirectURI, scopes string
			pkce, nonce, enabled                                                                                                               int
		}
		entraIssuer := ""
		entraAuth := "https://login.microsoftonline.com/common/oauth2/v2.0/authorize"
		entraToken := "https://login.microsoftonline.com/common/oauth2/v2.0/token"
		entraJWKS := "https://login.microsoftonline.com/common/discovery/v2.0/keys"
		if cfg.EntraLogin.TenantID != "" {
			entraIssuer = fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", cfg.EntraLogin.TenantID)
			entraAuth = fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", cfg.EntraLogin.TenantID)
			entraToken = fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", cfg.EntraLogin.TenantID)
			entraJWKS = fmt.Sprintf("https://login.microsoftonline.com/%s/discovery/v2.0/keys", cfg.EntraLogin.TenantID)
		}
		boolInt := func(b bool) int {
			if b {
				return 1
			}
			return 0
		}
		providers := []provSeed{
			{
				key: "google", name: "Google", purpose: "login", protocol: "oidc",
				issuer: "https://accounts.google.com", authURL: cfg.GoogleLogin.AuthBaseURL,
				tokenURL: cfg.GoogleLogin.TokenURL, jwksURL: cfg.GoogleLogin.JWKSURL,
				revokeURL: cfg.GoogleLogin.RevokeURL, clientID: cfg.GoogleLogin.ClientID,
				secretRef: "env:MEOWPAN_GOOGLE_LOGIN_CLIENT_SECRET", redirectURI: cfg.GoogleLogin.RedirectURI,
				scopes: `["openid","email","profile"]`, pkce: 1, nonce: 1, enabled: boolInt(cfg.GoogleLogin.Enabled),
			},
			{
				key: "google_drive", name: "Google Drive", purpose: "drive", protocol: "oauth2",
				issuer: "https://accounts.google.com", authURL: cfg.GoogleDrive.AuthBaseURL,
				tokenURL: cfg.GoogleDrive.TokenURL, revokeURL: cfg.GoogleDrive.RevokeURL,
				clientID: cfg.GoogleDrive.ClientID, secretRef: "env:MEOWPAN_GOOGLE_DRIVE_CLIENT_SECRET",
				redirectURI: cfg.GoogleDrive.RedirectURI,
				scopes:      `["https://www.googleapis.com/auth/drive.file"]`, pkce: 1, nonce: 0,
				enabled: boolInt(cfg.GoogleDrive.Enabled),
			},
			{
				key: "entra", name: "Microsoft Entra ID", purpose: "login", protocol: "oidc",
				issuer: entraIssuer, authURL: entraAuth, tokenURL: entraToken, jwksURL: entraJWKS,
				clientID: cfg.EntraLogin.ClientID, secretRef: "env:MEOWPAN_ENTRA_CLIENT_SECRET",
				redirectURI: cfg.EntraLogin.RedirectURI,
				scopes:      `["openid","profile","email"]`, pkce: 1, nonce: 1, enabled: boolInt(cfg.EntraLogin.Enabled),
			},
			{
				key: "github", name: "GitHub", purpose: "login", protocol: "oauth2",
				issuer: "https://github.com", authURL: cfg.GitHubLogin.AuthBaseURL,
				tokenURL: cfg.GitHubLogin.TokenURL, userInfoURL: cfg.GitHubLogin.UserInfoURL,
				clientID: cfg.GitHubLogin.ClientID, secretRef: "env:MEOWPAN_GITHUB_CLIENT_SECRET",
				redirectURI: cfg.GitHubLogin.RedirectURI,
				scopes:      `["read:user","user:email"]`, pkce: 1, nonce: 0, enabled: boolInt(cfg.GitHubLogin.Enabled),
			},
			{
				key: "onedrive", name: "Microsoft OneDrive", purpose: "drive", protocol: "oauth2",
				issuer: "https://login.microsoftonline.com", authURL: cfg.OneDriveDrive.AuthBaseURL,
				tokenURL: cfg.OneDriveDrive.TokenURL,
				clientID: cfg.OneDriveDrive.ClientID, secretRef: "env:MEOWPAN_ONEDRIVE_CLIENT_SECRET",
				redirectURI: cfg.OneDriveDrive.RedirectURI,
				scopes:      `["Files.ReadWrite","offline_access","User.Read"]`, pkce: 1, nonce: 0,
				enabled: boolInt(cfg.OneDriveDrive.Enabled),
			},
			{
				key: "dropbox", name: "Dropbox", purpose: "drive", protocol: "oauth2",
				issuer: "https://www.dropbox.com", authURL: cfg.DropboxDrive.AuthBaseURL,
				tokenURL: cfg.DropboxDrive.TokenURL, revokeURL: cfg.DropboxDrive.RevokeURL,
				clientID: cfg.DropboxDrive.ClientID, secretRef: "env:MEOWPAN_DROPBOX_CLIENT_SECRET",
				redirectURI: cfg.DropboxDrive.RedirectURI,
				scopes:      `["files.metadata.write","files.content.write","files.content.read","account_info.read"]`, pkce: 1, nonce: 0,
				enabled: boolInt(cfg.DropboxDrive.Enabled),
			},
			{
				key: "box", name: "Box", purpose: "drive", protocol: "oauth2",
				issuer: "https://account.box.com", authURL: cfg.BoxDrive.AuthBaseURL,
				tokenURL: cfg.BoxDrive.TokenURL, revokeURL: cfg.BoxDrive.RevokeURL,
				clientID: cfg.BoxDrive.ClientID, secretRef: "env:MEOWPAN_BOX_CLIENT_SECRET",
				redirectURI: cfg.BoxDrive.RedirectURI,
				scopes:      `["root_readwrite"]`, pkce: 1, nonce: 0,
				enabled: boolInt(cfg.BoxDrive.Enabled),
			},
			{
				key: "yandex_disk", name: "Yandex Disk", purpose: "drive", protocol: "oauth2",
				issuer: "https://oauth.yandex.com", authURL: cfg.YandexDrive.AuthBaseURL,
				tokenURL: cfg.YandexDrive.TokenURL,
				clientID: cfg.YandexDrive.ClientID, secretRef: "env:MEOWPAN_YANDEX_CLIENT_SECRET",
				redirectURI: cfg.YandexDrive.RedirectURI,
				scopes:      `["cloud_api:disk.read","cloud_api:disk.write","cloud_api:disk.info"]`, pkce: 1, nonce: 0,
				enabled: boolInt(cfg.YandexDrive.Enabled),
			},
			{
				key: "webdav_drive", name: "WebDAV 个人网盘", purpose: "drive", protocol: "webdav",
				issuer: "webdav", authURL: "", tokenURL: "",
				clientID: "", secretRef: "", redirectURI: "",
				scopes: `["webdav"]`, pkce: 0, nonce: 0,
				enabled: 1,
			},
		}
		for _, p := range providers {
			_, err := tx.Exec(ctx, `
				INSERT INTO oauth_providers (provider_key, display_name, purpose, protocol, issuer, auth_url, token_url, userinfo_url, jwks_url, revoke_url, client_id, secret_ref, redirect_uri, scopes_json, pkce_enabled, nonce_enabled, tenant_whitelist_json, enabled, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, ?)
				ON CONFLICT(provider_key) DO UPDATE SET
					issuer = excluded.issuer,
					auth_url = excluded.auth_url,
					token_url = excluded.token_url,
					userinfo_url = excluded.userinfo_url,
					jwks_url = excluded.jwks_url,
					revoke_url = excluded.revoke_url,
					client_id = excluded.client_id,
					redirect_uri = excluded.redirect_uri,
					scopes_json = excluded.scopes_json,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, p.key, p.name, p.purpose, p.protocol, p.issuer, p.authURL, p.tokenURL, p.userInfoURL, p.jwksURL, p.revokeURL, p.clientID, p.secretRef, p.redirectURI, p.scopes, p.pkce, p.nonce, p.enabled, now)
			if err != nil {
				return fmt.Errorf("seed provider %s: %w", p.key, err)
			}
		}

		tx.MarkSettingsDirty()
		return nil
	})
}

// RecordAudit writes a redacted audit event to audit_logs.
func (d *DB) RecordAudit(ctx context.Context, ev domain.AuditEventDTO) {
	_ = InsertAudit(ctx, d, ev)
}

// InsertAudit commits the events of one mutation in a single statement.
func InsertAudit(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (sql.Result, error)
}, events ...domain.AuditEventDTO) error {
	if len(events) == 0 {
		return nil
	}
	args := make([]any, 0, 16*len(events))
	for _, ev := range events {
		if ev.ID == "" {
			ev.ID = "aud-" + uuid.NewString()
		}
		if ev.OccurredAt == "" {
			ev.OccurredAt = domain.NowUTC()
		}
		if ev.Level == "" {
			ev.Level = "info"
		}
		if ev.Service == "" {
			ev.Service = "api"
		}
		sanitized := RedactDetails(ev.Details)
		detailsBytes, _ := json.Marshal(sanitized)
		args = append(args, ev.ID, ev.OccurredAt, ev.Level, ev.Service, ev.StorageBackend, ev.Action, ev.ActorID, ev.ActorRole, ev.TargetType, ev.TargetID, ev.RequestID, ev.TraceID, ev.ErrorCode, ev.DurationMs, string(detailsBytes), ev.FileOperationID)
	}
	values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,'')),", len(events)), ",")
	_, err := q.Exec(ctx, `INSERT INTO audit_logs (id, occurred_at, level, service, storage_backend, action, actor_id, actor_role, target_type, target_id, request_id, trace_id, error_code, duration_ms, details_json, file_operation_id)
  VALUES `+values, args...)
	return err
}

// CheckRateLimit atomically increments a fixed-window counter across SQLite and PostgreSQL (P0-05).
// Fails closed if the DB transaction fails.
func (d *DB) CheckRateLimit(ctx context.Context, bucketKey string, limit int, window time.Duration) (bool, int) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nextResetStr := now.Add(window).Format(time.RFC3339Nano)
	allowed := false
	retryAfter := 1

	txErr := d.WithTx(ctx, func(tx *Tx) error {
		// Atomic upsert: if expired reset to 1, else increment count.
		_, err := tx.Exec(ctx, `
			INSERT INTO rate_limit_buckets (bucket_key, count, window_reset_at)
			VALUES (?, 1, ?)
			ON CONFLICT(bucket_key) DO UPDATE SET
				count = CASE WHEN rate_limit_buckets.window_reset_at <= ? THEN 1 ELSE rate_limit_buckets.count + 1 END,
				window_reset_at = CASE WHEN rate_limit_buckets.window_reset_at <= ? THEN excluded.window_reset_at ELSE rate_limit_buckets.window_reset_at END
		`, bucketKey, nextResetStr, nowStr, nowStr)
		if err != nil {
			return err
		}
		var count int
		var resetStr string
		if err := tx.QueryRow(ctx, `SELECT count, window_reset_at FROM rate_limit_buckets WHERE bucket_key = ?`, bucketKey).Scan(&count, &resetStr); err != nil {
			return err
		}
		if count <= limit {
			allowed = true
			retryAfter = 0
			return nil
		}
		allowed = false
		if resetAt, parseErr := time.Parse(time.RFC3339Nano, resetStr); parseErr == nil {
			retryAfter = int(time.Until(resetAt).Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
		}
		return nil
	})
	if txErr != nil {
		return false, 5
	}
	return allowed, retryAfter
}

// RedactDetails recursively strips sensitive keys from audit details before persistence (P1-13).
func RedactDetails(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	return redactMap(in)
}

func redactMap(in map[string]any) map[string]any {
	blocked := []string{"password", "token", "secret", "cookie", "extract_code", "authorization", "refresh", "code", "verifier", "signed_url", "access_key", "accesskey", "private_key", "privatekey", "api_key", "apikey", "passwd", "session_id", "storage_key"}
	out := make(map[string]any, len(in))
	for k, v := range in {
		lk := strings.ToLower(k)
		redacted := false
		for _, b := range blocked {
			if strings.Contains(lk, b) && lk != "error_code" && lk != "status_code" && lk != "code_challenge_method" {
				redacted = true
				break
			}
		}
		if redacted {
			out[k] = "[REDACTED]"
		} else {
			out[k] = redactValue(v)
		}
	}
	return out
}

func redactValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return redactMap(tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = redactValue(item)
		}
		return out
	default:
		return v
	}
}

package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDevMasterSeed = "meowpan-dev-master-key-change-in-production"
	defaultDevAdminPass  = "MeowPan#2026!"
)

// FeatureFlags exposes M0-M3 gated capabilities to the frontend bootstrap contract.
type FeatureFlags struct {
	PasswordResetEnabled      bool `json:"password_reset_enabled"`
	EmailVerificationRequired bool `json:"email_verification_required"`
	SMTPConfigured            bool `json:"smtp_configured"`
	PublicShareEnabled        bool `json:"public_share_enabled"`
	RegistrationEnabled       bool `json:"registration_enabled"`
	OfflineEnabled            bool `json:"offline_enabled"`
	BillingEnabled            bool `json:"billing_enabled"`
	DownloadEnabled           bool `json:"download_enabled"`
	WindowsSyncAvailable      bool `json:"windows_sync_available"`
	DriveEnabled              bool `json:"drive_enabled"`
}

// S3Config holds optional S3-compatible policy credentials.
type S3Config struct {
	Enabled         bool
	Endpoint        string
	Region          string
	Bucket          string
	Prefix          string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
}

// OAuthClientConfig configures an external OAuth2/OIDC provider instance.
type OAuthClientConfig struct {
	Enabled            bool
	ClientID           string
	ClientSecret       string
	RedirectURI        string
	TenantID           string // For Entra ID / OneDrive
	PickerAPIKey       string // Optional Google Picker browser API key
	PickerAppID        string // Optional Google Cloud project number
	AuthBaseURL        string // Overrideable for local testing
	TokenURL           string
	UserInfoURL        string
	JWKSURL            string
	RevokeURL          string
	DriveAPIBaseURL    string
	DriveUploadBaseURL string
}

// Config holds runtime settings for both API and worker roles.
type Config struct {
	FeatureDefaultsLoaded bool
	Env                   string // development | staging | production
	Addr                  string
	Role                  string // all | api | worker
	WebMode               string // embedded | external | api-only
	WebDistDir            string
	BaseURL               string
	AllowedOrigins        []string
	TrustedProxy          string
	DataDir               string
	WindowsSyncPath       string
	FFmpegPath            string
	DatabaseURL           string // postgres://... or sqlite path (default ./data/meowpan.db)
	RedisURL              string // optional redis://, rediss://, or unix:// URL (never logged)
	RedisPrefix           string // Redis key namespace prefix (default "mp:")
	CacheL1MaxBytes       int64  // in-process L1 cache byte budget (default 64 MiB)
	CookieSecure          bool
	CookieSameSite        string // lax | none (for cross-origin standalone frontend over HTTPS)
	SessionSecret         []byte
	CursorSecret          []byte
	MasterKeys            map[string][]byte // key_version -> 32-byte KEK for envelope encryption
	ActiveKeyVer          string

	SessionIdleTTL     time.Duration
	SessionAbsoluteTTL time.Duration
	SessionRememberTTL time.Duration
	UploadSessionTTL   time.Duration
	DefaultChunkBytes  int64
	MaxUploadBytes     int64
	TrashRetentionDays int

	// DefaultParallelParts is the site-wide multipart concurrency used when a
	// storage policy does not override it.
	DefaultParallelParts int

	AdminEmail            string
	AdminPassword         string
	AdminPasswordExplicit bool
	MasterKeyExplicit     bool

	Features      FeatureFlags
	S3            S3Config
	GoogleLogin   OAuthClientConfig
	GoogleDrive   OAuthClientConfig
	EntraLogin    OAuthClientConfig
	GitHubLogin   OAuthClientConfig
	OneDriveDrive OAuthClientConfig
	DropboxDrive  OAuthClientConfig
	BoxDrive      OAuthClientConfig
	YandexDrive   OAuthClientConfig
}

// Load reads configuration from environment variables with safe local defaults.
func Load() *Config {
	envMode := strings.ToLower(envStr("MEOWPAN_ENV", "development"))
	dataDir := envStr("MEOWPAN_DATA_DIR", filepath.Join(".", "data"))
	baseURL := strings.TrimRight(envStr("MEOWPAN_BASE_URL", "http://localhost:5183"), "/")
	dbURL := envStr("MEOWPAN_DATABASE_URL", envStr("DATABASE_URL", filepath.Join(dataDir, "meowpan.db")))
	webDistDir := strings.TrimSpace(os.Getenv("MEOWPAN_WEB_DIST"))
	defaultWebMode := "embedded"
	if webDistDir != "" {
		defaultWebMode = "external"
	}
	webMode := strings.ToLower(envStr("MEOWPAN_WEB_MODE", defaultWebMode))

	rawMasterSeed := strings.TrimSpace(os.Getenv("MEOWPAN_MASTER_KEY"))
	masterExplicit := rawMasterSeed != "" && rawMasterSeed != defaultDevMasterSeed
	masterSeed := rawMasterSeed
	if masterSeed == "" {
		masterSeed = defaultDevMasterSeed
	}
	activeVer := envStr("MEOWPAN_ACTIVE_KEY_VERSION", "v1")
	keys := map[string][]byte{activeVer: derive32Bytes(masterSeed)}

	// Optional explicit versioned KEK keyring: "v1:secret1,v2:secret2"
	if rawRing := strings.TrimSpace(os.Getenv("MEOWPAN_MASTER_KEYS")); rawRing != "" {
		parsed := map[string][]byte{}
		for _, entry := range strings.Split(rawRing, ",") {
			kv := strings.SplitN(strings.TrimSpace(entry), ":", 2)
			if len(kv) == 2 && strings.TrimSpace(kv[0]) != "" && strings.TrimSpace(kv[1]) != "" {
				parsed[strings.TrimSpace(kv[0])] = derive32Bytes(strings.TrimSpace(kv[1]))
			}
		}
		if len(parsed) > 0 {
			keys = parsed
			masterExplicit = true
		}
	}
	if prevSeed := strings.TrimSpace(os.Getenv("MEOWPAN_MASTER_KEY_PREV")); prevSeed != "" {
		prevVer := envStr("MEOWPAN_PREV_KEY_VERSION", "v0")
		if prevVer != activeVer {
			keys[prevVer] = derive32Bytes(prevSeed)
		}
	}
	if _, ok := keys[activeVer]; !ok {
		keys[activeVer] = derive32Bytes(masterSeed)
	}

	sessionSecret := derive32Bytes(envStr("MEOWPAN_SESSION_SECRET", masterSeed+":session"))
	cursorSecret := derive32Bytes(envStr("MEOWPAN_CURSOR_SECRET", masterSeed+":cursor"))

	originsRaw := envStr("MEOWPAN_ALLOWED_ORIGINS", baseURL+",http://localhost:5183,http://127.0.0.1:5183,http://localhost:8080,http://127.0.0.1:8080")
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		if trimmed := strings.TrimRight(strings.TrimSpace(o), "/"); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}

	googleLoginClientID := os.Getenv("MEOWPAN_GOOGLE_LOGIN_CLIENT_ID")
	googleDriveClientID := os.Getenv("MEOWPAN_GOOGLE_DRIVE_CLIENT_ID")
	entraClientID := os.Getenv("MEOWPAN_ENTRA_CLIENT_ID")
	githubClientID := os.Getenv("MEOWPAN_GITHUB_CLIENT_ID")
	oneDriveClientID := os.Getenv("MEOWPAN_ONEDRIVE_CLIENT_ID")
	dropboxClientID := os.Getenv("MEOWPAN_DROPBOX_CLIENT_ID")
	boxClientID := os.Getenv("MEOWPAN_BOX_CLIENT_ID")
	yandexClientID := os.Getenv("MEOWPAN_YANDEX_CLIENT_ID")

	s3Endpoint := os.Getenv("MEOWPAN_S3_ENDPOINT")
	s3Bucket := os.Getenv("MEOWPAN_S3_BUCKET")

	parallelParts := envInt("MEOWPAN_DEFAULT_PARALLEL_PARTS", 10)
	if parallelParts < 1 {
		parallelParts = 1
	} else if parallelParts > 32 {
		parallelParts = 32
	}

	rememberDays := envInt("MEOWPAN_SESSION_REMEMBER_DAYS", 7)
	if rememberDays < 1 {
		rememberDays = 1
	} else if rememberDays > 7 {
		rememberDays = 7
	}

	rawAdminPass := strings.TrimSpace(os.Getenv("MEOWPAN_ADMIN_PASSWORD"))
	adminPassExplicit := rawAdminPass != "" && rawAdminPass != defaultDevAdminPass
	adminPass := rawAdminPass
	if adminPass == "" {
		adminPass = defaultDevAdminPass
	}

	driveAPI := strings.TrimRight(envStr("MEOWPAN_GOOGLE_DRIVE_API_URL", "https://www.googleapis.com/drive/v3"), "/")
	defaultDriveUpload := "https://www.googleapis.com/upload/drive/v3"
	if driveAPI != "https://www.googleapis.com/drive/v3" {
		if strings.HasSuffix(driveAPI, "/drive/v3") {
			defaultDriveUpload = strings.TrimSuffix(driveAPI, "/drive/v3") + "/upload/drive/v3"
		} else {
			defaultDriveUpload = driveAPI + "/upload/drive/v3"
		}
	}
	driveUpload := strings.TrimRight(envStr("MEOWPAN_GOOGLE_DRIVE_UPLOAD_URL", defaultDriveUpload), "/")
	oneDriveTenant := envStr("MEOWPAN_ONEDRIVE_TENANT_ID", "common")

	const defaultCacheL1MaxBytes int64 = 64 << 20
	cacheL1Bytes := envInt64("MEOWPAN_CACHE_L1_BYTES", defaultCacheL1MaxBytes)
	if cacheL1Bytes < 0 {
		cacheL1Bytes = defaultCacheL1MaxBytes
	}

	return &Config{
		Env:             envMode,
		Addr:            envStr("MEOWPAN_ADDR", "127.0.0.1:8080"),
		Role:            envStr("MEOWPAN_ROLE", "all"),
		WebMode:         webMode,
		WebDistDir:      webDistDir,
		BaseURL:         baseURL,
		AllowedOrigins:  origins,
		TrustedProxy:    strings.TrimSpace(os.Getenv("MEOWPAN_TRUSTED_PROXY")),
		DataDir:         dataDir,
		WindowsSyncPath: strings.TrimSpace(os.Getenv("MEOWPAN_WINDOWS_SYNC_PATH")),
		FFmpegPath:      envStr("MEOWPAN_FFMPEG_PATH", "ffmpeg"),
		DatabaseURL:     dbURL,
		RedisURL:        strings.TrimSpace(os.Getenv("MEOWPAN_REDIS_URL")),
		RedisPrefix:     envStr("MEOWPAN_REDIS_PREFIX", "mp:"),
		CacheL1MaxBytes: cacheL1Bytes,
		CookieSecure:    envBool("MEOWPAN_COOKIE_SECURE", strings.HasPrefix(baseURL, "https://")),
		CookieSameSite:  strings.ToLower(envStr("MEOWPAN_COOKIE_SAMESITE", "lax")),
		SessionSecret:   sessionSecret,
		CursorSecret:    cursorSecret,
		MasterKeys:      keys,
		ActiveKeyVer:    activeVer,

		SessionIdleTTL:     time.Duration(envInt("MEOWPAN_SESSION_IDLE_MINUTES", 30)) * time.Minute,
		SessionAbsoluteTTL: time.Duration(envInt("MEOWPAN_SESSION_ABSOLUTE_HOURS", 12)) * time.Hour,
		SessionRememberTTL: time.Duration(rememberDays) * 24 * time.Hour,
		UploadSessionTTL:   24 * time.Hour,
		DefaultChunkBytes:  8 * 1024 * 1024,
		MaxUploadBytes:     5 * 1024 * 1024 * 1024,
		TrashRetentionDays: envInt("MEOWPAN_TRASH_RETENTION_DAYS", 30),

		DefaultParallelParts: parallelParts,

		AdminEmail:            envStr("MEOWPAN_ADMIN_EMAIL", "admin@meowpan.local"),
		AdminPassword:         adminPass,
		AdminPasswordExplicit: adminPassExplicit,
		MasterKeyExplicit:     masterExplicit,

		FeatureDefaultsLoaded: true,
		Features: FeatureFlags{
			RegistrationEnabled: envBool("MEOWPAN_FEATURE_REGISTRATION", true),
			OfflineEnabled:      envBool("MEOWPAN_FEATURE_OFFLINE", true),
			BillingEnabled:      envBool("MEOWPAN_FEATURE_BILLING", true),
			DownloadEnabled:     envBool("MEOWPAN_FEATURE_DOWNLOAD", true),
			DriveEnabled:        envBool("MEOWPAN_FEATURE_DRIVE", true),
		},
		S3: S3Config{
			Enabled:         s3Endpoint != "" && s3Bucket != "",
			Endpoint:        s3Endpoint,
			Region:          envStr("MEOWPAN_S3_REGION", "auto"),
			Bucket:          s3Bucket,
			Prefix:          envStr("MEOWPAN_S3_PREFIX", "meowpan/"),
			AccessKeyID:     os.Getenv("MEOWPAN_S3_ACCESS_KEY"),
			SecretAccessKey: os.Getenv("MEOWPAN_S3_SECRET_KEY"),
			ForcePathStyle:  envBool("MEOWPAN_S3_FORCE_PATH_STYLE", true),
		},
		GoogleLogin: OAuthClientConfig{
			Enabled:      googleLoginClientID != "",
			ClientID:     googleLoginClientID,
			ClientSecret: os.Getenv("MEOWPAN_GOOGLE_LOGIN_CLIENT_SECRET"),
			RedirectURI:  envStr("MEOWPAN_GOOGLE_LOGIN_REDIRECT_URI", baseURL+"/oauth/google/login/callback"),
			AuthBaseURL:  envStr("MEOWPAN_GOOGLE_AUTH_URL", "https://accounts.google.com/o/oauth2/v2/auth"),
			TokenURL:     envStr("MEOWPAN_GOOGLE_TOKEN_URL", "https://oauth2.googleapis.com/token"),
			JWKSURL:      envStr("MEOWPAN_GOOGLE_JWKS_URL", "https://www.googleapis.com/oauth2/v3/certs"),
			RevokeURL:    envStr("MEOWPAN_GOOGLE_REVOKE_URL", "https://oauth2.googleapis.com/revoke"),
		},
		GoogleDrive: OAuthClientConfig{
			Enabled:            googleDriveClientID != "",
			ClientID:           googleDriveClientID,
			ClientSecret:       os.Getenv("MEOWPAN_GOOGLE_DRIVE_CLIENT_SECRET"),
			RedirectURI:        envStr("MEOWPAN_GOOGLE_DRIVE_REDIRECT_URI", baseURL+"/oauth/google/drive/callback"),
			PickerAPIKey:       os.Getenv("MEOWPAN_GOOGLE_PICKER_API_KEY"),
			PickerAppID:        os.Getenv("MEOWPAN_GOOGLE_PICKER_APP_ID"),
			AuthBaseURL:        envStr("MEOWPAN_GOOGLE_AUTH_URL", "https://accounts.google.com/o/oauth2/v2/auth"),
			TokenURL:           envStr("MEOWPAN_GOOGLE_TOKEN_URL", "https://oauth2.googleapis.com/token"),
			RevokeURL:          envStr("MEOWPAN_GOOGLE_REVOKE_URL", "https://oauth2.googleapis.com/revoke"),
			DriveAPIBaseURL:    driveAPI,
			DriveUploadBaseURL: driveUpload,
		},
		EntraLogin: OAuthClientConfig{
			Enabled:      entraClientID != "",
			ClientID:     entraClientID,
			ClientSecret: os.Getenv("MEOWPAN_ENTRA_CLIENT_SECRET"),
			TenantID:     os.Getenv("MEOWPAN_ENTRA_TENANT_ID"),
			RedirectURI:  envStr("MEOWPAN_ENTRA_REDIRECT_URI", baseURL+"/oauth/entra/login/callback"),
		},
		GitHubLogin: OAuthClientConfig{
			Enabled:      githubClientID != "",
			ClientID:     githubClientID,
			ClientSecret: os.Getenv("MEOWPAN_GITHUB_CLIENT_SECRET"),
			RedirectURI:  envStr("MEOWPAN_GITHUB_REDIRECT_URI", baseURL+"/oauth/github/login/callback"),
			AuthBaseURL:  envStr("MEOWPAN_GITHUB_AUTH_URL", "https://github.com/login/oauth/authorize"),
			TokenURL:     envStr("MEOWPAN_GITHUB_TOKEN_URL", "https://github.com/login/oauth/access_token"),
			UserInfoURL:  envStr("MEOWPAN_GITHUB_USERINFO_URL", "https://api.github.com/user"),
		},
		OneDriveDrive: OAuthClientConfig{
			Enabled:         oneDriveClientID != "",
			ClientID:        oneDriveClientID,
			ClientSecret:    os.Getenv("MEOWPAN_ONEDRIVE_CLIENT_SECRET"),
			TenantID:        oneDriveTenant,
			RedirectURI:     envStr("MEOWPAN_ONEDRIVE_REDIRECT_URI", baseURL+"/oauth/onedrive/drive/callback"),
			AuthBaseURL:     envStr("MEOWPAN_ONEDRIVE_AUTH_URL", fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", oneDriveTenant)),
			TokenURL:        envStr("MEOWPAN_ONEDRIVE_TOKEN_URL", fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", oneDriveTenant)),
			DriveAPIBaseURL: strings.TrimRight(envStr("MEOWPAN_ONEDRIVE_API_URL", "https://graph.microsoft.com/v1.0"), "/"),
		},
		DropboxDrive: OAuthClientConfig{
			Enabled:            dropboxClientID != "",
			ClientID:           dropboxClientID,
			ClientSecret:       os.Getenv("MEOWPAN_DROPBOX_CLIENT_SECRET"),
			RedirectURI:        envStr("MEOWPAN_DROPBOX_REDIRECT_URI", baseURL+"/oauth/dropbox/drive/callback"),
			AuthBaseURL:        envStr("MEOWPAN_DROPBOX_AUTH_URL", "https://www.dropbox.com/oauth2/authorize"),
			TokenURL:           envStr("MEOWPAN_DROPBOX_TOKEN_URL", "https://api.dropboxapi.com/oauth2/token"),
			RevokeURL:          envStr("MEOWPAN_DROPBOX_REVOKE_URL", "https://api.dropboxapi.com/2/auth/token/revoke"),
			DriveAPIBaseURL:    strings.TrimRight(envStr("MEOWPAN_DROPBOX_API_URL", "https://api.dropboxapi.com/2"), "/"),
			DriveUploadBaseURL: strings.TrimRight(envStr("MEOWPAN_DROPBOX_CONTENT_URL", "https://content.dropboxapi.com/2"), "/"),
		},
		BoxDrive: OAuthClientConfig{
			Enabled:            boxClientID != "",
			ClientID:           boxClientID,
			ClientSecret:       os.Getenv("MEOWPAN_BOX_CLIENT_SECRET"),
			RedirectURI:        envStr("MEOWPAN_BOX_REDIRECT_URI", baseURL+"/oauth/box/drive/callback"),
			AuthBaseURL:        envStr("MEOWPAN_BOX_AUTH_URL", "https://account.box.com/api/oauth2/authorize"),
			TokenURL:           envStr("MEOWPAN_BOX_TOKEN_URL", "https://api.box.com/oauth2/token"),
			RevokeURL:          envStr("MEOWPAN_BOX_REVOKE_URL", "https://api.box.com/oauth2/revoke"),
			DriveAPIBaseURL:    strings.TrimRight(envStr("MEOWPAN_BOX_API_URL", "https://api.box.com/2.0"), "/"),
			DriveUploadBaseURL: strings.TrimRight(envStr("MEOWPAN_BOX_UPLOAD_URL", "https://upload.box.com/api/2.0"), "/"),
		},
		YandexDrive: OAuthClientConfig{
			Enabled:         yandexClientID != "",
			ClientID:        yandexClientID,
			ClientSecret:    os.Getenv("MEOWPAN_YANDEX_CLIENT_SECRET"),
			RedirectURI:     envStr("MEOWPAN_YANDEX_REDIRECT_URI", baseURL+"/oauth/yandex_disk/drive/callback"),
			AuthBaseURL:     envStr("MEOWPAN_YANDEX_AUTH_URL", "https://oauth.yandex.com/authorize"),
			TokenURL:        envStr("MEOWPAN_YANDEX_TOKEN_URL", "https://oauth.yandex.com/token"),
			DriveAPIBaseURL: strings.TrimRight(envStr("MEOWPAN_YANDEX_API_URL", "https://cloud-api.yandex.net/v1/disk"), "/"),
		},
	}
}

// Validate enforces fail-closed security invariants in production mode.
func (c *Config) Validate() error {
	if c == nil {
		return errors.New("nil config")
	}
	if c.CookieSameSite == "none" && !c.CookieSecure {
		return errors.New("MEOWPAN_COOKIE_SAMESITE=none requires MEOWPAN_COOKIE_SECURE=true")
	}
	if c.Env == "production" {
		if !c.MasterKeyExplicit {
			return errors.New("production requires explicit MEOWPAN_MASTER_KEY or MEOWPAN_MASTER_KEYS")
		}
		if !c.CookieSecure {
			return errors.New("production requires MEOWPAN_COOKIE_SECURE=true over HTTPS")
		}
		if !strings.HasPrefix(strings.ToLower(c.BaseURL), "https://") {
			return fmt.Errorf("production requires HTTPS MEOWPAN_BASE_URL, got %q", c.BaseURL)
		}
	}
	return nil
}

func derive32Bytes(seed string) []byte {
	sum := sha256.Sum256([]byte(seed))
	return sum[:]
}

// RandomHex generates n random bytes encoded as hex.
func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes"
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envInt64(key string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

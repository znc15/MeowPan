package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/meowpan/server/internal/admin"
	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/drive"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/notify"
	"github.com/meowpan/server/internal/oauth"
	"github.com/meowpan/server/internal/shares"
	"github.com/meowpan/server/internal/storage"
	"github.com/meowpan/server/internal/trash"
	"github.com/meowpan/server/web"
)

type ServerApp struct {
	Config        *config.Config
	DB            *db.DB
	Cache         *cache.Cache
	Handler       http.Handler
	JobRunner     *jobs.Runner
	Notifications *notify.Service
	Metrics       *httpwrap.Metrics
}

// BuildApp wires all MeowPan services, middleware, embedded/external SPA serving, and background worker handlers.
func BuildApp(ctx context.Context, cfg *config.Config, openapiPath string) (*ServerApp, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}
	database, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if err := database.Migrate(ctx); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("seed db: %w", err)
	}

	logger := httpwrap.NewLogger()
	metrics := httpwrap.NewMetrics()
	appCache, err := cache.New(cache.Options{
		RedisURL:    cfg.RedisURL,
		RedisPrefix: cfg.RedisPrefix,
		L1MaxBytes:  cfg.CacheL1MaxBytes,
	})
	if err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("init cache: %w", err)
	}
	database.UseCache(appCache)
	metrics.UseCache(appCache)

	authSvc := auth.NewService(database, cfg)
	authSvc.UseCache(appCache)
	storageReg := storage.NewRegistry(database, cfg)
	jobRunner := jobs.NewRunner(database, storageReg, logger)
	jobRunner.UseCache(appCache)

	vault, err := oauth.NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		_ = appCache.Close()
		_ = database.Close()
		return nil, fmt.Errorf("init token vault: %w", err)
	}
	oauthSvc := oauth.NewService(database, cfg, authSvc, vault, nil)
	driveSvc := drive.NewService(database, cfg, authSvc, vault, jobRunner, nil)
	filesSvc := files.NewService(database, cfg, authSvc, storageReg, jobRunner)
	filesSvc.UseCache(appCache)
	sharesSvc := shares.NewService(database, cfg, authSvc, storageReg)
	sharesSvc.UseFiles(filesSvc)
	jobRunner.RegisterCopyHandler(filesSvc.RunCopyJob, filesSvc.ReconcileCopies)
	trashSvc := trash.NewService(database, cfg, authSvc, storageReg, jobRunner)
	adminSvc := admin.NewService(database, cfg, authSvc, storageReg, metrics)
	adminSvc.UseCache(appCache)

	adminSvc.UseRunner(jobRunner)
	jobRunner.ConfigureOffline(cfg, filesSvc, nil)
	jobRunner.RegisterHandler("revoke_drive_token", driveSvc.HandleRevokeJob)

	mux := http.NewServeMux()
	clientPath := cfg.WindowsSyncPath
	if clientPath == "" {
		if exe, e := os.Executable(); e == nil {
			clientPath = filepath.Join(filepath.Dir(exe), "MeowPan.Sync.exe")
		}
	}
	clientStat, clientErr := os.Stat(clientPath)
	hasClient := clientErr == nil && clientStat.Mode().IsRegular()
	mux.HandleFunc("GET /api/v1/desktop/windows", func(w http.ResponseWriter, r *http.Request) {
		st, e := db.Settings(r.Context(), database, cfg)
		if e != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		if !st.DownloadEnabled || !hasClient {
			httpwrap.WriteError(w, r, domain.NewAPIError(404, domain.CodeResourceNotFound, "本站未提供 Windows 客户端", false))
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="MeowPan.Sync.exe"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, clientPath)
	})

	// Health & observability endpoints
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := database.SQL.PingContext(pingCtx); err != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "数据库连接异常", true))
			return
		}
		httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
			"status":   "ok",
			"role":     cfg.Role,
			"web_mode": cfg.WebMode,
			"embedded": web.HasEmbedded(),
			"dialect":  string(database.Dialect),
			"cache": map[string]any{
				"backend":  appCache.Backend(),
				"redis_ok": appCache.RedisHealthy(pingCtx),
			},
			"time": domain.NowUTC(),
		})
	})
	mux.HandleFunc("GET /metrics", metrics.RenderPrometheus)

	// OpenAPI 3.1 spec endpoint (reads disk override first, falls back to compiled-in single-binary spec)
	mux.HandleFunc("GET /api/v1/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := readOpenAPISpec(openapiPath)
		if readErr != nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "OpenAPI 契约文件未找到", false))
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("X-Request-Id", httpwrap.RequestID(r.Context()))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	// Bootstrap endpoint (site feature flags, needs_setup first-admin signal, OAuth providers, optional session)
	mux.Handle("GET /api/v1/bootstrap", authSvc.OptionalAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st, err := db.Settings(r.Context(), database, cfg)
		if err != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		uid := ""
		if p := domain.PrincipalFromContext(r.Context()); p != nil {
			uid = p.UserID
		}
		providers, err := db.PublicProviders(r.Context(), database, cfg, uid)
		if err != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		captchaCfg, err := db.Captcha(r.Context(), database)
		if err != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		features := cfg.Features
		features.RegistrationEnabled = st.RegistrationEnabled
		features.DriveEnabled = st.DriveEnabled
		features.PublicShareEnabled = st.PublicShareEnabled
		features.OfflineEnabled = st.OfflineEnabled
		features.BillingEnabled = st.BillingEnabled
		features.DownloadEnabled = st.DownloadEnabled
		features.WindowsSyncAvailable = hasClient && st.DownloadEnabled
		features.PasswordResetEnabled = authSvc.PasswordResetEnabled(r.Context())
		features.EmailVerificationRequired, features.SMTPConfigured = authSvc.EmailVerificationRequired(r.Context())
		features.DriveEnabled = false
		if uid != "" {
			var drive, share, offline int
			if err := database.QueryRow(r.Context(), `SELECT g.drive_enabled,g.share_enabled,g.allow_remote_download FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=?`, uid).Scan(&drive, &share, &offline); err != nil {
				httpwrap.WriteError(w, r, nil)
				return
			}
			features.DriveEnabled = features.DriveEnabled && drive == 1
			features.PublicShareEnabled = features.PublicShareEnabled && share == 1
			features.OfflineEnabled = features.OfflineEnabled && offline == 1
		}
		var needsSetup bool
		if uid == "" {
			if err := database.QueryRow(r.Context(), `SELECT NOT EXISTS(SELECT 1 FROM users)`).Scan(&needsSetup); err != nil {
				httpwrap.WriteError(w, r, nil)
				return
			}
		}
		resp := map[string]any{
			"brand": st.SiteName, "site_subtitle": st.SiteSubtitle, "site_announcement": st.SiteAnnouncement,
			"branding": map[string]any{
				"site_name":                  st.SiteName,
				"site_subtitle":              st.SiteSubtitle,
				"site_url":                   st.SiteURL,
				"site_seo_title":             st.SiteSEOTitle,
				"site_seo_description":       st.SiteSEODescription,
				"site_seo_keywords":          st.SiteSEOKeywords,
				"site_footer_html":           st.SiteFooterHTML,
				"site_terms_url":             st.SiteTermsURL,
				"site_privacy_url":           st.SitePrivacyURL,
				"site_logo_light":            st.SiteLogoLight,
				"site_logo_dark":             st.SiteLogoDark,
				"site_favicon":               st.SiteFavicon,
				"site_icon_192":              st.SiteIcon192,
				"site_icon_512":              st.SiteIcon512,
				"require_email_verification": st.RequireEmailVerification,
			},
			"needs_setup":     needsSetup,
			"web_mode":        cfg.WebMode,
			"features":        features,
			"captcha":         db.PublicCaptcha(captchaCfg),
			"oauth_providers": providers,
			"authenticated":   false,
		}
		if p := domain.PrincipalFromContext(r.Context()); p != nil {
			if user, apiErr := authSvc.GetUserByID(r.Context(), p.UserID); apiErr == nil {
				policies, ae := storageReg.ListUserPolicies(r.Context(), p.UserID)
				if ae != nil {
					httpwrap.WriteError(w, r, ae)
					return
				}
				resp["authenticated"] = true
				resp["user"] = user
				resp["csrf_token"] = p.CSRFToken
				resp["policies"] = policies
			}
		}
		httpwrap.WriteJSON(w, r, http.StatusOK, resp)
	})))

	// Keep collection counts independent of the authentication critical path.
	mux.Handle("GET /api/v1/workspace/counts", authSvc.RequireAuth(httpwrap.Endpoint(http.StatusOK, func(r *http.Request) (any, error) {
		uid := domain.PrincipalFromContext(r.Context()).UserID
		links, err := sharesSvc.CountVisible(r.Context(), uid)
		if err != nil {
			return nil, err
		}
		roots, err := trashSvc.CountRoots(r.Context(), uid)
		if err != nil {
			return nil, err
		}
		return map[string]int{"shares": links, "trash": roots}, nil
	})))

	// Register all domain routes
	authSvc.RegisterRoutes(mux)
	storageReg.RegisterRoutes(mux, authSvc)
	filesSvc.RegisterRoutes(mux)
	sharesSvc.RegisterRoutes(mux)
	trashSvc.RegisterRoutes(mux)
	oauthSvc.RegisterRoutes(mux)
	driveSvc.RegisterRoutes(mux)
	jobRunner.RegisterRoutes(mux, authSvc)
	adminSvc.RegisterRoutes(mux)
	mux.HandleFunc("GET /api/v1/public/site-assets/{slot}", adminSvc.HandleServeSiteAsset)
	notifications := notify.NewService(database, cfg, authSvc)
	notifications.RegisterRoutes(mux)

	// Cloudreve-style SPA serving: external directory override, compiled-in embed.FS, or api-only
	switch cfg.WebMode {
	case "api-only":
		// Standalone frontend mode: only API/OAuth/metrics routes are served.
	case "external":
		if cfg.WebDistDir != "" {
			registerSPAFS(mux, os.DirFS(cfg.WebDistDir), database, cfg, false)
		}
	default: // "embedded"
		if cfg.WebDistDir != "" {
			registerSPAFS(mux, os.DirFS(cfg.WebDistDir), database, cfg, false)
		} else if embeddedFS, fsErr := web.DistFS(); fsErr == nil {
			registerSPAFS(mux, embeddedFS, database, cfg, true)
		}
	}

	handler := httpwrap.Middleware(logger, metrics, cfg.AllowedOrigins, cfg.TrustedProxy)(mux)
	return &ServerApp{
		Config:        cfg,
		DB:            database,
		Cache:         appCache,
		Handler:       handler,
		JobRunner:     jobRunner,
		Notifications: notifications,
		Metrics:       metrics,
	}, nil
}

func readOpenAPISpec(explicitPath string) ([]byte, error) {
	candidates := []string{}
	if explicitPath != "" {
		candidates = append(candidates, explicitPath)
	}
	candidates = append(candidates,
		filepath.Join("api", "openapi.yaml"),
		filepath.Join("..", "api", "openapi.yaml"),
	)
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	if spec := web.OpenAPISpec(); len(spec) > 0 {
		return spec, nil
	}
	return nil, os.ErrNotExist
}

var version = "dev"

func main() {
	versionFlag := flag.Bool("version", false, "print the MeowPan version and exit")
	cfg := config.Load()
	roleFlag := flag.String("role", cfg.Role, "runtime role: all | api | worker")
	addrFlag := flag.String("addr", cfg.Addr, "HTTP listen address")
	webModeFlag := flag.String("web-mode", cfg.WebMode, "frontend serving mode: embedded | external | api-only")
	webDistFlag := flag.String("web-dist", cfg.WebDistDir, "external frontend dist directory (used in external mode)")
	openapiFlag := flag.String("openapi", "", "path to openapi.yaml")
	flag.Parse()
	if *versionFlag {
		fmt.Println("MeowPan " + version)
		return
	}

	cfg.Role = strings.ToLower(strings.TrimSpace(*roleFlag))
	cfg.Addr = strings.TrimSpace(*addrFlag)
	cfg.WebMode = strings.ToLower(strings.TrimSpace(*webModeFlag))
	cfg.WebDistDir = strings.TrimSpace(*webDistFlag)

	if cfg.Role != "all" && cfg.Role != "api" && cfg.Role != "worker" {
		fmt.Fprintf(os.Stderr, "invalid --role %q: expected all, api, or worker\n", cfg.Role)
		os.Exit(2)
	}
	if cfg.WebMode != "embedded" && cfg.WebMode != "external" && cfg.WebMode != "api-only" {
		fmt.Fprintf(os.Stderr, "invalid --web-mode %q: expected embedded, external, or api-only\n", cfg.WebMode)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := BuildApp(ctx, cfg, *openapiFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "startup failed: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = app.DB.Close() }()
	defer func() { _ = app.Cache.Close() }()
	defer jobs.ShutdownManaged()

	if cfg.Role == "all" || cfg.Role == "worker" {
		var workers sync.WaitGroup
		workers.Go(func() { app.JobRunner.Start(ctx) })
		workers.Go(func() { app.Notifications.Run(ctx) })
		// Allow interrupted work to return its lease before closing the database.
		defer workers.Wait()
	}

	if cfg.Role == "worker" {
		fmt.Fprintf(os.Stdout, "MeowPan worker started (dialect=%s)\n", app.DB.Dialect)
		<-ctx.Done()
		return
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stdout, "MeowPan server listening on http://%s (role=%s, web_mode=%s, embedded=%v, dialect=%s)\n",
			cfg.Addr, cfg.Role, cfg.WebMode, web.HasEmbedded(), app.DB.Dialect)
		if serveErr := srv.ListenAndServe(); serveErr != nil && serveErr != http.ErrServerClosed {
			errCh <- serveErr
		}
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	case serveErr := <-errCh:
		fmt.Fprintf(os.Stderr, "server error: %v\n", serveErr)
		os.Exit(1)
	}
}

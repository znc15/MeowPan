package auth

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"
	"time"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
)

func newCachedTestEnv(t *testing.T, mutate func(*config.Config)) (*testEnv, *cache.Cache) {
	t.Helper()
	env := newTestEnv(t, mutate)
	c, err := cache.New(cache.Options{L1MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	env.database.UseCache(c)
	env.svc.UseCache(c)
	return env, c
}

func TestSessionCacheDebounceShortTTLAndInstantInvalidation(t *testing.T) {
	// 1. Debounced DB last_seen_at touch + L1 cache hits on repeated authenticated requests.
	env, c := newCachedTestEnv(t, nil)
	u := register(t, env, "cached@example.com", "Cached User", "password123")

	// First /me populates cache (cache miss -> DB touch).
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u.cookie}, nil), http.StatusOK)
	var seen1 string
	if err := env.database.QueryRow(context.Background(), `SELECT last_seen_at FROM sessions WHERE token_hash = ?`, sha256Hex(u.cookie.Value)).Scan(&seen1); err != nil {
		t.Fatal(err)
	}
	hitsBefore := c.L1Hits.Load()

	// Next 5 requests hit L1 cache and must NOT rewrite sessions.last_seen_at within debounce window.
	for range 5 {
		requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u.cookie}, nil), http.StatusOK)
	}
	if c.L1Hits.Load() < hitsBefore+5 {
		t.Fatalf("expected >=5 session L1 hits, before=%d after=%d", hitsBefore, c.L1Hits.Load())
	}
	var seen2 string
	if err := env.database.QueryRow(context.Background(), `SELECT last_seen_at FROM sessions WHERE token_hash = ?`, sha256Hex(u.cookie.Value)).Scan(&seen2); err != nil {
		t.Fatal(err)
	}
	if seen1 != seen2 {
		t.Fatalf("expected DB touch debounced within 60s window, got %q -> %q", seen1, seen2)
	}

	// 2. Instant invalidation on logout.
	requireStatus(t, doRequest(t, env.mux, http.MethodPost, "/api/v1/auth/logout", nil, []*http.Cookie{u.cookie}, map[string]string{"X-CSRF-Token": u.csrf}), http.StatusNoContent)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{u.cookie}, nil), http.StatusUnauthorized)

	// 3. Instant invalidation on revokeOtherSessions & changePassword.
	l1, csrf1 := login(t, env, u.email, "password123", false)
	requireStatus(t, l1, http.StatusOK)
	ck1 := sessionCookie(t, l1)
	l2, csrf2 := login(t, env, u.email, "password123", false)
	requireStatus(t, l2, http.StatusOK)
	ck2 := sessionCookie(t, l2)
	// Warm both sessions in L1 cache.
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{ck1}, nil), http.StatusOK)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{ck2}, nil), http.StatusOK)

	// Revoke other sessions from ck2 -> ck1 must be rejected IMMEDIATELY despite being cached!
	requireStatus(t, doRequest(t, env.mux, http.MethodDelete, "/api/v1/auth/sessions", nil, []*http.Cookie{ck2}, map[string]string{"X-CSRF-Token": csrf2}), http.StatusNoContent)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{ck1}, nil), http.StatusUnauthorized)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{ck2}, nil), http.StatusOK)
	_ = csrf1

	// Admin disable + auth version invalidation immediately kicks cached session ck2.
	if _, err := env.database.Exec(context.Background(), `UPDATE users SET status = 'disabled' WHERE id = ?`, u.id); err != nil {
		t.Fatal(err)
	}
	db.InvalidateUserAuthWithCache(context.Background(), c, u.id)
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{ck2}, nil), http.StatusUnauthorized)

	// 4. Short idle TTL (1s) respects rolling touch & strict expiry identically to uncached mode.
	shortEnv, _ := newCachedTestEnv(t, func(cfg *config.Config) {
		cfg.SessionIdleTTL = 800 * time.Millisecond
		cfg.SessionAbsoluteTTL = 10 * time.Second
	})
	su := register(t, shortEnv, "short@example.com", "Short", "password123")
	requireStatus(t, doRequest(t, shortEnv.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{su.cookie}, nil), http.StatusOK)
	// Sleep 350ms (> idleTTL/4 = 200ms) -> rolling DB touch extends idle expiry!
	time.Sleep(350 * time.Millisecond)
	requireStatus(t, doRequest(t, shortEnv.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{su.cookie}, nil), http.StatusOK)
	// Sleep 900ms (> idleTTL = 800ms) -> strictly expired on cache check!
	time.Sleep(900 * time.Millisecond)
	requireStatus(t, doRequest(t, shortEnv.mux, http.MethodGet, "/api/v1/auth/me", nil, []*http.Cookie{su.cookie}, nil), http.StatusUnauthorized)
}

func TestAvatarCacheServeAndInvalidation(t *testing.T) {
	env, c := newCachedTestEnv(t, nil)
	u := register(t, env, "avatar@example.com", "Av", "password123")

	makePNG := func(col color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				img.SetRGBA(x, y, col)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}

	raw1 := makePNG(color.RGBA{R: 220, G: 30, B: 30, A: 255})
	if _, ae := SaveUserAvatar(context.Background(), env.database, u.id, raw1); ae != nil {
		t.Fatalf("save avatar1: %v", ae)
	}

	// First GET populates avatar cache; second GET hits L1 cache.
	r1 := doRequest(t, env.mux, http.MethodGet, "/api/v1/avatars/"+u.id, nil, nil, nil)
	requireStatus(t, r1, http.StatusOK)
	etag1 := r1.header.Get("ETag")
	hitsBefore := c.L1Hits.Load()
	r2 := doRequest(t, env.mux, http.MethodGet, "/api/v1/avatars/"+u.id, nil, nil, nil)
	requireStatus(t, r2, http.StatusOK)
	if c.L1Hits.Load() <= hitsBefore {
		t.Fatal("expected avatar L1 cache hit on second GET")
	}

	// Upload new avatar -> cache immediately invalidated, new ETag returned.
	raw2 := makePNG(color.RGBA{R: 20, G: 180, B: 40, A: 255})
	if _, ae := SaveUserAvatar(context.Background(), env.database, u.id, raw2); ae != nil {
		t.Fatalf("save avatar2: %v", ae)
	}
	r3 := doRequest(t, env.mux, http.MethodGet, "/api/v1/avatars/"+u.id, nil, nil, nil)
	requireStatus(t, r3, http.StatusOK)
	if r3.header.Get("ETag") == etag1 {
		t.Fatal("expected refreshed ETag after avatar update")
	}

	// Delete avatar -> cache immediately invalidated -> 404.
	if ae := DeleteUserAvatar(context.Background(), env.database, u.id); ae != nil {
		t.Fatalf("delete avatar: %v", ae)
	}
	requireStatus(t, doRequest(t, env.mux, http.MethodGet, "/api/v1/avatars/"+u.id, nil, nil, nil), http.StatusNotFound)
}

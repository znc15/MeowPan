package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestDeviceAccountIsolation(t *testing.T) {
	e := newTestEnv(t, nil)
	a := register(t, e, "a@example.com", "Work", "password123")
	b := register(t, e, "b@example.com", "Home", "password123")
	const root = "/api/v1/auth/accounts"
	request := func(method, path string, body any, csrf string, cookies ...*http.Cookie) testResponse {
		return doRequest(t, e.mux, method, path, body, cookies, map[string]string{"X-CSRF-Token": csrf})
	}
	creds := map[string]string{"email": b.email, "password": "password123"}
	requireStatus(t, request("POST", root+"/login", creds, "", a.cookie), 403)
	added := request("POST", root+"/login", creds, a.csrf, a.cookie)
	requireStatus(t, added, 200)
	device := findCookie(added.cookies, accountCookie)
	if device == nil || !device.HttpOnly {
		t.Fatal("missing account proof")
	}
	active := sessionCookie(t, added)
	csrf := dataMap(t, added)["csrf_token"].(string)
	requireStatus(t, request("GET", root, nil, "", a.cookie), 401)
	if len(dataList(t, request("GET", root, nil, "", active))) != 1 {
		t.Fatal("listed parked session without device proof")
	}
	list := dataList(t, request("GET", root, nil, "", active, device))
	if len(list) != 2 || !list[0].(map[string]any)["current"].(bool) || list[1].(map[string]any)["email"] != a.email {
		t.Fatalf("wrong device accounts: %v", list)
	}
	first := root + "/" + list[1].(map[string]any)["id"].(string)
	second := root + "/" + list[0].(map[string]any)["id"].(string)
	requireStatus(t, request("POST", first+"/switch", nil, csrf, active), 403)
	requireStatus(t, request("POST", first+"/switch", nil, b.csrf, b.cookie, device), 404)
	requireStatus(t, request("POST", first+"/switch", nil, a.csrf, active, device), 403)
	ctx := context.Background()
	if _, err := e.database.Exec(ctx, "UPDATE users SET status='disabled' WHERE id=?", a.id); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, request("POST", first+"/switch", nil, csrf, active, device), 404)
	if _, err := e.database.Exec(ctx, "UPDATE users SET status='active' WHERE id=?", a.id); err != nil {
		t.Fatal(err)
	}
	old := formatTime(time.Now().Add(-time.Hour))
	if _, err := e.database.Exec(ctx, "UPDATE sessions SET last_auth_at=? WHERE user_id=?", old, a.id); err != nil {
		t.Fatal(err)
	}
	got := request("POST", first+"/switch", nil, csrf, active, device)
	requireStatus(t, got, 200)
	current := sessionCookie(t, got)
	newCSRF := dataMap(t, got)["csrf_token"].(string)
	if current.Value == a.cookie.Value || newCSRF == a.csrf || newCSRF == csrf {
		t.Fatal("credentials not rotated")
	}
	me := dataMap(t, request("GET", "/api/v1/auth/me", nil, "", current))
	if me["user"].(map[string]any)["id"] != a.id {
		t.Fatal("wrong switched principal")
	}
	var stamp string
	if err := e.database.QueryRow(ctx, "SELECT last_auth_at FROM sessions WHERE token_hash=?", hashToken(current.Value)).Scan(&stamp); err != nil || stamp != old {
		t.Fatal("switch extended recent authentication")
	}
	requireStatus(t, request("GET", root, nil, "", active), 401)
	requireStatus(t, request("GET", root, nil, "", a.cookie), 401)
	requireStatus(t, request("DELETE", second, nil, newCSRF, current, device), 204)
	requireStatus(t, request("POST", second+"/switch", nil, newCSRF, current, device), 404)
	requireStatus(t, request("GET", root, nil, "", b.cookie), 200)
}

func TestDomainPolicyAndRegistrationProof(t *testing.T) {
	e := newTestEnv(t, nil)
	user := register(t, e, "member@example.org", "User", "password123")
	admin, _ := login(t, e, e.cfg.AdminEmail, e.cfg.AdminPassword, false)
	requireStatus(t, admin, 200)
	adminCookie := sessionCookie(t, admin)
	csrf := dataMap(t, admin)["csrf_token"].(string)
	const path = "/api/v1/admin/settings/registration-domains"
	policy := map[string]any{"allow": []string{"Example.COM.", "bad.com"}, "deny": []string{"BAD.com"}, "smtp_host": "mail.example.org", "smtp_from": "sender@example.org", "smtp_username": "sender", "smtp_password": "private-value"}
	requireStatus(t, doRequest(t, e.mux, "PUT", path, policy, []*http.Cookie{user.cookie}, map[string]string{"X-CSRF-Token": user.csrf}), 403)
	put := func() testResponse {
		return doRequest(t, e.mux, "PUT", path, policy, []*http.Cookie{adminCookie}, map[string]string{"X-CSRF-Token": csrf})
	}
	resp := put()
	requireStatus(t, resp, 200)
	if strings.Contains(string(resp.raw), "private-value") || strings.Contains(string(resp.raw), "password_enc") {
		t.Fatal("response exposed password")
	}
	delete(policy, "smtp_password")
	requireStatus(t, put(), 200)
	cfg, err := db.Registration(context.Background(), e.database)
	if err != nil || cfg.PasswordEnc == "" || strings.Contains(cfg.PasswordEnc, "private-value") {
		t.Fatal("password not sealed/preserved")
	}
	if cfg.Permits("a@example.com", false) || cfg.Permits("a@sub.example.com", true) || cfg.Permits("a@notexample.com", true) || cfg.Permits("a@bad.com", true) || !cfg.Permits("a@EXAMPLE.COM", true) {
		t.Fatal("domain policy mismatch")
	}
	delivered := map[string]string{}
	e.svc.sendCode = func(_ context.Context, c db.RegistrationPolicy, secret, email, code string) error {
		if secret != "private-value" || c.Port != 587 {
			t.Fatal("invalid SMTP config")
		}
		delivered[email] = code
		return nil
	}
	reg := func(email, code string) testResponse {
		return doRequest(t, e.mux, "POST", "/api/v1/auth/register", map[string]string{"name": "Name", "email": email, "password": "password123", "verification_code": code}, nil, nil)
	}
	send := func(email string) testResponse {
		return doRequest(t, e.mux, "POST", "/api/v1/auth/registration-code", map[string]string{"email": email}, nil, nil)
	}
	const email = "name@example.com"
	requireErrorCode(t, reg(email, ""), "EMAIL_VERIFICATION_REQUIRED")
	requireStatus(t, send(email), 204)
	requireStatus(t, send(email), 429)
	if len(delivered[email]) != 6 {
		t.Fatal("missing verification email")
	}
	requireFieldError(t, reg("other@example.com", delivered[email]), "verification_code")
	requireStatus(t, reg(email, delivered[email]), 201)
	requireFieldError(t, reg(email, delivered[email]), "verification_code")
	requireStatus(t, send("new@bad.com"), 204)
	requireStatus(t, reg("new@bad.com", delivered["new@bad.com"]), 403)
	resp, _ = login(t, e, user.email, "password123", false)
	requireStatus(t, resp, 200)
	policy["allow"] = []string{"*.example.com"}
	requireFieldError(t, put(), "allow")
	e.svc.sendCode = func(context.Context, db.RegistrationPolicy, string, string, string) error {
		return context.DeadlineExceeded
	}
	requireErrorCode(t, send("unavailable@example.com"), domain.CodeProviderError)
}

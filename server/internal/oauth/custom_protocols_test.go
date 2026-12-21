package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func boolPtr(v bool) *bool { return &v }

func TestMIAOMCPassportFlow(t *testing.T) {
	const (
		appID     = "miaomc-app-1"
		appSecret = "miaomc-super-secret"
	)
	var mu sync.Mutex
	var requireEmail bool
	var emailValue string
	var customHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		wantEmail := requireEmail
		respEmail := emailValue
		hdrName := customHeader
		mu.Unlock()

		appHdr := defaultMIAOMCAppIDHeader
		if hdrName != "" {
			appHdr = hdrName
		}
		gotApp := r.Header.Get(appHdr)
		gotNonce := r.Header.Get(defaultMIAOMCNonceHeader)
		gotSig := r.Header.Get(defaultMIAOMCSigHeader)
		gotExp := r.Header.Get(defaultMIAOMCExpiredHeader)
		exp, err := strconv.ParseInt(gotExp, 10, 64)
		if err != nil || gotApp != appID || gotNonce == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rawBody, _ := io.ReadAll(r.Body)
		wantSig := miaomcSign(appID, appSecret, gotNonce, exp, string(rawBody))
		if gotSig != wantSig {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/api/v1/oauth/ticket/generate":
			var req struct {
				RedirectURL string `json:"redirect_url"`
			}
			_ = json.Unmarshal(rawBody, &req)
			if !strings.HasSuffix(req.RedirectURL, "/oauth/miaomc-game/login/callback") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"ticket":      "tkt-" + gotNonce[:8],
					"redirect_to": "https://passport.miaomc.cn/authorize?ticket=tkt-" + gotNonce[:8],
				},
			})
		case "/api/v1/oauth/ticket/redeem":
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.Unmarshal(rawBody, &req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"introspect_token": "intro-" + req.Ticket,
				},
			})
		case "/api/v1/oauth/introspect/redeem":
			if !strings.HasPrefix(r.Header.Get(defaultMIAOMCIntroHeader), "intro-") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"introspect_data": map[string]any{
						"app_id":       appID,
						"subject_type": "player",
						"subject_id":   "42001",
						"subject_name": "SteveMC",
					},
					"required_data": map[string]any{
						"display_name": "Steve MC",
						"username":     "stevemc",
						"email":        "",
						"player":       map[string]any{"uuid": "u-1", "name": "SteveMC"},
					},
				},
			})
		case "/api/v1/oauth/introspect/require":
			if !wantEmail {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data":   map[string]any{"email": respEmail},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	sealed, err := cfg.Seal(appSecret, "login:miaomc-game")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := srv.URL + "/api/v1"
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
			VALUES('miaomc-game','MIAOMC','login','miaomc',?,?,?,?,'',?,'[]',0,0,1,?)`,
			baseURL+"/"+appID, baseURL+"/oauth/ticket/generate", baseURL+"/oauth/ticket/redeem", baseURL+"/oauth/introspect/redeem",
			cfg.BaseURL+"/oauth/miaomc-game/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:miaomc-game", db.LoginConfig{
			ClientID:      appID,
			SecretEnc:     sealed,
			BaseURL:       baseURL,
			RequireEmail:  boolPtr(false),
			MIAOMCHeaders: &db.MIAOMCHeaders{AppID: "x-alt-app-id"},
		}, "usr-admin", now)
	})
	if err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	customHeader = "x-alt-app-id"
	mu.Unlock()

	authSvc := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, authSvc)

	// Start flow (without email scope -> synthesizes non-routable local email)
	rec, data, sid := doStart(t, mux, "miaomc-game", "login", "/files", nil)
	if rec.Code != 200 || sid == nil {
		t.Fatalf("start failed: %d %s", rec.Code, rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	ticket := u.Query().Get("ticket")
	if ticket == "" {
		t.Fatalf("missing ticket in authorize_url: %s", data.AuthorizeURL)
	}

	// Wrong session cookie must be rejected
	badReq := httptest.NewRequest(http.MethodGet, "/oauth/miaomc-game/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
	badReq.AddCookie(&http.Cookie{Name: oauthSIDCookieName, Value: "wrong-sid-value-123456"})
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("session mismatch expected 400 got %d", badRec.Code)
	}

	// Valid callback creates user with deterministic synthetic email
	cbReq := httptest.NewRequest(http.MethodGet, "/oauth/miaomc-game/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
	cbReq.AddCookie(sid)
	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusSeeOther || cbRec.Header().Get("Location") != "/files" {
		t.Fatalf("unexpected callback result: %d %q %s", cbRec.Code, cbRec.Header().Get("Location"), cbRec.Body.String())
	}

	var email, name, subject string
	if err := database.QueryRow(ctx, `SELECT u.email,u.name,i.subject FROM users u JOIN user_identities i ON i.user_id=u.id WHERE i.provider_key='miaomc-game'`).Scan(&email, &name, &subject); err != nil {
		t.Fatalf("query miaomc user: %v", err)
	}
	if !strings.HasSuffix(email, "@oauth.meowpan.local") || !strings.HasPrefix(email, "miaomc-game_") || name != "Steve MC" || subject != "player:42001" {
		t.Fatalf("unexpected miaomc user: email=%q name=%q subject=%q", email, name, subject)
	}

	// Replay of the same ticket must be rejected
	replayReq := httptest.NewRequest(http.MethodGet, "/oauth/miaomc-game/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
	replayReq.AddCookie(sid)
	replayRec := httptest.NewRecorder()
	mux.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("replay expected 400 got %d", replayRec.Code)
	}

	// Subsequent login reuses the existing user
	rec2, data2, sid2 := doStart(t, mux, "miaomc-game", "login", "/files", nil)
	if rec2.Code != 200 {
		t.Fatal(rec2.Body.String())
	}
	u2, _ := url.Parse(data2.AuthorizeURL)
	cb2 := httptest.NewRequest(http.MethodGet, "/oauth/miaomc-game/login/callback?passport-ticket="+url.QueryEscape(u2.Query().Get("ticket")), nil)
	cb2.AddCookie(sid2)
	cb2Rec := httptest.NewRecorder()
	mux.ServeHTTP(cb2Rec, cb2)
	if cb2Rec.Code != http.StatusSeeOther || authSvc.sessionCount() != 2 || authSvc.createCalls[0] != authSvc.createCalls[1] {
		t.Fatalf("second login mismatch: code=%d calls=%v", cb2Rec.Code, authSvc.createCalls)
	}
}

func TestRainbowAggregateLoginFlow(t *testing.T) {
	const (
		appID  = "10088"
		appKey = "rainbow-app-secret"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connect.php" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		if q.Get("appid") != appID || q.Get("appkey") != appKey {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch q.Get("act") {
		case "login":
			if q.Get("type") != "wx" || !strings.HasSuffix(q.Get("redirect_uri"), "/oauth/rainbow-wx/login/callback") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "succ",
				"type": "wx",
				"url":  "https://open.weixin.qq.com/connect/qrconnect?appid=demo",
			})
		case "callback":
			if (q.Get("code") != "wx-code-99" && q.Get("code") != "wx-code-new") || q.Get("type") != "wx" {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": -1, "msg": "bad code"})
				return
			}
			uid := "wx_uid_888"
			if q.Get("code") == "wx-code-new" {
				uid = "wx_uid_999"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":         0,
				"msg":          "succ",
				"type":         "wx",
				"access_token": "tok-wx",
				"social_uid":   uid,
				"nickname":     "小云雀测试",
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	sealed, err := cfg.Seal(appKey, "login:rainbow-wx")
	if err != nil {
		t.Fatal(err)
	}
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
			VALUES('rainbow-wx','微信聚合','login','rainbow',?,?,?,?,'',?,'[]',0,0,1,?)`,
			srv.URL+"/rainbow/"+appID+"/wx", srv.URL+"/connect.php", srv.URL+"/connect.php", srv.URL+"/connect.php",
			cfg.BaseURL+"/oauth/rainbow-wx/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:rainbow-wx", db.LoginConfig{
			ClientID:     appID,
			SecretEnc:    sealed,
			BaseURL:      srv.URL,
			RainbowType:  "wx",
			RequireEmail: boolPtr(false),
		}, "usr-admin", now)
	})
	if err != nil {
		t.Fatal(err)
	}

	authSvc := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, authSvc)

	rec, data, sid := doStart(t, mux, "rainbow-wx", "login", "/dashboard", nil)
	if rec.Code != 200 || sid == nil || !strings.HasPrefix(data.AuthorizeURL, "https://open.weixin.qq.com/") {
		t.Fatalf("rainbow start failed: %d %+v %s", rec.Code, data, rec.Body.String())
	}
	var stCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == rainbowStateCookieName {
			stCookie = c
		}
	}
	if stCookie == nil || stCookie.Value == "" {
		t.Fatal("missing meowpan_oauth_st cookie")
	}

	// Missing state cookie rejected
	noStateReq := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-wx/login/callback?type=wx&code=wx-code-99", nil)
	noStateReq.AddCookie(sid)
	noStateRec := httptest.NewRecorder()
	mux.ServeHTTP(noStateRec, noStateReq)
	if noStateRec.Code != http.StatusBadRequest {
		t.Fatalf("missing state cookie expected 400 got %d", noStateRec.Code)
	}

	// Valid callback succeeds and clears meowpan_oauth_st
	cbReq := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-wx/login/callback?type=wx&code=wx-code-99", nil)
	cbReq.AddCookie(sid)
	cbReq.AddCookie(stCookie)
	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusSeeOther || cbRec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("rainbow callback failed: %d %q %s", cbRec.Code, cbRec.Header().Get("Location"), cbRec.Body.String())
	}
	cleared := false
	for _, c := range cbRec.Result().Cookies() {
		if c.Name == rainbowStateCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("meowpan_oauth_st cookie not cleared on callback")
	}

	var email, name, subject string
	if err := database.QueryRow(ctx, `SELECT u.email,u.name,i.subject FROM users u JOIN user_identities i ON i.user_id=u.id WHERE i.provider_key='rainbow-wx'`).Scan(&email, &name, &subject); err != nil {
		t.Fatalf("query rainbow user: %v", err)
	}
	if !strings.HasSuffix(email, "@oauth.meowpan.local") || name != "小云雀测试" || subject != "wx_uid_888" {
		t.Fatalf("unexpected rainbow user: email=%q name=%q subject=%q", email, name, subject)
	}

	// Allowlist blocks synthetic email registration for new users
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		return db.PutSetting(ctx, tx, db.RegistrationKey, db.RegistrationPolicy{Allow: []string{"corp.example"}}, "usr-admin", domain.NowUTC())
	})
	if err != nil {
		t.Fatal(err)
	}
	rec2, _, sid2 := doStart(t, mux, "rainbow-wx", "login", "/dashboard", nil)
	var stCookie2 *http.Cookie
	for _, c := range rec2.Result().Cookies() {
		if c.Name == rainbowStateCookieName {
			stCookie2 = c
		}
	}
	cb2 := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-wx/login/callback?type=wx&code=wx-code-new", nil)
	cb2.AddCookie(sid2)
	cb2.AddCookie(stCookie2)
	cb2Rec := httptest.NewRecorder()
	mux.ServeHTTP(cb2Rec, cb2)
	if !strings.Contains(cb2Rec.Header().Get("Location"), "registration_domain_denied") {
		t.Fatalf("expected registration_domain_denied, got %q", cb2Rec.Header().Get("Location"))
	}
}

func doStartWithChannel(t *testing.T, mux *http.ServeMux, provider, purpose, returnTo, channel string, principal *domain.Principal) (*httptest.ResponseRecorder, startData, *http.Cookie, *http.Cookie) {
	t.Helper()
	body := map[string]any{}
	if purpose != "" {
		body["purpose"] = purpose
	}
	if returnTo != "" {
		body["return_to"] = returnTo
	}
	if channel != "" {
		body["channel"] = channel
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/"+provider+"/start", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if principal != nil {
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), principal))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var env struct {
		Data startData `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	var sid, st *http.Cookie
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case oauthSIDCookieName:
			sid = c
		case rainbowStateCookieName:
			st = c
		}
	}
	return rec, env.Data, sid, st
}

func TestRainbowMultiChannelAndBindFlow(t *testing.T) {
	const (
		appID  = "20088"
		appKey = "rainbow-multi-secret"
	)
	var mu sync.Mutex
	var loginTypes []string
	var callbackTypes []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connect.php" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		if q.Get("appid") != appID || q.Get("appkey") != appKey {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ch := q.Get("type")
		switch q.Get("act") {
		case "login":
			mu.Lock()
			loginTypes = append(loginTypes, ch)
			mu.Unlock()
			if !strings.HasSuffix(q.Get("redirect_uri"), "/oauth/rainbow-multi/login/callback") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "succ",
				"type": ch,
				"url":  "https://idp.example/" + ch + "/authorize",
			})
		case "callback":
			mu.Lock()
			callbackTypes = append(callbackTypes, ch)
			mu.Unlock()
			code := q.Get("code")
			if code == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": -1, "msg": "bad code"})
				return
			}
			// Return identical social_uid for bind tests to prove QQ & WeChat distinguish by issuer
			uid := "uid_" + code
			if strings.HasPrefix(code, "bind-") {
				uid = "shared_social_uid_42"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":         0,
				"msg":          "succ",
				"type":         ch,
				"access_token": "tok-" + ch,
				"social_uid":   uid,
				"nickname":     "User-" + ch,
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	sealed, err := cfg.Seal(appKey, "login:rainbow-multi")
	if err != nil {
		t.Fatal(err)
	}
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
			VALUES('rainbow-multi','彩虹聚合','login','rainbow',?,?,?,?,'',?,'[]',0,0,1,?)`,
			srv.URL+"/rainbow/"+appID, srv.URL+"/connect.php", srv.URL+"/connect.php", srv.URL+"/connect.php",
			cfg.BaseURL+"/oauth/rainbow-multi/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:rainbow-multi", db.LoginConfig{
			ClientID:     appID,
			SecretEnc:    sealed,
			BaseURL:      srv.URL,
			RainbowType:  "qq",
			RainbowTypes: []string{"qq", "wx", "alipay"},
			RequireEmail: boolPtr(false),
		}, "usr-admin", now)
	})
	if err != nil {
		t.Fatal(err)
	}

	authSvc := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, authSvc)

	// 1. Unconfigured channel is rejected with 400
	badRec, _, _, _ := doStartWithChannel(t, mux, "rainbow-multi", "login", "/files", "baidu", nil)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("unconfigured channel expected 400, got %d %s", badRec.Code, badRec.Body.String())
	}

	// 2. Start with channel="wx", callback with mismatched ?type=qq is rejected
	wxRec, wxData, wxSid, wxSt := doStartWithChannel(t, mux, "rainbow-multi", "login", "/files", "wx", nil)
	if wxRec.Code != http.StatusOK || wxData.AuthorizeURL != "https://idp.example/wx/authorize" || wxSid == nil || wxSt == nil {
		t.Fatalf("start wx failed: %d %+v %s", wxRec.Code, wxData, wxRec.Body.String())
	}
	mismatchReq := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-multi/login/callback?type=qq&code=wx-mismatch", nil)
	mismatchReq.AddCookie(wxSid)
	mismatchReq.AddCookie(wxSt)
	mismatchRec := httptest.NewRecorder()
	mux.ServeHTTP(mismatchRec, mismatchReq)
	if mismatchRec.Code != http.StatusSeeOther || !strings.Contains(mismatchRec.Header().Get("Location"), "oauth_error=invalid_request") {
		t.Fatalf("expected invalid_request on type mismatch, got %d %q", mismatchRec.Code, mismatchRec.Header().Get("Location"))
	}

	// 3. Start with channel="wx" and complete callback (even without ?type= query param, uses stored nonce)
	wxRec2, _, wxSid2, wxSt2 := doStartWithChannel(t, mux, "rainbow-multi", "login", "/wx-home", "wx", nil)
	if wxRec2.Code != http.StatusOK {
		t.Fatalf("start wx 2 failed: %d %s", wxRec2.Code, wxRec2.Body.String())
	}
	wxCb := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-multi/login/callback?code=wx-login-1", nil)
	wxCb.AddCookie(wxSid2)
	wxCb.AddCookie(wxSt2)
	wxCbRec := httptest.NewRecorder()
	mux.ServeHTTP(wxCbRec, wxCb)
	if wxCbRec.Code != http.StatusSeeOther || wxCbRec.Header().Get("Location") != "/wx-home" {
		t.Fatalf("wx callback failed: %d %q %s", wxCbRec.Code, wxCbRec.Header().Get("Location"), wxCbRec.Body.String())
	}

	// 4. Start with omitted channel defaults to first configured channel ("qq")
	qqRec, qqData, qqSid, qqSt := doStartWithChannel(t, mux, "rainbow-multi", "login", "/qq-home", "", nil)
	if qqRec.Code != http.StatusOK || qqData.AuthorizeURL != "https://idp.example/qq/authorize" {
		t.Fatalf("start default channel failed: %d %+v %s", qqRec.Code, qqData, qqRec.Body.String())
	}
	qqCb := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-multi/login/callback?type=qq&code=qq-login-1", nil)
	qqCb.AddCookie(qqSid)
	qqCb.AddCookie(qqSt)
	qqCbRec := httptest.NewRecorder()
	mux.ServeHTTP(qqCbRec, qqCb)
	if qqCbRec.Code != http.StatusSeeOther || qqCbRec.Header().Get("Location") != "/qq-home" {
		t.Fatalf("qq callback failed: %d %q %s", qqCbRec.Code, qqCbRec.Header().Get("Location"), qqCbRec.Body.String())
	}

	// 5. Bind BOTH QQ and WeChat to the same user (usr-owner) and verify distinct issuers
	owner := &domain.Principal{UserID: "usr-owner", Email: "owner@example.org", Role: domain.RoleAdmin, SessionID: "sess-owner"}
	for _, ch := range []string{"qq", "wx"} {
		bRec, bData, _, bSt := doStartWithChannel(t, mux, "rainbow-multi", "bind", "/settings", ch, owner)
		if bRec.Code != http.StatusOK || bData.AuthorizeURL != "https://idp.example/"+ch+"/authorize" || bSt == nil {
			t.Fatalf("bind start %s failed: %d %+v %s", ch, bRec.Code, bData, bRec.Body.String())
		}
		cbReq := httptest.NewRequest(http.MethodGet, "/oauth/rainbow-multi/login/callback?type="+ch+"&code=bind-"+ch, nil)
		cbReq = cbReq.WithContext(domain.ContextWithPrincipal(cbReq.Context(), owner))
		cbReq.AddCookie(bSt)
		cbRec := httptest.NewRecorder()
		mux.ServeHTTP(cbRec, cbReq)
		if cbRec.Code != http.StatusSeeOther || cbRec.Header().Get("Location") != "/settings" {
			t.Fatalf("bind callback %s failed: %d %q %s", ch, cbRec.Code, cbRec.Header().Get("Location"), cbRec.Body.String())
		}
	}

	rows, err := database.Query(ctx, `SELECT issuer, subject FROM user_identities WHERE user_id='usr-owner' AND provider_key='rainbow-multi' ORDER BY issuer`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var gotIssuers []string
	for rows.Next() {
		var iss, sub string
		if err := rows.Scan(&iss, &sub); err != nil {
			t.Fatal(err)
		}
		if sub != "shared_social_uid_42" {
			t.Fatalf("unexpected bound subject: %q", sub)
		}
		gotIssuers = append(gotIssuers, iss)
	}
	wantQQ := srv.URL + "/rainbow/" + appID + "/qq"
	wantWX := srv.URL + "/rainbow/" + appID + "/wx"
	if len(gotIssuers) != 2 || gotIssuers[0] != wantQQ || gotIssuers[1] != wantWX {
		t.Fatalf("expected distinct QQ & WeChat issuers [%q %q], got %v", wantQQ, wantWX, gotIssuers)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(loginTypes) != 5 || loginTypes[0] != "wx" || loginTypes[1] != "wx" || loginTypes[2] != "qq" || loginTypes[3] != "qq" || loginTypes[4] != "wx" {
		t.Fatalf("unexpected upstream login types: %v", loginTypes)
	}
	if len(callbackTypes) != 4 || callbackTypes[0] != "wx" || callbackTypes[1] != "qq" || callbackTypes[2] != "qq" || callbackTypes[3] != "wx" {
		t.Fatalf("unexpected upstream callback types: %v", callbackTypes)
	}
}

func TestCustomOAuth2NestedClaimsAndTrustEmail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			u, p, ok := r.BasicAuth()
			if !ok || u != "custom-cid" || p != "custom-sec" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-custom", "token_type": "Bearer"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer tok-custom" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":       9001,
					"nickname": "Nested User",
					"contact":  map[string]any{"mail": "nested@corp.example"},
					"roles":    []string{"vip"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	sealed, err := cfg.Seal("custom-sec", "login:oauth2-corp")
	if err != nil {
		t.Fatal(err)
	}
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO groups(id,name,default_policy_id,quota_limit_bytes,created_at) VALUES('grp-vip','VIP','pol-local',999999,?)`, now); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
			VALUES('oauth2-corp','Corp OAuth2','login','oauth2',?,?,?,?,'',?,'["read"]',1,0,1,?)`,
			srv.URL, srv.URL+"/auth", srv.URL+"/token", srv.URL+"/userinfo",
			cfg.BaseURL+"/oauth/oauth2-corp/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:oauth2-corp", db.LoginConfig{
			ClientID:   "custom-cid",
			SecretEnc:  sealed,
			BasicAuth:  true,
			TrustEmail: true,
			Mapping: &db.LoginMapping{
				Subject: "data.id",
				Name:    "data.nickname",
				Email:   "data.contact.mail",
				Groups:  "data.roles",
				Rules:   []db.GroupRule{{ClaimValue: "vip", GroupID: "grp-vip"}},
			},
		}, "usr-admin", now)
	})
	if err != nil {
		t.Fatal(err)
	}

	authSvc := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, authSvc)

	rec, data, sid := doStart(t, mux, "oauth2-corp", "login", "/home", nil)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	u, _ := url.Parse(data.AuthorizeURL)
	cb := doCallback(mux, "/oauth/oauth2-corp/login/callback", u.Query().Get("state"), "code-1", "", sid.Value, nil)
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/home" {
		t.Fatalf("custom oauth2 callback failed: %d %q", cb.Code, cb.Header().Get("Location"))
	}

	var email, name, groupID, subject string
	if err := database.QueryRow(ctx, `SELECT u.email,u.name,u.group_id,i.subject FROM users u JOIN user_identities i ON i.user_id=u.id WHERE i.provider_key='oauth2-corp'`).Scan(&email, &name, &groupID, &subject); err != nil {
		t.Fatalf("query custom oauth2 user: %v", err)
	}
	if email != "nested@corp.example" || name != "Nested User" || groupID != "grp-vip" || subject != "9001" {
		t.Fatalf("unexpected custom oauth2 user: email=%q name=%q group=%q subject=%q", email, name, groupID, subject)
	}

	// Never auto-merge with an existing local account by email
	_, _ = database.Exec(ctx, "DELETE FROM user_identities WHERE provider_key='oauth2-corp'")
	rec2, data2, sid2 := doStart(t, mux, "oauth2-corp", "login", "/home", nil)
	if rec2.Code != 200 {
		t.Fatal(rec2.Body.String())
	}
	u2, _ := url.Parse(data2.AuthorizeURL)
	cb2 := doCallback(mux, "/oauth/oauth2-corp/login/callback", u2.Query().Get("state"), "code-2", "", sid2.Value, nil)
	if !strings.Contains(cb2.Header().Get("Location"), "account_exists_bind_required") {
		t.Fatalf("expected account_exists_bind_required, got %q", cb2.Header().Get("Location"))
	}
}

func TestMIAOMCCallbackDuplicateAndClientCancelRace(t *testing.T) {
	const (
		appID     = "miaomc-race-app"
		appSecret = "miaomc-race-secret"
	)

	var (
		redeemCalls   atomic.Int32
		gateMu        sync.Mutex
		redeemEntered chan struct{}
		releaseRedeem chan struct{}
		enterOnce     sync.Once
	)
	resetGate := func() {
		gateMu.Lock()
		redeemEntered = make(chan struct{})
		releaseRedeem = make(chan struct{})
		enterOnce = sync.Once{}
		gateMu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/oauth/ticket/generate":
			gotNonce := r.Header.Get(defaultMIAOMCNonceHeader)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"ticket":      "tkt-" + gotNonce[:8],
					"redirect_to": "https://passport.miaomc.cn/authorize?ticket=tkt-" + gotNonce[:8],
				},
			})
		case "/api/v1/oauth/ticket/redeem":
			redeemCalls.Add(1)
			gateMu.Lock()
			entered := redeemEntered
			release := releaseRedeem
			gateMu.Unlock()
			if entered != nil {
				enterOnce.Do(func() { close(entered) })
			}
			if release != nil {
				<-release
			}
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.Unmarshal(rawBody, &req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"introspect_token": "intro-" + req.Ticket,
				},
			})
		case "/api/v1/oauth/introspect/redeem":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data": map[string]any{
					"introspect_data": map[string]any{
						"app_id":       appID,
						"app_scope":    []string{"passport:identity:basic"},
						"subject_type": "player",
						"subject_id":   "77701",
						"subject_name": "RacePlayer",
					},
					"required_data": map[string]any{
						"display_name": "Race Player",
						"username":     "raceplayer",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	insertUser(t, database, "usr-owner", "owner@example.org", "admin")
	ctx := context.Background()
	sealed, err := cfg.Seal(appSecret, "login:miaomc")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := srv.URL + "/api/v1"
	err = database.WithTx(ctx, func(tx *db.Tx) error {
		now := domain.NowUTC()
		if _, e := tx.Exec(ctx, `INSERT INTO oauth_providers(provider_key,display_name,purpose,protocol,issuer,auth_url,token_url,userinfo_url,jwks_url,redirect_uri,scopes_json,pkce_enabled,nonce_enabled,enabled,updated_at)
			VALUES('miaomc','MIAOMC','login','miaomc',?,?,?,?,'',?,'[]',0,0,1,?)`,
			baseURL+"/"+appID, baseURL+"/oauth/ticket/generate", baseURL+"/oauth/ticket/redeem", baseURL+"/oauth/introspect/redeem",
			cfg.BaseURL+"/oauth/miaomc/login/callback", now); e != nil {
			return e
		}
		return db.PutSetting(ctx, tx, "login:miaomc", db.LoginConfig{
			ClientID:     appID,
			SecretEnc:    sealed,
			BaseURL:      baseURL,
			RequireEmail: boolPtr(false),
		}, "usr-admin", now)
	})
	if err != nil {
		t.Fatal(err)
	}

	authSvc := &fakeAuth{}
	_, mux := newTestService(t, cfg, database, authSvc)

	t.Run("bind concurrent duplicate with request1 canceled mid-flight", func(t *testing.T) {
		redeemCalls.Store(0)
		resetGate()

		owner := &domain.Principal{UserID: "usr-owner", Email: "owner@example.org", Role: domain.RoleAdmin, SessionID: "sess-owner-bind"}
		rec, data, _ := doStart(t, mux, "miaomc", "bind", "/profile#security", owner)
		if rec.Code != http.StatusOK {
			t.Fatalf("bind start failed: %d %s", rec.Code, rec.Body.String())
		}
		u, _ := url.Parse(data.AuthorizeURL)
		ticket := u.Query().Get("ticket")
		if ticket == "" {
			t.Fatalf("missing ticket in %q", data.AuthorizeURL)
		}

		ctx1, cancel1 := context.WithCancel(domain.ContextWithPrincipal(context.Background(), owner))
		defer cancel1()
		req1 := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil).WithContext(ctx1)
		rec1 := httptest.NewRecorder()
		done1 := make(chan struct{})
		go func() {
			defer close(done1)
			mux.ServeHTTP(rec1, req1)
		}()

		select {
		case <-redeemEntered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for request 1 to enter ticket/redeem")
		}

		// Simulate browser canceling Request #1 mid-flight.
		cancel1()

		// Replay from a DIFFERENT session while in-flight must still be rejected with 400.
		other := &domain.Principal{UserID: "usr-owner", Email: "owner@example.org", Role: domain.RoleAdmin, SessionID: "sess-different"}
		reqDiff := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
		reqDiff = reqDiff.WithContext(domain.ContextWithPrincipal(reqDiff.Context(), other))
		recDiff := httptest.NewRecorder()
		mux.ServeHTTP(recDiff, reqDiff)
		if recDiff.Code != http.StatusBadRequest {
			t.Fatalf("different-session replay expected 400, got %d %s", recDiff.Code, recDiff.Body.String())
		}

		// Concurrent duplicate from the SAME session joins the in-flight request.
		req2 := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
		req2 = req2.WithContext(domain.ContextWithPrincipal(req2.Context(), owner))
		rec2 := httptest.NewRecorder()
		done2 := make(chan struct{})
		go func() {
			defer close(done2)
			mux.ServeHTTP(rec2, req2)
		}()

		// Give Request #2 a moment to block on flight.done, then release upstream.
		time.Sleep(25 * time.Millisecond)
		close(releaseRedeem)

		<-done1
		<-done2

		if got := redeemCalls.Load(); got != 1 {
			t.Fatalf("expected ticket/redeem to be called exactly once, got %d", got)
		}
		if rec2.Code != http.StatusSeeOther || rec2.Header().Get("Location") != "/profile#security" {
			t.Fatalf("request 2 expected 303 -> /profile#security, got %d %q body=%s", rec2.Code, rec2.Header().Get("Location"), rec2.Body.String())
		}

		var boundUserID string
		if err := database.QueryRow(ctx, `SELECT user_id FROM user_identities WHERE provider_key='miaomc' AND subject='player:77701'`).Scan(&boundUserID); err != nil {
			t.Fatalf("bound identity not committed to DB: %v", err)
		}
		if boundUserID != "usr-owner" {
			t.Fatalf("expected bound user usr-owner, got %q", boundUserID)
		}

		// Post-completion replay from a different session is still rejected with 400.
		recDiffAfter := httptest.NewRecorder()
		mux.ServeHTTP(recDiffAfter, reqDiff)
		if recDiffAfter.Code != http.StatusBadRequest {
			t.Fatalf("post-completion different-session replay expected 400, got %d", recDiffAfter.Code)
		}
	})

	t.Run("login canceled request retains outcome for same-session retry and issues cookie", func(t *testing.T) {
		redeemCalls.Store(0)
		resetGate()

		rec, data, sid := doStart(t, mux, "miaomc", "login", "/files", nil)
		if rec.Code != http.StatusOK || sid == nil {
			t.Fatalf("login start failed: %d %s", rec.Code, rec.Body.String())
		}
		u, _ := url.Parse(data.AuthorizeURL)
		ticket := u.Query().Get("ticket")

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		req1 := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil).WithContext(ctx1)
		req1.AddCookie(sid)
		rec1 := httptest.NewRecorder()
		done1 := make(chan struct{})
		go func() {
			defer close(done1)
			mux.ServeHTTP(rec1, req1)
		}()

		select {
		case <-redeemEntered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for login request 1")
		}

		// Client disconnects before Request #1 finishes, then Request #1 finishes under workCtx.
		cancel1()
		close(releaseRedeem)
		<-done1

		if got := redeemCalls.Load(); got != 1 {
			t.Fatalf("expected 1 redeem call, got %d", got)
		}
		if authSvc.sessionCount() != 0 {
			t.Fatalf("canceled request 1 should not issue session cookie, got %d", authSvc.sessionCount())
		}

		// Different browser session must still be rejected with 400.
		reqOther := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
		reqOther.AddCookie(&http.Cookie{Name: oauthSIDCookieName, Value: "other-browser-sid-value"})
		recOther := httptest.NewRecorder()
		mux.ServeHTTP(recOther, reqOther)
		if recOther.Code != http.StatusBadRequest {
			t.Fatalf("different browser session expected 400, got %d", recOther.Code)
		}

		// Same browser session retries after Request #1 already finished -> gets 303 + session cookie!
		req2 := httptest.NewRequest(http.MethodGet, "/oauth/miaomc/login/callback?passport-ticket="+url.QueryEscape(ticket), nil)
		req2.AddCookie(sid)
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusSeeOther || rec2.Header().Get("Location") != "/files" {
			t.Fatalf("same-session retry expected 303 -> /files, got %d %q body=%s", rec2.Code, rec2.Header().Get("Location"), rec2.Body.String())
		}
		if authSvc.sessionCount() != 1 {
			t.Fatalf("expected 1 session created for retry, got %d", authSvc.sessionCount())
		}
		if got := redeemCalls.Load(); got != 1 {
			t.Fatalf("retry must not call ticket/redeem again, got %d", got)
		}
	})
}

func TestMIAOMCEmailScopeOptimization(t *testing.T) {
	const (
		appID     = "miaomc-scope-app"
		appSecret = "miaomc-scope-secret"
	)

	var (
		mu             sync.Mutex
		appScope       []string
		requireCalls   atomic.Int32
		useNestedReq   bool
		requireEmailOK bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		scopes := append([]string(nil), appScope...)
		nested := useNestedReq
		emailOK := requireEmailOK
		mu.Unlock()

		switch r.URL.Path {
		case "/api/v1/oauth/ticket/redeem":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data":   map[string]any{"introspect_token": "intro-tok"},
			})
		case "/api/v1/oauth/introspect/redeem":
			introData := map[string]any{
				"app_id":       appID,
				"app_scope":    scopes,
				"subject_type": "player",
				"subject_id":   "55501",
				"subject_name": "ScopePlayer",
			}
			data := map[string]any{
				"introspect_data": introData,
			}
			if nested {
				introData["required_data"] = map[string]any{
					"display_name": "Nested Display",
					"username":     "nesteduser",
				}
			} else {
				data["required_data"] = map[string]any{
					"display_name": "Flat Display",
					"username":     "flatuser",
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data":   data,
			})
		case "/api/v1/oauth/introspect/require":
			requireCalls.Add(1)
			if !emailOK {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"code":   200,
				"data":   map[string]any{"email": "scoped@miaomc.cn"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testConfig(t, srv.URL)
	database := setupOAuthDB(t, cfg)
	svc, _ := newTestService(t, cfg, database, &fakeAuth{})
	prov := &providerRow{
		ProviderKey:  "miaomc",
		Protocol:     "miaomc",
		ClientID:     appID,
		LoginSecret:  appSecret,
		BaseURL:      srv.URL + "/api/v1",
		RequireEmail: boolPtr(false),
	}

	// 1. app_scope = ["passport:identity:basic"] and require_email=false -> MUST skip /oauth/introspect/require.
	mu.Lock()
	appScope = []string{"passport:identity:basic"}
	useNestedReq = true
	requireEmailOK = false
	mu.Unlock()
	requireCalls.Store(0)

	ident, err := svc.completeMIAOMCCallback(context.Background(), prov, "tkt-basic")
	if err != nil {
		t.Fatalf("completeMIAOMCCallback basic failed: %v", err)
	}
	if got := requireCalls.Load(); got != 0 {
		t.Fatalf("expected 0 /oauth/introspect/require calls when email scope not granted, got %d", got)
	}
	if ident.DisplayName != "Nested Display" || ident.Subject != "player:55501" || ident.Email != "" {
		t.Fatalf("unexpected identity for basic scope: %+v", ident)
	}

	// 2. app_scope includes "passport:identity:email" -> MUST call /oauth/introspect/require and populate Email.
	mu.Lock()
	appScope = []string{"passport:identity:basic", "passport:identity:email"}
	useNestedReq = false
	requireEmailOK = true
	mu.Unlock()
	requireCalls.Store(0)

	ident2, err := svc.completeMIAOMCCallback(context.Background(), prov, "tkt-email")
	if err != nil {
		t.Fatalf("completeMIAOMCCallback email scope failed: %v", err)
	}
	if got := requireCalls.Load(); got != 1 {
		t.Fatalf("expected 1 /oauth/introspect/require call when email scope granted, got %d", got)
	}
	if ident2.Email != "scoped@miaomc.cn" || !ident2.EmailVerified || ident2.DisplayName != "Flat Display" {
		t.Fatalf("unexpected identity for email scope: %+v", ident2)
	}
}

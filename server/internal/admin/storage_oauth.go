package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

func val(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func (s *Service) testDraft(r *http.Request) (any, error) {
	var req policyChange
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	opts, _, e := parsePolicyOptionsField(req.Options)
	if e != nil {
		return nil, invalid("options", "配置格式错误")
	}
	if opts == nil {
		opts = map[string]any{}
	}
	d := strings.ToLower(val(req.Driver))
	if req.Ticket != "" {
		if e = s.applyTicket(r, s.db, req.Ticket, d, opts, false); e != nil {
			return nil, e
		}
	}
	if val(req.SecretRef) != "" {
		opts["secret_ref"] = val(req.SecretRef)
	}
	for key, raw := range map[string]json.RawMessage{"quota_total_bytes": req.Quota, "max_file_size_bytes": req.MaxFile} {
		if _, e := bytesValue(raw, key, 1); e != nil {
			return nil, e
		}
	}
	if req.Enabled != nil && !*req.Enabled && (len(req.GroupIDs) > 0 || req.Default != nil && *req.Default) {
		return nil, invalid("enabled", "请先启用存储策略")
	}
	for _, id := range req.GroupIDs {
		var exists bool
		if s.db.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM groups WHERE id=?)", id).Scan(&exists) != nil || !exists {
			return nil, invalid("group_ids", "用户组不存在")
		}
	}
	ep := val(req.Endpoint)
	if storage.SafeEndpoint(ep) != ep {
		return nil, invalid("endpoint", "请移除端点凭据")
	}
	if errs := validatePolicyConfig(d, val(req.Name), val(req.Label), ep, val(req.Region), val(req.Bucket), opts); len(errs) > 0 {
		return nil, policyFieldError(errs)
	}
	result := storage.NewRegistry(s.db, s.cfg).ProbeDraft(r.Context(), domain.StoragePolicyInfo{Driver: d, Endpoint: ep, Region: val(req.Region), Bucket: val(req.Bucket), Prefix: val(req.Prefix)}, val(req.SecretRef), opts)
	return result, nil
}

type storageAuth struct {
	Driver string `json:"driver"`
	Client string `json:"client_id"`
	Secret string `json:"client_secret"`
	Tenant string `json:"tenant_id"`
	Policy string `json:"policy_id"`
}

type flow struct {
	storageAuth
	Verifier, Redirect string
}

func oauthLookup(id string) string {
	sum := sha256.Sum256([]byte(id))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func nonce() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Service) stash(ctx context.Context, tx *db.Tx, driver, id string, data any) error {
	id = oauthLookup(id)
	raw, e := json.Marshal(data)
	if e != nil {
		return e
	}
	sid := domain.PrincipalFromContext(ctx).SessionID
	enc, e := s.cfg.Seal(string(raw), sid+":"+driver+":"+id)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "DELETE FROM storage_oauth WHERE expires_at<=?", domain.NowUTC()); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, "INSERT INTO storage_oauth(id,session_id,driver,data_enc,expires_at) VALUES(?,?,?,?,?)", id, sid, driver, enc, time.Now().UTC().Add(10*time.Minute).Format(time.RFC3339Nano))
	return e
}

func (s *Service) take(ctx context.Context, q db.Reader, id, driver string, out any, consume bool) error {
	id = oauthLookup(id)
	var enc string
	sid := domain.PrincipalFromContext(ctx).SessionID
	stmt := "SELECT data_enc FROM storage_oauth WHERE id=? AND session_id=? AND driver=? AND expires_at>?"
	if consume {
		stmt = "DELETE FROM storage_oauth WHERE id=? AND session_id=? AND driver=? AND expires_at>? RETURNING data_enc"
	}
	if sid == "" || q.QueryRow(ctx, stmt, id, sid, driver, domain.NowUTC()).Scan(&enc) != nil {
		return invalid("state", "授权已失效，请重新授权")
	}
	plain, e := s.cfg.OpenSecret(enc, sid+":"+driver+":"+id)
	if e != nil {
		return e
	}
	return json.Unmarshal([]byte(plain), out)
}

func (s *Service) applyTicket(r *http.Request, q db.Reader, ticket, driver string, opts map[string]any, consume bool) error {
	var creds map[string]any
	if e := s.take(r.Context(), q, "ticket:"+ticket, driver, &creds, consume); e != nil {
		return e
	}
	for k, v := range creds {
		opts[k] = v
	}
	return nil
}

func (s *Service) startStorage(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	var req storageAuth
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if p.SessionID == "" || req.Client == "" || req.Tenant != "" && !tenantPattern.MatchString(req.Tenant) {
		return nil, invalid("client_id", "请登录并检查客户端与租户 ID")
	}
	c := storage.CloudConfig(s.cfg, req.Driver, req.Tenant)
	if c.AuthBaseURL == "" {
		return nil, invalid("driver", "请选择支持授权的云盘")
	}
	if req.Policy != "" {
		var raw string
		if s.db.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id=? AND driver=?", req.Policy, req.Driver).Scan(&raw) != nil {
			return nil, invalid("policy_id", "策略与云盘类型不匹配")
		}
		if req.Secret == "" {
			secret, err := storage.PolicyClientSecret(raw, req.Client, s.cfg)
			if err != nil {
				return nil, invalid("client_secret", "请重新填写客户端密钥")
			}
			req.Secret = secret
		}
	}
	redirect := s.cfg.BaseURL + "/oauth/admin/storage/" + req.Driver + "/callback"
	state, e := s.cfg.Seal(nonce(), "state:"+p.SessionID+":"+req.Driver)
	if e != nil {
		return nil, e
	}
	f := flow{req, nonce(), redirect}
	challenge := sha256.Sum256([]byte(f.Verifier))
	e = s.db.WithTx(ctx, func(tx *db.Tx) error { return s.stash(ctx, tx, req.Driver, "state:"+state, f) })
	if e != nil {
		return nil, e
	}
	params := url.Values{"client_id": {req.Client}, "redirect_uri": {redirect}, "state": {state}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}}
	switch req.Driver {
	case "google_drive":
		params.Set("scope", "https://www.googleapis.com/auth/drive.file")
		params.Set("access_type", "offline")
		params.Set("prompt", "consent")
	case "onedrive":
		params.Set("scope", "offline_access Files.ReadWrite.All")
	case "dropbox":
		params.Set("token_access_type", "offline")
	}
	return map[string]string{"authorize_url": c.AuthBaseURL + "?" + params.Encode(), "callback_url": redirect, "state": state}, nil
}

func (s *Service) storageCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	d := r.PathValue("driver")
	state := r.URL.Query().Get("state")
	result := url.Values{"oauth_status": {"error"}}
	defer func() { http.Redirect(w, r, "/admin/storages?"+result.Encode(), 303) }()
	var f flow
	if e := s.db.WithTx(ctx, func(tx *db.Tx) error { return s.take(ctx, tx, "state:"+state, d, &f, true) }); e != nil || r.URL.Query().Get("code") == "" {
		return
	}
	c := storage.CloudConfig(s.cfg, d, f.Tenant)
	tok, e := storage.Exchange(ctx, c.TokenURL, url.Values{"grant_type": {"authorization_code"}, "client_id": {f.Client}, "client_secret": {f.Secret}, "code": {r.URL.Query().Get("code")}, "code_verifier": {f.Verifier}, "redirect_uri": {f.Redirect}})
	if e != nil {
		return
	}
	ticket := nonce()
	e = s.mutate(r, "policy.oauth", "storage_policy", f.Policy, func(tx *db.Tx) error {
		opts := map[string]any{}
		if f.Policy != "" {
			var raw string
			if e := tx.QueryRow(ctx, s.lock("SELECT options_json FROM storage_policies WHERE id=? AND driver=?"), f.Policy, d).Scan(&raw); e != nil {
				return e
			}
			if e := json.Unmarshal([]byte(raw), &opts); e != nil {
				return e
			}
		}
		opts["client_id"] = f.Client
		opts["client_secret"] = f.Secret
		opts["tenant_id"] = f.Tenant
		tok.Apply(opts)
		if f.Policy == "" {
			return s.stash(ctx, tx, d, "ticket:"+ticket, opts)
		}
		enc, e := storage.SecureOptions(opts, s.cfg)
		if e != nil {
			return e
		}
		return db.Changed(tx.Exec(ctx, "UPDATE storage_policies SET options_json=?,updated_at=? WHERE id=?", enc, domain.NowUTC(), f.Policy))
	})
	if e != nil {
		return
	}
	result.Set("oauth_status", "ok")
	result.Set("driver", d)
	if f.Policy == "" {
		result.Set("oauth_ticket", ticket)
	} else {
		result.Set("policy_id", f.Policy)
	}
}

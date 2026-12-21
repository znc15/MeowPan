package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func denied() *domain.APIError {
	return domain.NewAPIError(403, domain.CodePermissionDenied, "权限不足，请使用登录会话", false)
}

func (s *Service) bearer(r *http.Request, h string) (*domain.Principal, *domain.APIError) {
	scheme, token, _ := strings.Cut(h, " ")
	if !strings.EqualFold(scheme, "bearer") || !strings.HasPrefix(token, "mp_") {
		return nil, sessionExpiredError()
	}
	var p domain.Principal
	var id, folder string
	ctx := r.Context()
	e := s.database.QueryRow(ctx, `SELECT t.id,t.scope,COALESCE(t.folder_id,''),u.id,u.email,u.name,u.role,u.group_id FROM api_tokens t JOIN users u ON u.id=t.user_id WHERE t.token_hash=? AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>?) AND u.status='active'`, hashToken(token), domain.NowUTC()).Scan(&id, &p.TokenScope, &folder, &p.UserID, &p.Email, &p.Name, &p.Role, &p.GroupID)
	if e != nil {
		return nil, sessionExpiredError()
	}
	switch p.TokenScope {
	case "write":
	case "read":
		if r.Method != "GET" && r.Method != "HEAD" {
			return nil, denied()
		}
	case "folder_list", "folder_read":
		if ae := s.authorizeFolderToken(r, &p, folder); ae != nil {
			return nil, ae
		}
	default:
		return nil, denied()
	}
	if _, e = s.database.Exec(ctx, "UPDATE api_tokens SET last_used_at=? WHERE id=?", domain.NowUTC(), id); e != nil {
		return nil, internalError()
	}
	return &p, nil
}

// Resolve paths on each request: a moved child immediately leaves the grant.
// The compact /files listing contains direct children only, unlike /browse
// which includes ancestor breadcrumbs outside the authorized folder.
func (s *Service) authorizeFolderToken(r *http.Request, p *domain.Principal, folder string) *domain.APIError {
	if folder == "" || folder == "root" || (r.Method != "GET" && r.Method != "HEAD") {
		return denied()
	}
	var id string
	switch r.Pattern {
	case "GET /api/v1/files":
		q := r.URL.Query()
		if scope := strings.TrimSpace(q.Get("scope")); scope != "" && scope != "folder" {
			return denied()
		}
		id = strings.TrimSpace(q.Get("parent_id"))
	case "GET /api/v1/files/{id}/download", "GET /api/v1/files/{id}/preview":
		if p.TokenScope != "folder_read" {
			return denied()
		}
		id = r.PathValue("id")
	default:
		return denied()
	}
	if id == "" || id == "root" {
		return denied()
	}
	var ok bool
	err := s.database.QueryRow(r.Context(), `WITH RECURSIVE ancestors(id,parent_id,kind) AS (
		SELECT id,parent_id,kind FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL
		UNION ALL
		SELECT n.id,n.parent_id,n.kind FROM nodes n JOIN ancestors a ON a.parent_id=n.id
		WHERE n.owner_id=? AND n.deleted_at IS NULL AND a.id<>?
	) SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=? AND kind='folder')`, id, p.UserID, p.UserID, folder, folder).Scan(&ok)
	if err != nil {
		return internalError()
	}
	if !ok {
		return denied()
	}
	return nil
}

func (s *Service) revokeOthers(r *http.Request) (any, error) {
	p := domain.PrincipalFromContext(r.Context())
	if p.TokenScope != "" {
		return nil, denied()
	}
	_, e := s.database.Exec(r.Context(), "UPDATE sessions SET revoked_at=? WHERE user_id=? AND id<>? AND revoked_at IS NULL", domain.NowUTC(), p.UserID, p.SessionID)
	if e == nil {
		s.InvalidateUserAuth(r.Context(), p.UserID)
	}
	return nil, e
}

func (s *Service) tokens(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if r.Method == "GET" {
		return db.Project(ctx, s.database, `SELECT t.id,t.name,t.token_prefix,t.scope,t.folder_id,n.display_name AS folder_name,t.expires_at,t.last_used_at,t.revoked_at,t.created_at
		FROM api_tokens t LEFT JOIN nodes n ON n.id=t.folder_id AND n.owner_id=t.user_id AND n.deleted_at IS NULL
		WHERE t.user_id=? ORDER BY t.created_at DESC`, p.UserID)
	}
	if p.TokenScope != "" {
		return nil, denied()
	}
	if r.Method == "DELETE" {
		return nil, db.Changed(s.database.Exec(ctx, "UPDATE api_tokens SET revoked_at=? WHERE id=? AND user_id=? AND revoked_at IS NULL", domain.NowUTC(), r.PathValue("id"), p.UserID))
	}
	var req struct {
		Name, Scope string
		FolderID    string `json:"folder_id"`
		Expiry      string `json:"expires_at"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	restricted := req.Scope == "folder_list" || req.Scope == "folder_read"
	req.FolderID = strings.TrimSpace(req.FolderID)
	if restricted != (req.FolderID != "") || strings.TrimSpace(req.Name) == "" || !restricted && req.Scope != "read" && req.Scope != "write" {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请填写名称并选择权限", false)
	}
	var folderName string
	if restricted {
		err := s.database.QueryRow(ctx, `SELECT display_name FROM nodes WHERE owner_id=? AND id=? AND kind='folder' AND deleted_at IS NULL`, p.UserID, req.FolderID).Scan(&folderName)
		if err != nil {
			if err != sql.ErrNoRows {
				return nil, internalError()
			}
			return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "请选择本人可用的文件夹", false)
		}
	}
	exp, e := db.Expiry(req.Expiry)
	if e != nil {
		return nil, e
	}
	t, e := randomTokenHex(32)
	if e != nil {
		return nil, e
	}
	t = "mp_" + t
	id, now := uuid.NewString(), domain.NowUTC()
	_, e = s.database.Exec(ctx, "INSERT INTO api_tokens(id,user_id,name,token_prefix,token_hash,scope,expires_at,created_at,folder_id) VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''))", id, p.UserID, req.Name, t[:11], hashToken(t), req.Scope, exp, now, req.FolderID)
	if e == nil {
		s.recordAudit(r, "token.create", p.UserID, p.Role, "api_token", id, nil)
	}
	out := map[string]any{"id": id, "token": t, "token_prefix": t[:11], "name": req.Name, "scope": req.Scope, "expires_at": exp, "created_at": now}
	if restricted {
		out["folder_id"] = req.FolderID
		out["folder_name"] = folderName
	}
	return out, e
}

func totpCode(key []byte, counter int64) string {
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(counter)))
	sum := mac.Sum(nil)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff)%1000000)
}

func (s *Service) checkCode(ctx context.Context, q db.Reader, uid, code string) bool {
	var enc string
	if len(code) != 6 || q.QueryRow(ctx, "SELECT secret_enc FROM user_totp WHERE user_id=?", uid).Scan(&enc) != nil {
		return false
	}
	secret, e := s.cfg.OpenSecret(enc, "totp:"+uid)
	if e != nil {
		return false
	}
	key, e := base32.StdEncoding.DecodeString(secret)
	if e != nil {
		return false
	}
	now := time.Now().Unix() / 30
	for i := now - 1; i <= now+1; i++ {
		if subtle.ConstantTimeCompare([]byte(code), []byte(totpCode(key, i))) == 1 {
			return true
		}
	}
	return false
}

func (s *Service) totp(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	uid := p.UserID
	if p.TokenScope != "" {
		return nil, denied()
	}
	action := path.Base(r.URL.Path)
	var req struct {
		Code, Password string
		TOTP           string `json:"totp_code"`
	}
	if action != "setup" {
		if e := httpwrap.DecodeJSON(r, &req); e != nil {
			return nil, e
		}
		if req.Code == "" {
			req.Code = req.TOTP
		}
	}
	if ok, _ := s.database.CheckRateLimit(ctx, "totp:"+uid, 10, time.Minute); !ok {
		return nil, domain.NewAPIError(429, domain.CodeRateLimited, "请稍后再试", true)
	}
	out := map[string]any{}
	e := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var enabled bool
		var hash string
		if e := tx.QueryRow(ctx, s.forUpdate("SELECT two_fa_enabled,password_hash FROM users WHERE id=?"), uid).Scan(&enabled, &hash); e != nil {
			return e
		}
		if enabled != (action == "disable") {
			return domain.NewAPIError(409, domain.CodeVersionConflict, "两步验证状态已变化", false)
		}
		if action == "setup" {
			key := make([]byte, 20)
			rand.Read(key)
			secret := base32.StdEncoding.EncodeToString(key)
			enc, e := s.cfg.Seal(secret, "totp:"+uid)
			if e != nil {
				return e
			}
			out["secret"] = secret
			out["otpauth_uri"] = "otpauth://totp/MeowPan:" + url.PathEscape(p.Email) + "?issuer=MeowPan&secret=" + secret
			_, e = tx.Exec(ctx, "INSERT INTO user_totp(user_id,secret_enc) VALUES(?,?) ON CONFLICT(user_id) DO UPDATE SET secret_enc=excluded.secret_enc", uid, enc)
			return e
		}
		if !s.checkCode(ctx, tx, uid, req.Code) && !(enabled && req.Password != "" && VerifyPassword(hash, req.Password)) {
			return domain.NewAPIError(401, "MFA_REQUIRED", "验证失败", false)
		}
		flag := 1
		if enabled {
			flag = 0
			if _, e := tx.Exec(ctx, "DELETE FROM user_totp WHERE user_id=?", uid); e != nil {
				return e
			}
		}
		out["two_fa_enabled"] = flag == 1
		_, e := tx.Exec(ctx, "UPDATE users SET two_fa_enabled=? WHERE id=?", flag, uid)
		return e
	})
	if e == nil {
		if action != "setup" {
			s.InvalidateUserAuth(ctx, uid)
		}
		s.recordAudit(r, "totp."+action, uid, p.Role, "user", uid, nil)
	}
	return out, e
}

func (s *Service) stats(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	groups, e := db.Project(ctx, s.database, `SELECT CASE WHEN media_kind='audio' THEN 'audio' WHEN file_type='pdf' THEN 'doc' WHEN file_type IN ('image','doc','video','audio','archive','code') THEN file_type ELSE 'other' END AS category,COUNT(*) AS count,CAST(SUM(size_bytes) AS BIGINT) AS size_bytes FROM nodes WHERE owner_id=? AND deleted_at IS NULL AND kind='file' GROUP BY 1`, uid)
	if e != nil {
		return nil, e
	}
	types := map[string]any{}
	for _, k := range strings.Fields("image doc video audio archive code other") {
		types[k] = map[string]any{"count": 0, "size_bytes": "0"}
	}
	for _, g := range groups {
		k := g["category"].(string)
		delete(g, "category")
		types[k] = g
	}
	policies, e := db.Project(ctx, s.database, "SELECT policy_id,CAST(SUM(size_bytes) AS BIGINT) AS size_bytes FROM nodes WHERE owner_id=? AND kind='file' GROUP BY policy_id", uid)
	if e != nil {
		return nil, e
	}
	page, e := httpwrap.History(r, s.database, 20, "SELECT COUNT(*) FROM audit_logs WHERE actor_id=?", uid)
	if e != nil {
		return nil, e
	}
	audit, e := db.Project(ctx, s.database, "SELECT id,action,level,occurred_at,target_type,target_id,error_code FROM audit_logs WHERE actor_id=? ORDER BY occurred_at DESC,id DESC LIMIT ? OFFSET ?", uid, page.Limit, page.Offset)
	if e != nil {
		return nil, e
	}
	var shares, trash, tokens, dav int
	e = s.database.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM shares WHERE owner_id=? AND revoked_at IS NULL),(SELECT COUNT(*) FROM nodes n WHERE `+db.TrashRootWhere+`),(SELECT COUNT(*) FROM api_tokens WHERE user_id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?)),(SELECT COUNT(*) FROM webdav_accounts WHERE user_id=?)`, uid, uid, uid, domain.NowUTC(), uid).Scan(&shares, &trash, &tokens, &dav)
	return page.Result(map[string]any{"file_types": types, "policies": policies, "share_count": shares, "trash_count": trash, "api_token_count": tokens, "webdav_account_count": dav, "recent_events": audit}), e
}

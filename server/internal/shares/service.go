package shares

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// Service implements share management and guest public share endpoints.
type Service struct {
	database   *db.DB
	cfg        *config.Config
	authSvc    domain.AuthService
	storageReg domain.StorageRegistry
}

func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService, storageReg domain.StorageRegistry) *Service {
	return &Service{database: database, cfg: cfg, authSvc: authSvc, storageReg: storageReg}
}

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	auth := s.authSvc.RequireAuth
	csrf := s.authSvc.RequireCSRF
	mux.Handle("GET /api/v1/shares", auth(http.HandlerFunc(s.handleListShares)))
	mux.Handle("POST /api/v1/shares", auth(csrf(http.HandlerFunc(s.handleCreateShare))))
	mux.Handle("DELETE /api/v1/shares/{id}", auth(csrf(http.HandlerFunc(s.handleRevokeShare))))
	mux.Handle("POST /api/v1/shares/{id}/reset-code", auth(csrf(http.HandlerFunc(s.handleResetCode))))

	var origins []string
	if s.cfg != nil {
		origins = s.cfg.AllowedOrigins
	}
	mux.Handle("GET /api/v1/shares/{id}/targets", auth(http.HandlerFunc(s.targets)))
	mux.Handle("GET /api/v1/shares/{id}/access", auth(http.HandlerFunc(s.getAccess)))
	mux.Handle("PUT /api/v1/shares/{id}/access", auth(csrf(http.HandlerFunc(s.setAccess))))
	mux.Handle("GET /api/v1/shares/incoming", auth(http.HandlerFunc(s.incoming)))
	mux.Handle("GET /api/v1/share-submissions", auth(http.HandlerFunc(s.submissions)))
	mux.Handle("GET /api/v1/share-submissions/{id}", auth(http.HandlerFunc(s.downloadSubmission)))
	mux.Handle("POST /api/v1/share-submissions/{id}", auth(csrf(http.HandlerFunc(s.review))))
	optional := s.authSvc.OptionalAuth
	origin := httpwrap.RequireOrigin(origins)
	write := func(fn http.HandlerFunc) http.Handler {
		member := csrf(fn)
		return optional(origin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if domain.PrincipalFromContext(r.Context()) != nil {
				member.ServeHTTP(w, r)
				return
			}
			fn(w, r)
		})))
	}
	mux.Handle("GET /api/v1/public/shares/{token}", optional(http.HandlerFunc(s.handlePublicShare)))
	mux.Handle("POST /api/v1/public/shares/{token}/unlock", optional(origin(http.HandlerFunc(s.handleUnlock))))
	mux.Handle("GET /api/v1/public/shares/{token}/children", optional(http.HandlerFunc(s.handlePublicChildren)))
	mux.Handle("GET /api/v1/public/shares/{token}/download", optional(http.HandlerFunc(s.handlePublicDownload)))
	mux.Handle("GET /api/v1/public/shares/{token}/preview", optional(http.HandlerFunc(s.handlePublicPreview)))
	mux.Handle("PUT /api/v1/public/shares/{token}/content", write(s.putContent))
	mux.Handle("PATCH /api/v1/public/shares/{token}/nodes/{node}", write(s.changeNode))
	mux.Handle("DELETE /api/v1/public/shares/{token}/nodes/{node}", write(s.changeNode))
	mux.Handle("POST /api/v1/public/shares/{token}/reshare", auth(csrf(http.HandlerFunc(s.reshare))))
}

const nodeSelectColumns = `n.id, n.parent_id, n.display_name, n.kind, n.file_type, n.media_kind,
	n.version, n.policy_id, COALESCE((SELECT sp.label FROM storage_policies sp WHERE sp.id = n.policy_id), '') AS policy_name,
	n.size_bytes, n.sha256, n.etag, n.mime_type, n.tags_json, n.custom_meta_json,
	n.starred, n.locked, n.folder_color, n.folder_emoji, n.deleted_at, n.purge_at, n.created_at, n.updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(sc rowScanner) (*domain.NodeDTO, error) {
	var n domain.NodeDTO
	var tagsJSON, metaJSON string
	var starred, locked int
	var deletedAt, purgeAt sql.NullString
	var size int64
	err := sc.Scan(
		&n.ID, &n.ParentID, &n.DisplayName, &n.Kind, &n.FileType, &n.MediaKind,
		&n.Version, &n.PolicyID, &n.PolicyName,
		&size, &n.SHA256, &n.ETag, &n.MimeType, &tagsJSON, &metaJSON,
		&starred, &locked, &n.FolderColor, &n.FolderEmoji,
		&deletedAt, &purgeAt, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	n.SizeBytes = domain.FormatBytesString(size)
	n.Tags = []string{}
	if strings.TrimSpace(tagsJSON) != "" {
		_ = json.Unmarshal([]byte(tagsJSON), &n.Tags)
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}
	n.CustomMeta = map[string]string{}
	if strings.TrimSpace(metaJSON) != "" {
		_ = json.Unmarshal([]byte(metaJSON), &n.CustomMeta)
	}
	if n.CustomMeta == nil {
		n.CustomMeta = map[string]string{}
	}
	n.Starred = starred != 0
	n.Locked = locked != 0
	if deletedAt.Valid {
		v := deletedAt.String
		n.DeletedAt = &v
	}
	if purgeAt.Valid {
		v := purgeAt.String
		n.PurgeAt = &v
	}
	return &n, nil
}

func errNotFound() *domain.APIError {
	return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "资源不存在或无权访问", false)
}

func errInvalid(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, msg, false)
}

func errForbidden(msg string) *domain.APIError {
	return domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, msg, false)
}

func statusErr(status int, code, msg string, retryable bool) *domain.APIError {
	return domain.NewAPIError(status, code, msg, retryable)
}

func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func generateShareToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func generateExtractCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, len(b))
	for i := range b {
		out[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(out), nil
}

func verifyArgon2id(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iterations, &parallelism); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	computed := argon2.IDKey([]byte(password), salt, iterations, mem, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(computed, expected) == 1
}

type shareRow struct {
	ID            string
	OwnerID       string
	NodeID        string
	TokenHash     string
	TokenPrefix   string
	TokenEnc      string
	PasswordHash  string
	HasPassword   bool
	AllowPreview  bool
	AllowDownload bool
	ExpiresAt     *string
	RevokedAt     *string
	Views         int64
	Downloads     int64
	AuthVersion   int
	PublicRead    bool
	SourceID      string
	SourceVersion int
	Price         int64
	CreatedAt     string
	UpdatedAt     string
}

func scanShare(sc rowScanner) (*shareRow, error) {
	var sh shareRow
	var hasPw, allowPrev, allowDl int
	var expires, revoked sql.NullString
	err := sc.Scan(&sh.ID, &sh.OwnerID, &sh.NodeID, &sh.TokenHash, &sh.TokenPrefix, &sh.TokenEnc, &sh.PasswordHash,
		&hasPw, &allowPrev, &allowDl, &expires, &revoked, &sh.Views, &sh.Downloads, &sh.AuthVersion,
		&sh.CreatedAt, &sh.UpdatedAt, &sh.PublicRead, &sh.SourceID, &sh.SourceVersion, &sh.Price)
	if err != nil {
		return nil, err
	}
	sh.HasPassword = hasPw != 0
	sh.AllowPreview = allowPrev != 0
	sh.AllowDownload = allowDl != 0
	if expires.Valid {
		v := expires.String
		sh.ExpiresAt = &v
	}
	if revoked.Valid {
		v := revoked.String
		sh.RevokedAt = &v
	}
	return &sh, nil
}

const shareSelectColumns = `id, owner_id, node_id, token_hash, token_prefix, token_enc, password_hash, has_password,
	allow_preview, allow_download, expires_at, revoked_at, views, downloads, auth_version, created_at, updated_at,
	public_read, COALESCE(source_share_id,''), COALESCE(source_version,0),
	COALESCE((SELECT price_cents FROM share_prices WHERE share_id=shares.id),0)`

func (s *Service) loadOwnedShare(ctx context.Context, ownerID, shareID string) (*shareRow, *domain.APIError) {
	sh, err := scanShare(s.database.QueryRow(ctx, `SELECT `+shareSelectColumns+` FROM shares WHERE id = ? AND owner_id = ?`, shareID, ownerID))
	if err == sql.ErrNoRows {
		return nil, errNotFound()
	}
	if err != nil {
		return nil, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询分享失败", true)
	}
	return sh, nil
}

func (s *Service) tokenKey() [32]byte {
	base := []byte("meowpan")
	if s.cfg != nil && len(s.cfg.SessionSecret) > 0 {
		base = s.cfg.SessionSecret
	}
	return sha256.Sum256(base)
}

func (s *Service) encryptShareToken(token string) (string, error) {
	key := s.tokenKey()
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(token), nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *Service) decryptShareToken(encoded string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	key := s.tokenKey()
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("share token ciphertext too short")
	}
	nonce := raw[:gcm.NonceSize()]
	ciphertext := raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func decodeOptionalJSONBody(r *http.Request, dst any) *domain.APIError {
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		return errInvalid("请求体读取失败")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errInvalid("请求体格式无效: " + err.Error())
	}
	return nil
}

func (s *Service) cookieSecret() []byte {
	base := []byte("meowpan")
	if s.cfg != nil {
		if len(s.cfg.SessionSecret) > 0 {
			base = append(append([]byte{}, s.cfg.SessionSecret...), []byte(":share-unlock")...)
		}
	}
	sum := sha256.Sum256(base)
	return sum[:]
}

func (s *Service) cookieName(shareID string) string {
	return "meowpan_share_" + shareID
}

func (s *Service) signCookie(shareID string, authVersion int, expUnix int64) string {
	payload := fmt.Sprintf("%s|%d|%d", shareID, authVersion, expUnix)
	mac := hmac.New(sha256.New, s.cookieSecret())
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "|" + sig
}

func (s *Service) verifyCookieValue(value, wantShareID string, wantAuthVersion int) bool {
	parts := strings.Split(value, "|")
	if len(parts) != 4 {
		return false
	}
	shareID := parts[0]
	ver, err1 := strconv.Atoi(parts[1])
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	sig := parts[3]
	if err1 != nil || err2 != nil || shareID != wantShareID || ver != wantAuthVersion {
		return false
	}
	if time.Now().UTC().Unix() > exp {
		return false
	}
	payload := fmt.Sprintf("%s|%d|%d", shareID, ver, exp)
	mac := hmac.New(sha256.New, s.cookieSecret())
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(sig), []byte(expected))
}

func (s *Service) hasValidUnlock(r *http.Request, sh *shareRow) bool {
	c, err := r.Cookie(s.cookieName(sh.ID))
	if err != nil {
		return false
	}
	return s.verifyCookieValue(c.Value, sh.ID, sh.AuthVersion)
}

func (s *Service) setUnlockCookie(w http.ResponseWriter, sh *shareRow) {
	exp := time.Now().UTC().Add(24 * time.Hour)
	if sh.ExpiresAt != nil {
		if shareExp, err := time.Parse(time.RFC3339Nano, *sh.ExpiresAt); err == nil && shareExp.Before(exp) {
			exp = shareExp
		}
	}
	expUnix := exp.Unix()
	maxAge := int(time.Until(exp).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	cookie := &http.Cookie{
		Name:     s.cookieName(sh.ID),
		Value:    s.signCookie(sh.ID, sh.AuthVersion, expUnix),
		Path:     "/api/v1/public/shares",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg != nil && s.cfg.CookieSecure,
		MaxAge:   maxAge,
	}
	if s.cfg != nil && strings.EqualFold(s.cfg.CookieSameSite, "none") {
		cookie.SameSite = http.SameSiteNoneMode
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
}

func shareURL(cfg *config.Config, token string) string {
	base := ""
	if cfg != nil {
		base = strings.TrimRight(cfg.BaseURL, "/")
	}
	return base + "/s/" + token
}

func (s *Service) visibleDerived(ctx context.Context, uid, id string, st db.SiteSettings) (bool, *domain.APIError) {
	sh, ae := s.loadOwnedShare(ctx, uid, id)
	if ae != nil {
		return false, ae
	}
	sc, ae := openShare(ctx, s.database, sh, st)
	if ae != nil && ae.HTTPStatus >= 500 {
		return false, ae
	}
	return ae == nil && sc.Root.visible(), nil
}

// CountVisible matches the owner's list, including revoked records. Only
// non-revoked delegated links need a live check of the source permissions.
func (s *Service) CountVisible(ctx context.Context, uid string) (int, error) {
	var count int
	err := s.database.QueryRow(ctx, `SELECT COUNT(*) FROM shares
		WHERE owner_id=? AND (source_share_id IS NULL OR revoked_at IS NOT NULL)`, uid).Scan(&count)
	if err != nil {
		return 0, err
	}
	links, err := db.Project(ctx, s.database, `SELECT id FROM shares
		WHERE owner_id=? AND source_share_id IS NOT NULL AND revoked_at IS NULL`, uid)
	if err != nil || len(links) == 0 {
		return count, err
	}
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return 0, err
	}
	for _, link := range links {
		visible, ae := s.visibleDerived(ctx, uid, link["id"].(string), st)
		if ae != nil {
			return 0, ae
		}
		if visible {
			count++
		}
	}
	return count, nil
}

func (s *Service) handleListShares(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	rows, err := s.database.Query(r.Context(), `
		SELECT s.id, s.node_id, s.token_enc, s.has_password, s.allow_preview, s.allow_download, s.expires_at, s.revoked_at,
			s.views, s.downloads, s.created_at,
			n.display_name, n.kind, n.file_type, n.size_bytes,
			COALESCE(p.label, ''),s.source_share_id IS NOT NULL
		FROM shares s
		JOIN nodes n ON n.id = s.node_id
		LEFT JOIN storage_policies p ON p.id = n.policy_id
		WHERE s.owner_id = ?
		ORDER BY s.created_at DESC, s.id DESC
	`, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询分享列表失败", true))
		return
	}
	defer rows.Close()
	items := make([]domain.ShareDTO, 0)
	var derived []int
	for rows.Next() {
		var dto domain.ShareDTO
		var hasPw, allowPrev, allowDl int
		var expires, revoked sql.NullString
		var size int64
		var tokenEnc string
		var fromSource bool
		if err := rows.Scan(&dto.ID, &dto.NodeID, &tokenEnc, &hasPw, &allowPrev, &allowDl, &expires, &revoked,
			&dto.Views, &dto.Downloads, &dto.CreatedAt,
			&dto.NodeName, &dto.NodeKind, &dto.FileType, &size, &dto.PolicyName, &fromSource); err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "解析分享列表失败", true))
			return
		}
		dto.SizeBytes = domain.FormatBytesString(size)
		if strings.TrimSpace(tokenEnc) != "" {
			if token, decErr := s.decryptShareToken(tokenEnc); decErr == nil && token != "" {
				dto.Token = token
				dto.URL = "/s/" + token
			}
		}
		dto.HasPassword = hasPw != 0
		dto.AllowPreview = allowPrev != 0
		dto.AllowDownload = allowDl != 0
		if expires.Valid {
			v := expires.String
			dto.ExpiresAt = &v
		}
		if revoked.Valid {
			v := revoked.String
			dto.RevokedAt = &v
		}
		if fromSource {
			derived = append(derived, len(items))
		}
		items = append(items, dto)
	}
	if err := rows.Err(); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "读取分享列表失败", true))
		return
	}
	if len(derived) > 0 {
		st, e := db.Settings(r.Context(), s.database, s.cfg)
		if e != nil {
			httpwrap.WriteError(w, r, asError(e))
			return
		}
		hidden := map[string]bool{}
		for _, i := range derived {
			dto := &items[i]
			visible, ae := s.visibleDerived(r.Context(), p.UserID, dto.ID, st)
			if ae != nil {
				httpwrap.WriteError(w, r, ae)
				return
			}
			if !visible {
				dto.NodeName = "原授权已失效"
				dto.SizeBytes = "0"
				dto.PolicyName = ""
				dto.FileType = ""
				dto.URL = ""
				dto.Token = ""
				if dto.RevokedAt == nil {
					hidden[dto.ID] = true
				}
			}
		}
		items = slices.DeleteFunc(items, func(item domain.ShareDTO) bool { return hidden[item.ID] })
	}
	total := int64(len(items))
	httpwrap.WriteList(w, r, http.StatusOK, items, domain.PageMeta{Total: &total})
}

func (s *Service) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	st, err := db.Settings(r.Context(), s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	var allowed int
	if err := s.database.QueryRow(r.Context(), `SELECT g.share_enabled FROM groups g JOIN users u ON u.group_id=g.id WHERE u.id=?`, p.UserID).Scan(&allowed); err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	if !st.PublicShareEnabled || allowed == 0 {
		httpwrap.WriteError(w, r, errForbidden("公开分享已关闭，无法创建分享链接"))
		return
	}
	var req struct {
		NodeID        string  `json:"node_id"`
		Password      string  `json:"password"`
		AutoPassword  bool    `json:"auto_password"`
		ExpiresInDays *int    `json:"expires_in_days"`
		ExpiresAt     *string `json:"expires_at"`
		AllowPreview  *bool   `json:"allow_preview"`
		AllowDownload *bool   `json:"allow_download"`
	}
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if strings.TrimSpace(req.NodeID) == "" {
		httpwrap.WriteError(w, r, errInvalid("node_id 不能为空"))
		return
	}
	node, err := scanNode(s.database.QueryRow(r.Context(), `
		SELECT `+nodeSelectColumns+` FROM nodes n
		WHERE n.id = ? AND n.owner_id = ? AND n.deleted_at IS NULL
	`, req.NodeID, p.UserID))
	if err == sql.ErrNoRows {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询分享节点失败", true))
		return
	}
	token, err := generateShareToken()
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "生成分享令牌失败", true))
		return
	}
	tokenEnc, err := s.encryptShareToken(token)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "加密分享令牌失败", true))
		return
	}
	plainCode := ""
	passwordHash := ""
	hasPassword := false
	if req.AutoPassword || strings.TrimSpace(req.Password) != "" {
		hasPassword = true
		plainCode = req.Password
		if strings.TrimSpace(plainCode) == "" {
			plainCode, err = generateExtractCode()
			if err != nil {
				httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "生成提取码失败", true))
				return
			}
		}
		passwordHash, err = db.HashPasswordArgon2id(plainCode)
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "生成提取码失败", true))
			return
		}
	}
	nowTime := time.Now().UTC()
	var expiresAt *string
	if req.ExpiresAt != nil {
		if req.ExpiresInDays != nil {
			httpwrap.WriteError(w, r, errInvalid("到期时间与有效天数只能指定一项"))
			return
		}
		expiry, err := db.Expiry(*req.ExpiresAt)
		if err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		v, ok := expiry.(string)
		if !ok {
			httpwrap.WriteError(w, r, errInvalid("请选择到期时间"))
			return
		}
		expiresAt = &v
	} else {
		days := 7
		if req.ExpiresInDays != nil {
			days = *req.ExpiresInDays
		}
		if days < 0 {
			httpwrap.WriteError(w, r, errInvalid("有效期不能为负数"))
			return
		}
		if days > 0 {
			v := nowTime.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339Nano)
			expiresAt = &v
		}
	}
	allowPreview := true
	if req.AllowPreview != nil {
		allowPreview = *req.AllowPreview
	}
	allowDownload := true
	if req.AllowDownload != nil {
		allowDownload = *req.AllowDownload
	}
	shareID := newID("shr")
	now := nowTime.Format(time.RFC3339Nano)
	prefix := token
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	_, err = s.database.Exec(r.Context(), `
		INSERT INTO shares (id, owner_id, node_id, token_hash, token_prefix, token_enc, password_hash, has_password,
			allow_preview, allow_download, expires_at, revoked_at, views, downloads, auth_version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, 0, 0, 1, ?, ?)
	`, shareID, p.UserID, node.ID, hashToken(token), prefix, tokenEnc, passwordHash, b2i(hasPassword),
		b2i(allowPreview), b2i(allowDownload), expiresAt, now, now)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "创建分享失败", true))
		return
	}
	s.recordAudit(r, p, "share.create", shareID, map[string]any{
		"node_id": node.ID, "has_password": hasPassword, "allow_preview": allowPreview, "allow_download": allowDownload,
	})
	dto := domain.ShareDTO{
		ID:            shareID,
		NodeID:        node.ID,
		NodeName:      node.DisplayName,
		NodeKind:      node.Kind,
		FileType:      node.FileType,
		SizeBytes:     node.SizeBytes,
		PolicyName:    node.PolicyName,
		Token:         token,
		ExtractCode:   plainCode,
		URL:           shareURL(s.cfg, token),
		HasPassword:   hasPassword,
		AllowPreview:  allowPreview,
		AllowDownload: allowDownload,
		ExpiresAt:     expiresAt,
		Views:         0,
		Downloads:     0,
		CreatedAt:     now,
	}
	httpwrap.WriteJSON(w, r, http.StatusCreated, dto)
}

func (s *Service) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	sh, apiErr := s.loadOwnedShare(r.Context(), p.UserID, id)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if sh.RevokedAt != nil {
		httpwrap.WriteNoContent(w, r)
		return
	}
	now := nowString()
	if _, err := s.database.Exec(r.Context(), `
		UPDATE shares SET revoked_at = ?, updated_at = ?, auth_version = auth_version + 1 WHERE ((id = ? AND owner_id = ?) OR source_share_id=?) AND revoked_at IS NULL
	`, now, now, id, p.UserID, id); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "撤销分享失败", true))
		return
	}
	s.recordAudit(r, p, "share.revoke", id, map[string]any{"node_id": sh.NodeID})
	httpwrap.WriteNoContent(w, r)
}

func (s *Service) handleResetCode(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	id := r.PathValue("id")
	if _, apiErr := s.loadOwnedShare(r.Context(), p.UserID, id); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if apiErr := decodeOptionalJSONBody(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	code := strings.TrimSpace(req.Password)
	if code != "" {
		if n := len([]rune(code)); n < 4 || n > 32 {
			httpwrap.WriteError(w, r, errInvalid("提取码长度须为 4-32 个字符"))
			return
		}
	} else {
		var err error
		code, err = generateExtractCode()
		if err != nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "生成提取码失败", true))
			return
		}
	}
	hash, err := db.HashPasswordArgon2id(code)
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "生成提取码失败", true))
		return
	}
	now := nowString()
	if _, err := s.database.Exec(r.Context(), `
		UPDATE shares SET password_hash = ?, has_password = 1, auth_version = auth_version + 1, updated_at = ?
		WHERE id = ? AND owner_id = ?
	`, hash, now, id, p.UserID); err != nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusInternalServerError, domain.CodeInternalError, "重置提取码失败", true))
		return
	}
	s.recordAudit(r, p, "share.reset_code", id, map[string]any{"has_password": true})
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{
		"id":           id,
		"extract_code": code,
		"has_password": true,
	})
}

func (s *Service) recordAudit(r *http.Request, p *domain.Principal, action, targetID string, details map[string]any) {
	if s.database == nil || p == nil {
		return
	}
	s.database.RecordAudit(r.Context(), domain.AuditEventDTO{
		Level:      "info",
		Service:    "api",
		Action:     action,
		ActorID:    p.UserID,
		ActorRole:  p.Role,
		TargetType: "share",
		TargetID:   targetID,
		RequestID:  httpwrap.RequestID(r.Context()),
		TraceID:    httpwrap.TraceID(r.Context()),
		Details:    details,
	})
}

func (s *Service) listChildren(ctx context.Context, ownerID, parentID string) ([]domain.NodeDTO, error) {
	rows, err := s.database.Query(ctx, `
		SELECT `+nodeSelectColumns+` FROM nodes n
		WHERE n.owner_id = ? AND n.parent_id = ? AND n.deleted_at IS NULL
		ORDER BY CASE WHEN n.kind = 'folder' THEN 0 ELSE 1 END ASC, LOWER(n.display_name) ASC, n.id ASC
	`, ownerID, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := make([]domain.NodeDTO, 0)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, *n)
	}
	return children, rows.Err()
}

type guestNodeDTO struct {
	Actions     []string          `json:"actions"`
	ID          string            `json:"id"`
	ParentID    string            `json:"parent_id"`
	DisplayName string            `json:"display_name"`
	Kind        string            `json:"kind"`
	FileType    string            `json:"file_type"`
	MediaKind   string            `json:"media_kind,omitempty"`
	Version     int               `json:"version"`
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
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

func toGuestNodeDTO(n *domain.NodeDTO, actions mask) guestNodeDTO {
	if actions&(read|download) == 0 {
		return guestNodeDTO{ID: n.ID, ParentID: n.ParentID, DisplayName: n.DisplayName, Kind: n.Kind, FileType: n.FileType,
			Version: n.Version, SizeBytes: n.SizeBytes, Actions: actions.names(), Tags: []string{}, CustomMeta: map[string]string{}}
	}
	return guestNodeDTO{
		Actions:     actions.names(),
		ID:          n.ID,
		ParentID:    n.ParentID,
		DisplayName: n.DisplayName,
		Kind:        n.Kind,
		FileType:    n.FileType,
		MediaKind:   n.MediaKind,
		Version:     n.Version,
		PolicyName:  n.PolicyName,
		SizeBytes:   n.SizeBytes,
		SHA256:      n.SHA256,
		ETag:        n.ETag,
		MimeType:    n.MimeType,
		Tags:        n.Tags,
		CustomMeta:  n.CustomMeta,
		Starred:     n.Starred,
		Locked:      n.Locked,
		FolderColor: n.FolderColor,
		FolderEmoji: n.FolderEmoji,
		CreatedAt:   n.CreatedAt,
		UpdatedAt:   n.UpdatedAt,
	}
}

func (s *Service) handlePublicShare(w http.ResponseWriter, r *http.Request) {
	sc, ae := s.loadPublicShare(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	s.showShare(w, r, sc, !sc.Share.HasPassword || s.hasValidUnlock(r, sc.Share))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if strings.TrimSpace(r.RemoteAddr) != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (s *Service) handleUnlock(w http.ResponseWriter, r *http.Request) {
	sc, apiErr := s.loadPublicShare(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	bucketKey := "share_unlock:" + sc.Share.ID + ":" + clientIP(r)
	linkBucketKey := "share_unlock_link:" + sc.Share.ID
	allowed, retryAfter := s.database.CheckRateLimit(r.Context(), bucketKey, 5, 10*time.Minute)
	linkAllowed, linkRetryAfter := s.database.CheckRateLimit(r.Context(), linkBucketKey, 20, 10*time.Minute)
	if !allowed || !linkAllowed {
		wait := retryAfter
		if !allowed && linkAllowed {
			wait = retryAfter
		} else if allowed && !linkAllowed {
			wait = linkRetryAfter
		} else if linkRetryAfter > wait {
			wait = linkRetryAfter
		}
		ae := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "尝试次数过多，请稍后再试", true)
		ae.RetryAfterSeconds = &wait
		httpwrap.WriteError(w, r, ae)
		return
	}
	var req struct {
		Code        string `json:"code"`
		ExtractCode string `json:"extract_code"`
	}
	defer func() { _ = r.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if len(strings.TrimSpace(string(raw))) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			httpwrap.WriteError(w, r, errInvalid("请求体格式无效"))
			return
		}
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		code = strings.TrimSpace(req.ExtractCode)
	}
	if sc.Share.HasPassword {
		if code == "" || !verifyArgon2id(sc.Share.PasswordHash, code) {
			httpwrap.WriteError(w, r, errForbidden("提取码错误"))
			return
		}
	}
	_, _ = s.database.Exec(r.Context(), `DELETE FROM rate_limit_buckets WHERE bucket_key IN (?, ?)`, bucketKey, linkBucketKey)
	s.setUnlockCookie(w, sc.Share)
	s.showShare(w, r, sc, true)
}

func (s *Service) requireUnlocked(r *http.Request, sc *publicShareContext) *domain.APIError {
	if sc.Share.HasPassword && !s.hasValidUnlock(r, sc.Share) {
		return errForbidden("分享链接需要提取码")
	}
	if sc.PaymentRequired {
		return errForbidden("请先购买此分享")
	}
	return nil
}

func (s *Service) handlePublicChildren(w http.ResponseWriter, r *http.Request) {
	sc, apiErr := s.loadPublicShare(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.requireUnlocked(r, sc); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	parentID := strings.TrimSpace(r.URL.Query().Get("parent_id"))
	if parentID == "" {
		parentID = sc.Share.NodeID
	}
	parent, ae := sc.resolve(r.Context(), s.database, parentID)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	guestChildren, ae := s.visibleChildren(r.Context(), sc, parent)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	total := int64(len(guestChildren))
	w.Header().Set("Cache-Control", "private, no-store")
	httpwrap.WriteList(w, r, http.StatusOK, guestChildren, domain.PageMeta{Total: &total})
}

func (s *Service) resolveShareFile(ctx context.Context, sc *publicShareContext, nodeID string, action mask) (*domain.NodeDTO, string, string, int64, string, *domain.APIError) {
	target, apiErr := sc.resolve(ctx, s.database, nodeID)
	if apiErr != nil {
		return nil, "", "", 0, "", apiErr
	}
	if !target.rights().has(action) {
		return nil, "", "", 0, "", errForbidden("无权访问此文件")
	}
	node := target.node
	if node.Kind != "file" {
		return nil, "", "", 0, "", errInvalid("目录不能直接下载")
	}
	var objectID string
	if err := s.database.QueryRow(ctx, `SELECT COALESCE(object_id, '') FROM nodes WHERE id = ? AND owner_id = ?`, node.ID, sc.Share.OwnerID).Scan(&objectID); err != nil || objectID == "" {
		return nil, "", "", 0, "", errNotFound()
	}
	var policyID, storageKey, mimeType string
	var size int64
	err := s.database.QueryRow(ctx, `SELECT policy_id, storage_key, size_bytes, mime_type FROM objects WHERE id = ?`, objectID).Scan(&policyID, &storageKey, &size, &mimeType)
	if err == sql.ErrNoRows {
		return nil, "", "", 0, "", errNotFound()
	}
	if err != nil {
		return nil, "", "", 0, "", statusErr(http.StatusInternalServerError, domain.CodeInternalError, "查询对象失败", true)
	}
	return node, policyID, storageKey, size, mimeType, nil
}

func parseRangeHeader(header string, total int64) (start, end int64, isRange bool, invalid bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, total - 1, false, false
	}
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, true, true
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		spec = strings.Split(spec, ",")[0]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, true, true
	}
	a, b := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if a == "" {
		var n int64
		if _, err := fmt.Sscanf(b, "%d", &n); err != nil || n <= 0 || total == 0 {
			return 0, 0, true, true
		}
		if n > total {
			n = total
		}
		return total - n, total - 1, true, false
	}
	var st int64
	if _, err := fmt.Sscanf(a, "%d", &st); err != nil || st < 0 || (total > 0 && st >= total) {
		return 0, 0, true, true
	}
	if total == 0 && st != 0 {
		return 0, 0, true, true
	}
	if b == "" {
		return st, total - 1, true, false
	}
	var en int64
	if _, err := fmt.Sscanf(b, "%d", &en); err != nil || en < st {
		return 0, 0, true, true
	}
	if total > 0 && en >= total {
		en = total - 1
	}
	return st, en, true, false
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, `"`, "'")
	if strings.TrimSpace(name) == "" {
		return "download"
	}
	return name
}

func previewContentType(head []byte, declared string) string {
	sniffed := strings.ToLower(http.DetectContentType(head))
	decl := strings.ToLower(strings.TrimSpace(declared))
	headLower := strings.ToLower(string(head))
	active := strings.HasPrefix(sniffed, "text/html") ||
		strings.Contains(sniffed, "svg") ||
		strings.Contains(decl, "svg") ||
		strings.Contains(sniffed, "javascript") ||
		strings.Contains(decl, "javascript") ||
		strings.Contains(headLower, "<svg") ||
		strings.Contains(headLower, "<!doctype html") ||
		strings.Contains(headLower, "<html")
	if active {
		return "text/plain; charset=utf-8"
	}
	if sniffed == "" {
		return "application/octet-stream"
	}
	return sniffed
}

func (s *Service) handlePublicDownload(w http.ResponseWriter, r *http.Request) {
	sc, apiErr := s.loadPublicShare(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.requireUnlocked(r, sc); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if !sc.Share.AllowDownload {
		httpwrap.WriteError(w, r, errForbidden("该分享不允许下载"))
		return
	}
	nodeID := strings.TrimSpace(r.URL.Query().Get("node_id"))
	if nodeID == "" {
		nodeID = sc.Share.NodeID
	}
	node, policyID, storageKey, total, mimeType, apiErr := s.resolveShareFile(r.Context(), sc, nodeID, download)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	driver, _, apiErr := s.storageReg.DriverForPolicy(r.Context(), policyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	start, end, isRange, invalid := parseRangeHeader(r.Header.Get("Range"), total)
	if invalid || (total == 0 && isRange) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusRequestedRangeNotSatisfiable, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	length := int64(0)
	if total > 0 {
		length = end - start + 1
	}
	rc, _, err := driver.OpenRange(r.Context(), storageKey, start, length)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "读取存储对象失败", true))
		return
	}
	defer rc.Close()
	_, _ = s.database.Exec(r.Context(), `UPDATE shares SET downloads = downloads + 1 WHERE id = ?`, sc.Share.ID)
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeFilename(node.DisplayName)}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.WriteHeader(status)
	if length > 0 {
		_, _ = io.Copy(httpwrap.ThrottleDownload(r, s.database, sc.Share.OwnerID, w), io.LimitReader(rc, length))
	}
}

func (s *Service) handlePublicPreview(w http.ResponseWriter, r *http.Request) {
	sc, apiErr := s.loadPublicShare(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if apiErr := s.requireUnlocked(r, sc); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	if !sc.Share.AllowPreview {
		httpwrap.WriteError(w, r, errForbidden("该分享不允许预览"))
		return
	}
	nodeID := strings.TrimSpace(r.URL.Query().Get("node_id"))
	if nodeID == "" {
		nodeID = sc.Share.NodeID
	}
	node, policyID, storageKey, total, mimeType, apiErr := s.resolveShareFile(r.Context(), sc, nodeID, read)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	driver, _, apiErr := s.storageReg.DriverForPolicy(r.Context(), policyID)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	sniffLen := int64(512)
	if total < sniffLen {
		sniffLen = total
	}
	var head []byte
	if sniffLen > 0 {
		rc, _, err := driver.OpenRange(r.Context(), storageKey, 0, sniffLen)
		if err != nil || rc == nil {
			httpwrap.WriteError(w, r, statusErr(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "读取存储对象失败", true))
			return
		}
		head = make([]byte, sniffLen)
		nread, _ := io.ReadFull(rc, head)
		head = head[:nread]
		_ = rc.Close()
	}
	contentType := previewContentType(head, mimeType)
	start, end, isRange, invalid := parseRangeHeader(r.Header.Get("Range"), total)
	if invalid || (total == 0 && isRange) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusRequestedRangeNotSatisfiable, domain.CodeInvalidArgument, "请求范围无效", false))
		return
	}
	length := int64(0)
	if total > 0 {
		length = end - start + 1
	}
	rc, _, err := driver.OpenRange(r.Context(), storageKey, start, length)
	if err != nil || rc == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "读取存储对象失败", true))
		return
	}
	defer rc.Close()
	_, _ = s.database.Exec(r.Context(), `UPDATE shares SET downloads = downloads + 1 WHERE id = ?`, sc.Share.ID)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": sanitizeFilename(node.DisplayName)}))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.WriteHeader(status)
	if length > 0 {
		_, _ = io.Copy(httpwrap.ThrottleDownload(r, s.database, sc.Share.OwnerID, w), io.LimitReader(rc, length))
	}
}

package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type managedUser struct {
	domain.User
	LastLoginAt   string `json:"last_login_at"`
	FileCount     int    `json:"file_count"`
	ShareCount    int    `json:"share_count"`
	PointsBalance int64  `json:"points_balance"`
}

type managedUserDetail struct {
	managedUser
	ActiveSessionCount int                `json:"active_session_count"`
	Identities         []auth.IdentityDTO `json:"identities"`
}

const userQuery = `SELECT u.id,u.email,u.name,u.bio,u.avatar_text,u.avatar_bg,u.avatar_url,u.group_id,g.name AS group_name,
 u.role,u.status,u.two_fa_enabled,u.quota_limit_bytes,u.quota_used_bytes,u.quota_reserved_bytes,
 u.last_ip,u.created_at,u.updated_at,u.preferences_json,COALESCE((SELECT last_auth_at FROM sessions WHERE user_id=u.id ORDER BY REPLACE(last_auth_at,'Z','') DESC LIMIT 1),'') AS last_login_at
 FROM users u JOIN groups g ON u.group_id=g.id`

func scanUser(sc scanner) (managedUser, error) {
	var u managedUser
	var raw string
	err := sc.Scan(&u.ID, &u.Email, &u.Name, &u.Bio, &u.AvatarText, &u.AvatarBg, &u.AvatarURL, &u.GroupID, &u.GroupName,
		&u.Role, &u.Status, &u.TwoFAEnabled, &u.QuotaLimitBytes, &u.QuotaUsedBytes, &u.QuotaReservedBytes,
		&u.LastIP, &u.CreatedAt, &u.UpdatedAt, &raw, &u.LastLoginAt)
	u.Preferences = auth.Preferences(raw)
	return u, err
}

// placeholders renders "?,?,?" for an IN list of the given length.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// enrichUsers adds file, share and spendable point totals for a page of users
// with two bounded queries instead of a correlated subquery per row.
func enrichUsers(ctx context.Context, q db.Reader, users []managedUser) error {
	if len(users) == 0 {
		return nil
	}
	ids := make([]string, len(users))
	for i := range users {
		ids[i] = users[i].ID
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	type stat struct{ files, shares int }
	stats := make(map[string]stat, len(ids))
	rows, err := q.Query(ctx, `SELECT u.id,
 (SELECT COUNT(*) FROM nodes n WHERE n.owner_id=u.id AND n.kind='file' AND n.deleted_at IS NULL),
 (SELECT COUNT(*) FROM shares s WHERE s.owner_id=u.id AND s.revoked_at IS NULL)
 FROM users u WHERE u.id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var s stat
		if err = rows.Scan(&id, &s.files, &s.shares); err != nil {
			rows.Close()
			return err
		}
		stats[id] = s
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	accounts := make([]any, len(ids))
	for i, id := range ids {
		accounts[i] = account(id)
	}
	points := make(map[string]int64, len(ids))
	var now string = domain.NowUTC()
	rows, err = q.Query(ctx, `SELECT account,COALESCE(SUM(delta),0) FROM point_entries
 WHERE account IN (`+placeholders(len(ids))+`) AND (release_at IS NULL OR release_at<=?) GROUP BY account`,
		append(accounts, now)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var acct string
		var total int64
		if err = rows.Scan(&acct, &total); err != nil {
			rows.Close()
			return err
		}
		points[acct] = total
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for i := range users {
		s := stats[users[i].ID]
		users[i].FileCount = s.files
		users[i].ShareCount = s.shares
		users[i].PointsBalance = points[account(users[i].ID)]
	}
	return nil
}

func (s *Service) listUsers(r *http.Request) (any, error) {
	q := r.URL.Query()
	if role := q.Get("role"); role != "" && role != domain.RoleAdmin && role != domain.RoleOperator && role != domain.RoleUser {
		return nil, invalid("role", "角色无效")
	}
	if status := q.Get("status"); status != "" && status != "disabled" && status != "active" {
		return nil, invalid("status", "用户状态无效")
	}
	var f filters
	f.search(q.Get("q"), "name", "email")
	for _, k := range []string{"role", "status", "group_id"} {
		f.equal(k, q.Get(k))
	}
	page, err := paginate(r.Context(), s.db, r, userQuery, f, "created_at",
		map[string]string{"created_at": "created_at", "last_login_at": "last_login_at", "quota_used_bytes": "quota_used_bytes", "name": "name"}, scanUser)
	if err != nil {
		return nil, err
	}
	if err = enrichUsers(r.Context(), s.db, page.Items); err != nil {
		return nil, err
	}
	return page, nil
}

type userChange struct {
	Email        *string         `json:"email"`
	Name         *string         `json:"name"`
	Bio          *string         `json:"bio"`
	Role         *string         `json:"role"`
	Status       *string         `json:"status"`
	GroupID      *string         `json:"group_id"`
	Quota        json.RawMessage `json:"quota_limit_bytes"`
	Password     *string         `json:"password"`
	AvatarText   *string         `json:"avatar_text"`
	AvatarBg     *string         `json:"avatar_bg"`
	PointsDelta  *int64          `json:"points_delta"`
	PointsReason *string         `json:"points_reason"`
}

func (c userChange) empty() bool {
	return c.Email == nil && c.Name == nil && c.Bio == nil && c.Role == nil && c.Status == nil &&
		c.GroupID == nil && c.Quota == nil && c.Password == nil && c.AvatarText == nil &&
		c.AvatarBg == nil && c.PointsDelta == nil && c.PointsReason == nil
}

func (s *Service) createUser(r *http.Request) (any, error) {
	var req struct {
		userChange
		Password string `json:"password"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if utf8.RuneCountInString(req.Password) < 8 {
		return nil, invalid("password", "密码至少需要 8 个字符")
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}
	return s.saveUser(r, req.userChange, "", true, hash)
}

func (s *Service) updateUser(r *http.Request) (any, error) {
	var req userChange
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.empty() {
		return nil, invalid("request", "请选择要更新的字段")
	}
	hash := ""
	if req.Password != nil {
		if utf8.RuneCountInString(*req.Password) < 8 {
			return nil, invalid("password", "密码至少需要 8 个字符")
		}
		var err error
		if hash, err = auth.HashPassword(*req.Password); err != nil {
			return nil, err
		}
	}
	return s.saveUser(r, req, r.PathValue("id"), false, hash)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

var errNegativePoints = conflict("可用积分不足，无法扣减")

// adjustPoints records one double-entry transfer between the user wallet and
// the system account, refusing a debit that would make the balance negative.
func adjustPoints(ctx context.Context, tx *db.Tx, uid string, delta int64, reason string) error {
	if delta == 0 {
		return nil
	}
	// Lock the wallet before reading its spendable balance.
	if _, err := tx.Exec(ctx, "UPDATE users SET group_id=group_id WHERE id=?", uid); err != nil {
		return err
	}
	n := delta
	if n < 0 {
		n = -n
	}
	if delta < 0 {
		available, _, err := balance(ctx, tx, uid)
		if err != nil {
			return err
		}
		if available < n {
			return errNegativePoints
		}
		return transfer(ctx, tx, "adm-"+uuid.NewString(), reason, account(uid), "system", n, nil)
	}
	return transfer(ctx, tx, "adm-"+uuid.NewString(), reason, "system", account(uid), n, nil)
}

func (s *Service) saveUser(r *http.Request, req userChange, id string, creating bool, hash string) (any, error) {
	ctx := r.Context()
	action := "user.update"
	if creating {
		id = "usr-" + uuid.NewString()
		action = "user.create"
	}
	var result managedUser
	err := s.mutate(r, action, "user", id, func(tx *db.Tx) error {
		u := domain.User{Role: domain.RoleUser, Status: "active"}
		var quota int64
		if creating {
			st, err := db.Settings(ctx, tx, s.cfg)
			if err != nil {
				return err
			}
			u.GroupID = st.DefaultGroupID
		} else {
			if err := tx.QueryRow(ctx, s.lock(`SELECT email,name,bio,avatar_text,avatar_bg,role,status,group_id,quota_limit_bytes FROM users WHERE id=?`), id).
				Scan(&u.Email, &u.Name, &u.Bio, &u.AvatarText, &u.AvatarBg, &u.Role, &u.Status, &u.GroupID, &quota); err != nil {
				return err
			}
		}
		activeAdmin := u.Role == domain.RoleAdmin && u.Status == "active"
		apply(&u.Email, req.Email)
		apply(&u.Name, req.Name)
		apply(&u.Bio, req.Bio)
		apply(&u.Role, req.Role)
		apply(&u.Status, req.Status)
		apply(&u.GroupID, req.GroupID)
		apply(&u.AvatarText, req.AvatarText)
		apply(&u.AvatarBg, req.AvatarBg)
		if creating {
			if u.AvatarText == "" {
				if name := []rune(u.Name); len(name) > 0 {
					u.AvatarText = strings.ToUpper(string(name[0]))
				}
			}
			if u.AvatarBg == "" {
				u.AvatarBg = "#0B57D0"
			}
		}
		u.AvatarText = strings.TrimSpace(u.AvatarText)
		u.AvatarBg = strings.TrimSpace(u.AvatarBg)
		u.Email = strings.ToLower(strings.TrimSpace(u.Email))
		u.Name = strings.TrimSpace(u.Name)
		addr, err := mail.ParseAddress(u.Email)
		if err != nil || addr.Address != u.Email || len(u.Email) > 254 || !strings.Contains(u.Email, "@") || !strings.Contains(u.Email[strings.LastIndexByte(u.Email, '@')+1:], ".") {
			return invalid("email", "请输入有效的邮箱地址")
		}
		if u.Name == "" || utf8.RuneCountInString(u.Name) > 120 {
			return invalid("name", "名称长度应为 1 至 120 个字符")
		}
		if utf8.RuneCountInString(u.Bio) > 2000 {
			return invalid("bio", "个人简介过长")
		}
		if n := utf8.RuneCountInString(u.AvatarText); n < 1 || n > 4 {
			return invalid("avatar_text", "请输入 1 到 4 个字符")
		}
		if u.AvatarBg == "" || utf8.RuneCountInString(u.AvatarBg) > 64 {
			return invalid("avatar_bg", "头像背景色格式无效")
		}
		if u.Role != domain.RoleAdmin && u.Role != domain.RoleOperator && u.Role != domain.RoleUser {
			return invalid("role", "角色无效")
		}
		if u.Status != "active" && u.Status != "disabled" {
			return invalid("status", "用户状态无效")
		}
		if activeAdmin && (u.Role != domain.RoleAdmin || u.Status != "active") {
			if err := protectAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		var groupQuota int64
		if err := tx.QueryRow(ctx, "SELECT quota_limit_bytes FROM groups WHERE id=?", u.GroupID).Scan(&groupQuota); errors.Is(err, sql.ErrNoRows) {
			return invalid("group_id", "用户组不存在")
		} else if err != nil {
			return err
		}
		if creating {
			quota = groupQuota
		}
		quota, err = bytesValue(req.Quota, "quota_limit_bytes", quota)
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE LOWER(email)=? AND id<>?)", u.Email, id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return duplicateEmail()
		}
		now := domain.NowUTC()
		if creating {
			_, err = tx.Exec(ctx, `INSERT INTO users(id,email,name,bio,role,status,group_id,quota_limit_bytes,password_hash,avatar_text,avatar_bg,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, u.Email, u.Name, u.Bio, u.Role, u.Status, u.GroupID, quota, hash, u.AvatarText, u.AvatarBg, now, now)
		} else {
			_, err = tx.Exec(ctx, `UPDATE users SET email=?,name=?,bio=?,role=?,status=?,group_id=?,quota_limit_bytes=?,avatar_text=?,avatar_bg=?,updated_at=? WHERE id=?`,
				u.Email, u.Name, u.Bio, u.Role, u.Status, u.GroupID, quota, u.AvatarText, u.AvatarBg, now, id)
		}
		if isUniqueConstraintError(err) {
			return duplicateEmail()
		}
		if err != nil {
			return err
		}
		if hash != "" {
			if _, err := tx.Exec(ctx, "UPDATE users SET password_hash=? WHERE id=?", hash, id); err != nil {
				return err
			}
			if err := revokeSessions(ctx, tx, id); err != nil {
				return err
			}
		}
		if u.Status == "disabled" {
			if err := revokeSessions(ctx, tx, id); err != nil {
				return err
			}
		}
		if req.PointsDelta != nil {
			reason := "admin_adjust"
			if req.PointsReason != nil {
				reason = firstNonEmpty(*req.PointsReason, reason)
			}
			if err := adjustPoints(ctx, tx, id, *req.PointsDelta, reason); err != nil {
				return err
			}
		}
		result, err = scanUser(tx.QueryRow(ctx, userQuery+" WHERE u.id=?", id))
		return err
	})
	if err != nil {
		return nil, err
	}
	if !creating {
		db.InvalidateUserAuthWithCache(ctx, s.getCache(), id)
	}
	items := []managedUser{result}
	if err = enrichUsers(ctx, s.db, items); err != nil {
		return nil, err
	}
	return items[0], nil
}

func duplicateEmail() *domain.APIError {
	e := domain.NewAPIError(409, domain.CodeNameConflict, "邮箱已被使用", false)
	e.FieldErrors = map[string]string{"email": e.Message}
	return e
}

func protectAdmin(ctx context.Context, tx *db.Tx, id string) error {
	if id == domain.PrincipalFromContext(ctx).UserID {
		return invalid("id", "请保留当前管理员账户及其管理权限")
	}
	var other bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id<>?)`, id).Scan(&other); err != nil {
		return err
	}
	if !other {
		return conflict("至少保留一名活跃管理员")
	}
	return nil
}
func revokeSessions(ctx context.Context, tx *db.Tx, id string) error {
	_, err := tx.Exec(ctx, "UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", domain.NowUTC(), id)
	return err
}

func (s *Service) resetPassword(r *http.Request) (any, error) {
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if utf8.RuneCountInString(req.NewPassword) < 8 {
		return nil, invalid("new_password", "新密码至少需要 8 个字符")
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("id")
	err = s.mutate(r, "user.reset_password", "user", id, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, "UPDATE users SET password_hash=?,updated_at=? WHERE id=?", hash, domain.NowUTC(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return revokeSessions(ctx, tx, id)
	})
	if err == nil {
		db.InvalidateUserAuthWithCache(ctx, s.getCache(), id)
	}
	return nil, err
}

func (s *Service) deleteUser(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "user.delete", "user", id, func(tx *db.Tx) error {
		return s.deleteUserTx(ctx, tx, id)
	})
	if err == nil {
		db.InvalidateUserAuthWithCache(ctx, s.getCache(), id)
		db.InvalidateAvatarWithCache(ctx, s.getCache(), id)
	}
	return nil, err
}

func (s *Service) deleteUserTx(ctx context.Context, tx *db.Tx, id string) error {
	var role, status string
	if err := tx.QueryRow(ctx, s.lock("SELECT role,status FROM users WHERE id=?"), id).Scan(&role, &status); err != nil {
		return err
	}
	if role == domain.RoleAdmin && status == "active" {
		if err := protectAdmin(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := purgeNodes(ctx, tx, id, "", false); err != nil {
		return err
	}
	// Session, upload, share, identity and cloud rows have ON DELETE CASCADE in both schemas.
	for _, stmt := range []string{"DELETE FROM oauth_states WHERE user_id=?", "DELETE FROM idempotency_keys WHERE actor_id=?", "DELETE FROM users WHERE id=?"} {
		if _, err := tx.Exec(ctx, stmt, id); err != nil {
			return err
		}
	}
	return nil
}

const (
	maxAdminAvatarBytes    = 4 << 20
	maxAdminAvatarDim      = 4096
	adminAvatarOutputSize  = 256
	adminAvatarJPEGQuality = 86
)

func hasAvatarMagic(raw []byte) bool {
	if len(raw) < 8 {
		return false
	}
	switch {
	case raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF:
		return true
	case bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return true
	case bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a")):
		return true
	default:
		return false
	}
}

// processAvatarJPEG validates a JPEG/PNG/GIF upload and center-crops it to a
// 256×256 JPEG. It stays inside admin so the management API needs no auth helper.
func processAvatarJPEG(raw []byte) ([]byte, *domain.APIError) {
	if len(raw) == 0 {
		return nil, invalid("file", "请上传头像图片")
	}
	if len(raw) > maxAdminAvatarBytes {
		return nil, invalid("file", "头像文件不能超过 4 MiB")
	}
	if !hasAvatarMagic(raw) {
		return nil, invalid("file", "仅支持 JPEG、PNG 或 GIF 格式的头像")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (kind != "jpeg" && kind != "png" && kind != "gif") {
		return nil, invalid("file", "仅支持 JPEG、PNG 或 GIF 格式的头像")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxAdminAvatarDim || cfg.Height > maxAdminAvatarDim {
		return nil, invalid("file", "头像尺寸不能超过 4096×4096 像素")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, invalid("file", "头像图片内容损坏")
	}
	bounds := src.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	originX := bounds.Min.X + (bounds.Dx()-side)/2
	originY := bounds.Min.Y + (bounds.Dy()-side)/2
	dst := image.NewRGBA(image.Rect(0, 0, adminAvatarOutputSize, adminAvatarOutputSize))
	for y := range adminAvatarOutputSize {
		y0 := y * side / adminAvatarOutputSize
		y1 := min(max((y+1)*side/adminAvatarOutputSize, y0+1), side)
		for x := range adminAvatarOutputSize {
			x0 := x * side / adminAvatarOutputSize
			x1 := min(max((x+1)*side/adminAvatarOutputSize, x0+1), side)
			var rSum, gSum, bSum, count uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					rr, gg, bb, aa := src.At(originX+sx, originY+sy).RGBA()
					// Composite transparency over white for the JPEG output.
					rSum += uint64(rr + 65535 - aa)
					gSum += uint64(gg + 65535 - aa)
					bSum += uint64(bb + 65535 - aa)
					count += 257
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(rSum / count), G: uint8(gSum / count), B: uint8(bSum / count), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: adminAvatarJPEGQuality}); err != nil {
		return nil, domain.NewAPIError(500, domain.CodeInternalError, "头像处理失败", true)
	}
	return buf.Bytes(), nil
}

func readAvatarUpload(r *http.Request) ([]byte, *domain.APIError) {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "multipart/form-data") {
		r.Body = http.MaxBytesReader(nil, r.Body, maxAdminAvatarBytes+(128<<10))
		if err := r.ParseMultipartForm(maxAdminAvatarBytes); err != nil {
			return nil, invalid("file", "头像文件不能超过 4 MiB，或表单格式无效")
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, invalid("file", "缺少上传文件字段 file")
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxAdminAvatarBytes+1))
		if err != nil {
			return nil, invalid("file", "读取头像文件失败")
		}
		if int64(len(raw)) > maxAdminAvatarBytes {
			return nil, invalid("file", "头像文件不能超过 4 MiB")
		}
		return raw, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxAdminAvatarBytes+1))
	if err != nil {
		return nil, invalid("file", "读取头像文件失败")
	}
	if int64(len(raw)) > maxAdminAvatarBytes {
		return nil, invalid("file", "头像文件不能超过 4 MiB")
	}
	return raw, nil
}

// loadManagedUsers reads one user with the enriched counters every user
// response carries.
func (s *Service) loadManagedUsers(ctx context.Context, id string) (managedUser, error) {
	u, err := scanUser(s.db.QueryRow(ctx, userQuery+" WHERE u.id=?", id))
	if err != nil {
		return u, err
	}
	items := []managedUser{u}
	if err = enrichUsers(ctx, s.db, items); err != nil {
		return u, err
	}
	return items[0], nil
}

// HandleGetUser serves GET /api/v1/admin/users/{id} with counters and identities.
func (s *Service) HandleGetUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, id := r.Context(), r.PathValue("id")
	u, err := s.loadManagedUsers(ctx, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	detail := managedUserDetail{managedUser: u, Identities: []auth.IdentityDTO{}}
	if err = s.db.QueryRow(ctx, "SELECT COUNT(*) FROM sessions WHERE user_id=? AND revoked_at IS NULL", id).Scan(&detail.ActiveSessionCount); err != nil {
		writeError(w, r, err)
		return
	}
	rows, err := s.db.Query(ctx, `SELECT id,provider_key,issuer,subject,email,email_verified,tenant_id,display_name,created_at,updated_at
 FROM user_identities WHERE user_id=? ORDER BY created_at ASC,id ASC`, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	identities, err := collect(rows, func(sc scanner) (auth.IdentityDTO, error) {
		var d auth.IdentityDTO
		err := sc.Scan(&d.ID, &d.ProviderKey, &d.Issuer, &d.Subject, &d.Email, &d.EmailVerified, &d.TenantID, &d.DisplayName, &d.CreatedAt, &d.UpdatedAt)
		return d, err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	detail.Identities = identities
	httpwrap.WriteJSON(w, r, http.StatusOK, detail)
}

// quotaUsageQuery sums the bytes charged to one user: every file node, trashed
// or not, plus each retained previous version (file_history semantics).
const quotaUsageQuery = `COALESCE((SELECT SUM(size_bytes) FROM nodes WHERE owner_id=? AND kind='file'),0)
 + COALESCE((SELECT SUM(v.size_bytes) FROM node_versions v JOIN nodes n ON n.id=v.node_id
   WHERE n.owner_id=? AND EXISTS(SELECT 1 FROM node_versions newer WHERE newer.node_id=v.node_id AND newer.version_no>v.version_no)),0)`

func (s *Service) HandleCalibrateUserQuota(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	var oldUsed, newUsed int64
	err := s.mutate(r, "user.calibrate_quota", "user", id, func(tx *db.Tx) error {
		ctx := r.Context()
		if err := tx.QueryRow(ctx, s.lock("SELECT quota_used_bytes FROM users WHERE id=?"), id).Scan(&oldUsed); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT "+quotaUsageQuery, id, id).Scan(&newUsed); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE users SET quota_used_bytes=?,updated_at=? WHERE id=?", newUsed, domain.NowUTC(), id)
		return err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]string{
		"user_id": id, "old_used_bytes": domain.FormatBytesString(oldUsed), "new_used_bytes": domain.FormatBytesString(newUsed),
	})
}

func (s *Service) HandleRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	revoked := 0
	err := s.mutate(r, "user.revoke_sessions", "user", id, func(tx *db.Tx) error {
		var exists bool
		if err := tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return sql.ErrNoRows
		}
		res, err := tx.Exec(r.Context(), "UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", domain.NowUTC(), id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		revoked = int(n)
		return err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	db.InvalidateUserAuthWithCache(r.Context(), s.getCache(), id)
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]int{"revoked": revoked})
}

func (s *Service) HandleDisableUserMFA(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	err := s.mutate(r, "user.disable_mfa", "user", id, func(tx *db.Tx) error {
		ctx := r.Context()
		res, err := tx.Exec(ctx, "UPDATE users SET two_fa_enabled=0,updated_at=? WHERE id=?", domain.NowUTC(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.Exec(ctx, "DELETE FROM user_totp WHERE user_id=?", id)
		return err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	db.InvalidateUserAuthWithCache(r.Context(), s.getCache(), id)
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]bool{"two_fa_enabled": false})
}

func (s *Service) HandleUploadUserAvatar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, id := r.Context(), r.PathValue("id")
	raw, apiErr := readAvatarUpload(r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	processed, apiErr := processAvatarJPEG(raw)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	sum := sha256.Sum256(processed)
	etag := hex.EncodeToString(sum[:])
	avatarURL := "/api/v1/avatars/" + id + "?v=" + etag[:12]
	err := s.mutate(r, "user.avatar_update", "user", id, func(tx *db.Tx) error {
		now := domain.NowUTC()
		res, err := tx.Exec(ctx, "UPDATE users SET avatar_url=?,avatar_updated_at=?,updated_at=? WHERE id=?", avatarURL, now, now, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.Exec(ctx, `INSERT INTO user_avatars(user_id,content_type,data,etag,updated_at) VALUES(?,?,?,?,?)
 ON CONFLICT(user_id) DO UPDATE SET content_type=excluded.content_type,data=excluded.data,etag=excluded.etag,updated_at=excluded.updated_at`,
			id, "image/jpeg", processed, etag, now)
		return err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	db.InvalidateAvatarWithCache(ctx, s.getCache(), id)
	u, err := s.loadManagedUsers(ctx, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, u)
}

func (s *Service) HandleDeleteUserAvatar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "user.avatar_delete", "user", id, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, "UPDATE users SET avatar_url='',avatar_updated_at='',updated_at=? WHERE id=?", domain.NowUTC(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.Exec(ctx, "DELETE FROM user_avatars WHERE user_id=?", id)
		return err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	db.InvalidateAvatarWithCache(ctx, s.getCache(), id)
	u, err := s.loadManagedUsers(ctx, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, u)
}

type batchUsersRequest struct {
	UserIDs []string `json:"user_ids"`
	Action  string   `json:"action"`
	GroupID string   `json:"group_id"`
}

const maxBatchUsers = 200

func (s *Service) HandleBatchUsers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req batchUsersRequest
	if apiErr := httpwrap.DecodeJSON(r, &req); apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	switch req.Action {
	case "enable", "disable", "delete", "set_group", "calibrate_quota":
	default:
		httpwrap.WriteError(w, r, invalid("action", "批量操作无效"))
		return
	}
	ids := make([]string, 0, len(req.UserIDs))
	seen := make(map[string]bool, len(req.UserIDs))
	for _, raw := range req.UserIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		httpwrap.WriteError(w, r, invalid("user_ids", "请至少选择一个用户"))
		return
	}
	if len(ids) > maxBatchUsers {
		httpwrap.WriteError(w, r, invalid("user_ids", "单次最多处理 200 个用户"))
		return
	}
	req.GroupID = strings.TrimSpace(req.GroupID)
	if req.Action == "set_group" {
		var exists bool
		if err := s.db.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM groups WHERE id=?)", req.GroupID).Scan(&exists); err != nil {
			writeError(w, r, err)
			return
		}
		if !exists {
			httpwrap.WriteError(w, r, invalid("group_id", "用户组不存在"))
			return
		}
	}
	affected, failed := 0, []string{}
	for _, id := range ids {
		err := s.mutate(r, "user.batch_"+req.Action, "user", id, func(tx *db.Tx) error {
			return s.batchUserTx(r.Context(), tx, id, req)
		})
		if err == nil {
			affected++
			if req.Action != "calibrate_quota" {
				db.InvalidateUserAuthWithCache(r.Context(), s.getCache(), id)
			}
			if req.Action == "delete" {
				db.InvalidateAvatarWithCache(r.Context(), s.getCache(), id)
			}
			continue
		}
		if errors.Is(err, sql.ErrNoRows) {
			failed = append(failed, id)
			continue
		}
		var apiErr *domain.APIError
		if errors.As(err, &apiErr) && !apiErr.Retryable {
			failed = append(failed, id)
			continue
		}
		writeError(w, r, err)
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, map[string]any{"affected": affected, "failed": failed})
}

func (s *Service) batchUserTx(ctx context.Context, tx *db.Tx, id string, req batchUsersRequest) error {
	var role, status string
	if err := tx.QueryRow(ctx, s.lock("SELECT role,status FROM users WHERE id=?"), id).Scan(&role, &status); err != nil {
		return err
	}
	if role == domain.RoleAdmin && status == "active" && req.Action != "enable" {
		if err := protectAdmin(ctx, tx, id); err != nil {
			return err
		}
	}
	now := domain.NowUTC()
	switch req.Action {
	case "enable":
		_, err := tx.Exec(ctx, "UPDATE users SET status='active',updated_at=? WHERE id=?", now, id)
		return err
	case "disable":
		if _, err := tx.Exec(ctx, "UPDATE users SET status='disabled',updated_at=? WHERE id=?", now, id); err != nil {
			return err
		}
		return revokeSessions(ctx, tx, id)
	case "delete":
		return s.deleteUserTx(ctx, tx, id)
	case "set_group":
		_, err := tx.Exec(ctx, "UPDATE users SET group_id=?,updated_at=? WHERE id=?", req.GroupID, now, id)
		return err
	default:
		_, err := tx.Exec(ctx, "UPDATE users SET quota_used_bytes=("+quotaUsageQuery+"),updated_at=? WHERE id=?", id, id, now, id)
		return err
	}
}

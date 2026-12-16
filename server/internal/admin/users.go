package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	LastLoginAt string `json:"last_login_at"`
}

const userQuery = `SELECT u.id,u.email,u.name,u.bio,u.avatar_text,u.avatar_bg,u.group_id,g.name AS group_name,
 u.role,u.status,u.two_fa_enabled,u.quota_limit_bytes,u.quota_used_bytes,u.quota_reserved_bytes,
 u.last_ip,u.created_at,u.updated_at,u.preferences_json,COALESCE((SELECT last_auth_at FROM sessions WHERE user_id=u.id ORDER BY REPLACE(last_auth_at,'Z','') DESC LIMIT 1),'') AS last_login_at
 FROM users u JOIN groups g ON u.group_id=g.id`

func scanUser(sc scanner) (managedUser, error) {
	var u managedUser
	var raw string
	err := sc.Scan(&u.ID, &u.Email, &u.Name, &u.Bio, &u.AvatarText, &u.AvatarBg, &u.GroupID, &u.GroupName,
		&u.Role, &u.Status, &u.TwoFAEnabled, &u.QuotaLimitBytes, &u.QuotaUsedBytes, &u.QuotaReservedBytes,
		&u.LastIP, &u.CreatedAt, &u.UpdatedAt, &raw, &u.LastLoginAt)
	u.Preferences = auth.Preferences(raw)
	return u, err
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
	return paginate(r.Context(), s.db, r, userQuery, f, "created_at", map[string]string{"created_at": "created_at", "last_login_at": "last_login_at", "quota_used_bytes": "quota_used_bytes", "name": "name"}, scanUser)
}

type userChange struct {
	Email   *string         `json:"email"`
	Name    *string         `json:"name"`
	Bio     *string         `json:"bio"`
	Role    *string         `json:"role"`
	Status  *string         `json:"status"`
	GroupID *string         `json:"group_id"`
	Quota   json.RawMessage `json:"quota_limit_bytes"`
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
	return s.saveUser(r, req.userChange, hash)
}

func (s *Service) updateUser(r *http.Request) (any, error) {
	var req userChange
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.Email == nil && req.Name == nil && req.Bio == nil && req.Role == nil && req.Status == nil && req.GroupID == nil && req.Quota == nil {
		return nil, invalid("request", "请选择要更新的字段")
	}
	return s.saveUser(r, req, "")
}

func (s *Service) saveUser(r *http.Request, req userChange, hash string) (any, error) {
	ctx := r.Context()
	id, action := r.PathValue("id"), "user.update"
	creating := hash != ""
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
			if err := tx.QueryRow(ctx, s.lock(`SELECT email,name,bio,role,status,group_id,quota_limit_bytes FROM users WHERE id=?`), id).Scan(&u.Email, &u.Name, &u.Bio, &u.Role, &u.Status, &u.GroupID, &quota); err != nil {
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
			_, err = tx.Exec(ctx, `INSERT INTO users(id,email,name,bio,role,status,group_id,quota_limit_bytes,password_hash,avatar_text,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, u.Email, u.Name, u.Bio, u.Role, u.Status, u.GroupID, quota, hash, strings.ToUpper(string([]rune(u.Name)[0])), now, now)
		} else {
			_, err = tx.Exec(ctx, `UPDATE users SET email=?,name=?,bio=?,role=?,status=?,group_id=?,quota_limit_bytes=?,updated_at=? WHERE id=?`, u.Email, u.Name, u.Bio, u.Role, u.Status, u.GroupID, quota, now, id)
		}
		if isUniqueConstraintError(err) {
			return duplicateEmail()
		}
		if err != nil {
			return err
		}
		if u.Status == "disabled" {
			if err := revokeSessions(ctx, tx, id); err != nil {
				return err
			}
		}
		result, err = scanUser(tx.QueryRow(ctx, userQuery+" WHERE u.id=?", id))
		return err
	})
	return result, err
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
	return nil, s.mutate(r, "user.reset_password", "user", id, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, "UPDATE users SET password_hash=?,updated_at=? WHERE id=?", hash, domain.NowUTC(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return revokeSessions(ctx, tx, id)
	})
}

func (s *Service) deleteUser(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	return nil, s.mutate(r, "user.delete", "user", id, func(tx *db.Tx) error {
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
	})
}

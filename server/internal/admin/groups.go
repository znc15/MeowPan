package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type groupFields struct {
	PolicyIDs           []string       `json:"policy_ids"`
	Weights             map[string]int `json:"balance_weights"`
	Region              string         `json:"balance_region"`
	Migration           bool           `json:"allow_policy_migration"`
	Name                string         `json:"name"`
	DefaultPolicyID     string         `json:"default_policy_id"`
	TrashRetentionDays  int            `json:"trash_retention_days"`
	ShareEnabled        bool           `json:"share_enabled"`
	DriveEnabled        bool           `json:"drive_enabled"`
	WebDAVEnabled       bool           `json:"webdav_enabled"`
	SpeedLimit          int            `json:"speed_limit_kbps"`
	AllowRemoteDownload bool           `json:"allow_remote_download"`
}
type group struct {
	groupFields
	ID                string `json:"id"`
	DefaultPolicyName string `json:"default_policy_name"`
	Quota             int64  `json:"quota_limit_bytes,string"`
	MaxFile           int64  `json:"max_file_size_bytes,string"`
	CreatedAt         string `json:"created_at"`
	MemberCount       int    `json:"member_count"`
}

const groupQuery = `SELECT g.id,g.name,g.default_policy_id,COALESCE(p.name,''),g.quota_limit_bytes,g.max_file_size_bytes,
 g.trash_retention_days,g.share_enabled,g.drive_enabled,g.webdav_enabled,g.speed_limit_kbps,g.allow_remote_download,
 g.created_at,(SELECT COUNT(*) FROM users u WHERE u.group_id=g.id),g.balance_region,g.allow_policy_migration
 FROM groups g LEFT JOIN storage_policies p ON p.id=g.default_policy_id`

func scanGroup(sc scanner) (group, error) {
	var g group
	err := sc.Scan(&g.ID, &g.Name, &g.DefaultPolicyID, &g.DefaultPolicyName, &g.Quota, &g.MaxFile, &g.TrashRetentionDays, &g.ShareEnabled, &g.DriveEnabled, &g.WebDAVEnabled, &g.SpeedLimit, &g.AllowRemoteDownload, &g.CreatedAt, &g.MemberCount, &g.Region, &g.Migration)
	return g, err
}
func (s *Service) listGroups(r *http.Request) (any, error) {
	rows, err := s.db.Query(r.Context(), groupQuery+" ORDER BY g.id")
	if err != nil {
		return nil, err
	}
	groups, err := collect(rows, scanGroup)
	if err != nil {
		return nil, err
	}
	return groups, loadGroupPolicies(r.Context(), s.db, groups, "")
}

func loadGroupPolicies(ctx context.Context, q db.Reader, groups []group, id string) error {
	byID := map[string]*group{}
	for i := range groups {
		g := &groups[i]
		g.PolicyIDs = []string{g.DefaultPolicyID}
		g.Weights = map[string]int{}
		byID[g.ID] = g
	}
	query := "SELECT group_id,policy_id,weight FROM group_policies"
	var args []any
	if id != "" {
		query += " WHERE group_id=?"
		args = append(args, id)
	}
	rows, err := q.Query(ctx, query+" ORDER BY policy_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, pid string
		var weight sql.NullInt64
		if err = rows.Scan(&gid, &pid, &weight); err != nil {
			return err
		}
		if g := byID[gid]; g != nil {
			if pid != g.DefaultPolicyID {
				g.PolicyIDs = append(g.PolicyIDs, pid)
			}
			if weight.Valid {
				g.Weights[pid] = int(weight.Int64)
			}
		}
	}
	return rows.Err()
}

func saveGroupPolicies(ctx context.Context, tx *db.Tx, g *group, ids []string, weights map[string]int, region *string) error {
	current := []group{*g}
	if err := loadGroupPolicies(ctx, tx, current, g.ID); err != nil {
		return err
	}
	*g = current[0]
	if ids == nil && weights == nil && region == nil {
		return nil
	}
	if ids == nil {
		ids = g.PolicyIDs
	}
	if weights == nil {
		weights = g.Weights
	}
	if region != nil {
		g.Region = strings.TrimSpace(*region)
	}
	if len(weights) == 0 {
		g.Region = ""
	}
	if _, err := tx.Exec(ctx, "DELETE FROM group_policies WHERE group_id=?", g.ID); err != nil {
		return err
	}
	seen := map[string]bool{}
	eligible := false
	for _, pid := range ids {
		if seen[pid] {
			return invalid("policy_ids", "存储策略重复")
		}
		seen[pid] = true
		var area string
		var enabled bool
		err := tx.QueryRow(ctx, "SELECT region,enabled FROM storage_policies WHERE id=?", pid).Scan(&area, &enabled)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled && !slices.Contains(g.PolicyIDs, pid)) {
			return invalid("policy_ids", "请选择已启用的存储策略")
		}
		if err != nil {
			return err
		}
		var weight any
		if w, ok := weights[pid]; ok {
			if w < 0 || w > 10000 {
				return invalid("balance_weights", "权重范围为 0 至 10000")
			}
			if enabled && w > 0 && (g.Region == "" || area == g.Region) {
				eligible = true
			}
			weight = w
		} else if pid == g.DefaultPolicyID {
			continue
		}
		if _, err = tx.Exec(ctx, "INSERT INTO group_policies(group_id,policy_id,weight) VALUES(?,?,?)", g.ID, pid, weight); err != nil {
			return err
		}
	}
	if !seen[g.DefaultPolicyID] {
		return invalid("default_policy_id", "默认策略须在可用范围内")
	}
	for pid := range weights {
		if !seen[pid] {
			return invalid("balance_weights", "仅可为组内策略分配权重")
		}
	}
	if len(weights) > 0 && !eligible {
		return invalid("balance_weights", "请在所选区域内设置至少一个正权重")
	}
	if _, err := tx.Exec(ctx, "UPDATE groups SET balance_region=? WHERE id=?", g.Region, g.ID); err != nil {
		return err
	}
	g.PolicyIDs, g.Weights = ids, weights
	return nil
}
func (s *Service) createGroup(r *http.Request) (any, error) { return s.saveGroup(r, true) }
func (s *Service) updateGroup(r *http.Request) (any, error) { return s.saveGroup(r, false) }
func (s *Service) saveGroup(r *http.Request, create bool) (any, error) {
	ctx, id, action := r.Context(), r.PathValue("id"), "group.update"
	if create {
		id = "grp-" + uuid.NewString()
		action = "group.create"
	}
	var req struct {
		Policies  []string        `json:"policy_ids"`
		Weights   map[string]int  `json:"balance_weights"`
		Region    *string         `json:"balance_region"`
		Migration *bool           `json:"allow_policy_migration"`
		Name      *string         `json:"name"`
		Policy    *string         `json:"default_policy_id"`
		Days      *int            `json:"trash_retention_days"`
		Share     *bool           `json:"share_enabled"`
		Drive     *bool           `json:"drive_enabled"`
		WebDAV    *bool           `json:"webdav_enabled"`
		Speed     *int            `json:"speed_limit_kbps"`
		Remote    *bool           `json:"allow_remote_download"`
		Quota     json.RawMessage `json:"quota_limit_bytes"`
		MaxFile   json.RawMessage `json:"max_file_size_bytes"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.Policies == nil && req.Weights == nil && req.Region == nil && req.Migration == nil && req.Name == nil && req.Policy == nil && req.Days == nil && req.Share == nil && req.Drive == nil && req.WebDAV == nil && req.Speed == nil && req.Remote == nil && req.Quota == nil && req.MaxFile == nil {
		return nil, invalid("request", "请提供用户组设置")
	}
	var g group
	err := s.mutate(r, action, "group", id, func(tx *db.Tx) error {
		var err error
		if create {
			st, err := db.Settings(ctx, tx, s.cfg)
			if err != nil {
				return err
			}
			g = group{ID: id, Quota: 50_000_000_000, MaxFile: st.MaxUploadBytes, CreatedAt: domain.NowUTC(), groupFields: groupFields{DefaultPolicyID: st.DefaultPolicyID, TrashRetentionDays: st.TrashRetentionDays, ShareEnabled: true, DriveEnabled: true, WebDAVEnabled: true, AllowRemoteDownload: true}}
		} else {
			g, err = scanGroup(tx.QueryRow(ctx, groupQuery+" WHERE g.id=?", id))
			if err != nil {
				return err
			}
		}
		apply(&g.Name, req.Name)
		apply(&g.DefaultPolicyID, req.Policy)
		apply(&g.TrashRetentionDays, req.Days)
		apply(&g.ShareEnabled, req.Share)
		apply(&g.DriveEnabled, req.Drive)
		apply(&g.WebDAVEnabled, req.WebDAV)
		apply(&g.SpeedLimit, req.Speed)
		apply(&g.AllowRemoteDownload, req.Remote)
		apply(&g.Migration, req.Migration)
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" || utf8.RuneCountInString(g.Name) > 120 {
			return invalid("name", "名称长度应为 1 至 120 个字符")
		}
		if g.TrashRetentionDays < 0 || g.TrashRetentionDays > 36500 {
			return invalid("trash_retention_days", "保留天数应为 0 至 36500")
		}
		if g.SpeedLimit < 0 || g.SpeedLimit > 2147483647 {
			return invalid("speed_limit_kbps", "限速值超出范围")
		}
		g.Quota, err = bytesValue(req.Quota, "quota_limit_bytes", g.Quota)
		if err != nil {
			return err
		}
		g.MaxFile, err = bytesValue(req.MaxFile, "max_file_size_bytes", g.MaxFile)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, "SELECT name FROM storage_policies WHERE id=? AND enabled=1", g.DefaultPolicyID).Scan(&g.DefaultPolicyName)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("default_policy_id", "请选择已启用的存储策略")
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO groups (id,name,default_policy_id,quota_limit_bytes,max_file_size_bytes,trash_retention_days,share_enabled,drive_enabled,webdav_enabled,speed_limit_kbps,allow_remote_download,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,default_policy_id=excluded.default_policy_id,
 quota_limit_bytes=excluded.quota_limit_bytes,max_file_size_bytes=excluded.max_file_size_bytes,
 trash_retention_days=excluded.trash_retention_days,share_enabled=excluded.share_enabled,
 drive_enabled=excluded.drive_enabled,webdav_enabled=excluded.webdav_enabled,
 speed_limit_kbps=excluded.speed_limit_kbps,allow_remote_download=excluded.allow_remote_download`,
			id, g.Name, g.DefaultPolicyID, g.Quota, g.MaxFile, g.TrashRetentionDays, boolInt(g.ShareEnabled), boolInt(g.DriveEnabled), boolInt(g.WebDAVEnabled), g.SpeedLimit, boolInt(g.AllowRemoteDownload), g.CreatedAt)
		if err != nil {
			return err
		}
		if req.Migration != nil {
			if _, err = tx.Exec(ctx, "UPDATE groups SET allow_policy_migration=? WHERE id=?", boolInt(g.Migration), g.ID); err != nil {
				return err
			}
		}
		return saveGroupPolicies(ctx, tx, &g, req.Policies, req.Weights, req.Region)
	})
	return g, err
}
func (s *Service) deleteGroup(r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	return nil, s.mutate(r, "group.delete", "group", id, func(tx *db.Tx) error {
		st, err := db.Settings(ctx, tx, s.cfg)
		if err != nil {
			return err
		}
		if id == "grp-user" || id == "grp-admin" || id == st.DefaultGroupID {
			return conflict("内置组或当前注册默认组需保留")
		}
		g, err := scanGroup(tx.QueryRow(ctx, groupQuery+" WHERE g.id=?", id))
		if err != nil {
			return err
		}
		var referenced bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM membership_plans WHERE group_id=? UNION ALL SELECT 1 FROM user_memberships WHERE base_group_id=? UNION ALL SELECT 1 FROM orders WHERE status='pending' AND group_id=? UNION ALL SELECT 1 FROM billing_grants WHERE group_id=? AND settled=0)`, id, id, id, id).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			return conflict("用户组仍被会员权益或订单引用")
		}
		if g.MemberCount > 0 {
			return conflict("请先将组内成员移至其他用户组")
		}
		_, err = tx.Exec(ctx, "DELETE FROM groups WHERE id=?", id)
		return err
	})
}

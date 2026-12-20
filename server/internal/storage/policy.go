package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Physical objects include retained versions and trash. A reserved upload is
// replaced by its object in one transaction, never charged twice.
const PolicyUsageSQL = `CAST(COALESCE((SELECT SUM(o.size_bytes) FROM objects o WHERE o.policy_id=p.id),0)
 + COALESCE((SELECT SUM(n.size_bytes) FROM nodes n WHERE n.policy_id=p.id AND n.object_id IS NULL AND n.deleted_at IS NULL AND n.kind='file'),0) AS BIGINT)`

const PolicyGrantSQL = ` FROM users u JOIN groups g ON g.id=u.group_id
 JOIN storage_policies p ON (p.id=g.default_policy_id OR EXISTS (
 SELECT 1 FROM group_policies gp WHERE gp.group_id=g.id AND gp.policy_id=p.id))
 WHERE u.id=? AND u.status='active' AND p.enabled=1`

func (r *Registry) ListUserPolicies(ctx context.Context, uid string) ([]domain.StoragePolicyInfo, *domain.APIError) {
	query := "SELECT " + strings.Replace(policySelectColumns, "p.is_default", "CASE WHEN p.id=g.default_policy_id THEN 1 ELSE 0 END", 1) + PolicyGrantSQL +
		" ORDER BY CASE WHEN p.id=g.default_policy_id THEN 0 ELSE 1 END,p.id"
	return r.listPolicies(ctx, query, uid)
}

func NormalizeMimeRule(value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	base, params, err := mime.ParseMediaType(value)
	kind, sub, ok := strings.Cut(base, "/")
	return base, err == nil && ok && len(params) == 0 && base == value && (!strings.Contains(kind, "*") || base == "*/*") && (!strings.Contains(sub, "*") || sub == "*")
}

func matchMime(raw, value string) bool {
	var allowed []string
	if json.Unmarshal([]byte(raw), &allowed) != nil {
		return false
	}
	if len(allowed) == 0 {
		return true
	}
	base, _, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	kind, _, ok := strings.Cut(base, "/")
	if !ok || strings.Contains(base, "*") {
		return false
	}
	for _, rule := range allowed {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "*/*" || rule == base || rule == kind+"/*" {
			return true
		}
	}
	return false
}

type WriteRule struct {
	ID, Region, Default, RegionFilter string
	Weight                            sql.NullInt64
	Limit, Free                       int64
	Allowed                           string
	OptionsJSON                       string
}

func (p WriteRule) Check(value string, size int64) *domain.APIError {
	if size > p.Limit {
		e := domain.NewAPIError(400, domain.CodeInvalidArgument, "超过单文件大小上限", false)
		e.FieldErrors = map[string]string{"total_size_bytes": e.Message}
		return e
	}
	if size > p.Free || p.Free < 0 || size < 0 && p.Free == 0 {
		return domain.NewAPIError(409, domain.CodeQuotaExceeded, "存储策略可用容量不足", false)
	}
	if !matchMime(p.Allowed, value) {
		e := domain.NewAPIError(400, domain.CodeInvalidArgument, "存储策略不接受该文件类型", false)
		e.FieldErrors = map[string]string{"mime_type": e.Message}
		return e
	}
	return nil
}

// ReadWriteRules is shared by scheduling and the final locked capacity check.
// Admin moves may change storage location independently of the owner's grants.
func ReadWriteRules(ctx context.Context, q db.Reader, uid, policy, uploadID string, siteLimit int64, adminMove bool) ([]WriteRule, *domain.APIError) {
	const cols = `SELECT p.id,p.region,g.default_policy_id,g.balance_region,
 (SELECT gp.weight FROM group_policies gp WHERE gp.group_id=g.id AND gp.policy_id=p.id),
 p.max_file_size_bytes,g.max_file_size_bytes,p.allowed_mime_types,p.quota_total_bytes,` + PolicyUsageSQL + `,
 CAST(COALESCE((SELECT SUM(us.total_size_bytes) FROM upload_sessions us WHERE us.status='open' AND us.policy_id=p.id AND us.id<>?),0) AS BIGINT),p.options_json`
	query := cols + PolicyGrantSQL
	if adminMove {
		query = cols + ` FROM users u JOIN groups g ON g.id=u.group_id CROSS JOIN storage_policies p WHERE u.id=? AND u.status='active' AND p.enabled=1`
	}
	args := []any{uploadID, uid}
	if policy != "" {
		query += " AND p.id=?"
		args = append(args, policy)
	}
	rows, err := q.Query(ctx, query+" ORDER BY p.id", args...)
	fail := domain.NewAPIError(500, domain.CodeInternalError, "读取存储限制失败", true)
	if err != nil {
		return nil, fail
	}
	defer rows.Close()
	var list []WriteRule
	for rows.Next() {
		var r WriteRule
		var group, total, used, reserved int64
		if err = rows.Scan(&r.ID, &r.Region, &r.Default, &r.RegionFilter, &r.Weight, &r.Limit, &group, &r.Allowed, &total, &used, &reserved, &r.OptionsJSON); err != nil {
			return nil, fail
		}
		if r.Limit <= 0 || r.Limit > siteLimit {
			r.Limit = siteLimit
		}
		if group > 0 && !adminMove {
			r.Limit = min(r.Limit, group)
		}
		r.Free = total - used - reserved
		list = append(list, r)
	}
	if rows.Err() != nil {
		return nil, fail
	}
	if len(list) == 0 {
		return nil, domain.NewAPIError(403, domain.CodePermissionDenied, "没有可用的存储策略权限", false)
	}
	return list, nil
}

func (r *Registry) checkProbeAccess(ctx context.Context, p *domain.Principal, id string) *domain.APIError {
	if p == nil || p.Role == domain.RoleAdmin {
		return nil
	}
	var allowed string
	err := r.database.QueryRow(ctx, "SELECT p.id"+PolicyGrantSQL+" AND p.id=?", p.UserID, id).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewAPIError(403, domain.CodePermissionDenied, "无权检测该存储策略", false)
	}
	if err != nil {
		return domain.NewAPIError(500, domain.CodeInternalError, "读取策略权限失败", true)
	}
	return nil
}

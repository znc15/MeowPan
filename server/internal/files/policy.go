package files

import (
	"context"
	"database/sql"
	"math/rand/v2"
	"net/http"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

func (s *Service) registerPolicyRoutes(mux *http.ServeMux) {
	secure := func(status int, f func(*http.Request) (any, error)) http.Handler {
		return s.authSvc.RequireAuth(s.authSvc.RequireCSRF(httpwrap.Endpoint(status, f)))
	}
	mux.Handle("GET /api/v1/files/{id}/policy", secure(200, s.policyHint))
	mux.Handle("PUT /api/v1/files/{id}/policy", secure(200, s.changeFolderPolicy))
	mux.Handle("GET /api/v1/policy-batches", secure(200, s.policyBatches))
	mux.Handle("POST /api/v1/policy-batches", secure(201, s.previewPolicyBatch))
	mux.Handle("GET /api/v1/policy-batches/{id}", secure(200, s.policyBatch))
	mux.Handle("POST /api/v1/policy-batches/{id}/run", secure(202, s.runPolicyBatch))
	if runner, ok := s.jobs.(interface {
		RegisterHandler(string, func(context.Context, map[string]any) error)
	}); ok {
		runner.RegisterHandler("policy_batch", s.executePolicyBatch)
	}
}

func policyDenied() *domain.APIError {
	return statusErr(403, domain.CodePermissionDenied, "无权使用该存储策略", false)
}

func (s *Service) folderPolicyID(ctx context.Context, q db.Reader, uid, requested string) (string, *domain.APIError) {
	requested = strings.TrimSpace(requested)
	query := "SELECT p.id" + storage.PolicyGrantSQL
	args := []any{uid}
	if requested != "" {
		query += " AND p.id=?"
		args = append(args, requested)
	} else {
		query += " AND p.id=g.default_policy_id"
	}
	var id string
	err := q.QueryRow(ctx, query, args...).Scan(&id)
	if err == sql.ErrNoRows {
		return "", policyDenied()
	}
	if err != nil {
		return "", errStorageUnavailable("读取存储策略失败")
	}
	return id, nil
}

func (s *Service) setFolderPolicyTx(ctx context.Context, tx *db.Tx, nodeID, policyID string) error {
	var uid string
	if err := tx.QueryRow(ctx, "SELECT owner_id FROM nodes WHERE id=? AND kind='folder' AND locked=0 AND deleted_at IS NULL", nodeID).Scan(&uid); err != nil {
		return err
	}
	policyID = strings.TrimSpace(policyID)
	if policyID == "" {
		_, err := tx.Exec(ctx, "DELETE FROM folder_policies WHERE node_id=?", nodeID)
		return err
	}
	if _, ae := s.folderPolicyID(ctx, tx, uid, policyID); ae != nil {
		return ae
	}
	_, err := tx.Exec(ctx, `INSERT INTO folder_policies(node_id,policy_id) VALUES(?,?)
 ON CONFLICT(node_id) DO UPDATE SET policy_id=excluded.policy_id`, nodeID, policyID)
	return err
}

type policyPreference struct{ Node, Policy, Name string }

func (s *Service) preferences(ctx context.Context, uid, parent string) ([]policyPreference, *domain.APIError) {
	if parent == "root" || parent == "" {
		return nil, nil
	}
	rows, err := s.database.Query(ctx, `WITH RECURSIVE ancestors(id,parent_id,display_name,depth) AS (
 SELECT id,parent_id,display_name,0 FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL
 UNION ALL SELECT n.id,n.parent_id,n.display_name,a.depth+1 FROM ancestors a JOIN nodes n ON n.id=a.parent_id
 WHERE n.owner_id=? AND n.deleted_at IS NULL AND n.kind='folder')
 SELECT a.id,f.policy_id,a.display_name FROM ancestors a JOIN folder_policies f ON f.node_id=a.id ORDER BY depth`, parent, uid, uid)
	fail := errStorageUnavailable("读取目录首选策略失败")
	if err != nil {
		return nil, fail
	}
	defer rows.Close()
	var list []policyPreference
	for rows.Next() {
		var p policyPreference
		if rows.Scan(&p.Node, &p.Policy, &p.Name) != nil {
			return nil, fail
		}
		list = append(list, p)
	}
	if rows.Err() != nil {
		return nil, fail
	}
	return list, nil
}

func (s *Service) writeRules(ctx context.Context, q db.Reader, uid, id, upload string, adminMove bool) ([]storage.WriteRule, *domain.APIError) {
	st, err := db.Settings(ctx, q, s.cfg)
	if err != nil {
		return nil, errStorageUnavailable("读取站点限制失败")
	}
	return storage.ReadWriteRules(ctx, q, uid, id, upload, st.MaxUploadBytes, adminMove)
}

func (s *Service) checkWritePolicyTx(ctx context.Context, tx *db.Tx, uid, policy, mime string, size int64, uploadID string) *domain.APIError {
	return s.checkTargetTx(ctx, tx, uid, policy, mime, size, uploadID, false)
}

func (s *Service) checkTargetTx(ctx context.Context, tx *db.Tx, uid, policy, mime string, size int64, uploadID string, adminMove bool) *domain.APIError {
	var locked string
	err := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM storage_policies WHERE id=? AND enabled=1"), policy).Scan(&locked)
	if err == sql.ErrNoRows {
		return policyDenied()
	}
	if err != nil {
		return errStorageUnavailable("锁定存储策略失败")
	}
	rules, ae := s.writeRules(ctx, tx, uid, policy, uploadID, adminMove)
	if ae != nil {
		return ae
	}
	return rules[0].Check(mime, size)
}

func weightedIndex(candidates []*storage.WriteRule) int {
	var sum int64
	for _, p := range candidates {
		sum += p.Weight.Int64
	}
	draw := rand.Int64N(sum)
	for i, p := range candidates {
		draw -= p.Weight.Int64
		if draw < 0 {
			return i
		}
	}
	panic("empty weight interval")
}

func (s *Service) invalidateProbe(ctx context.Context, id string) {
	if reg, ok := s.storageReg.(*storage.Registry); ok && ctx.Err() == nil {
		reg.InvalidateProbe(id)
	}
}

func (s *Service) writeHealthy(ctx context.Context, id string) bool {
	probe := s.storageReg.ProbePolicy
	if reg, ok := s.storageReg.(*storage.Registry); ok {
		probe = reg.ProbeWritePolicy
	}
	result, ae := probe(ctx, id)
	return ae == nil && result != nil && result.Healthy
}

func (s *Service) selectWriteRule(ctx context.Context, uid, parent, requested, mime string, size int64, tried map[string]bool) (storage.WriteRule, string, *domain.APIError) {
	var none storage.WriteRule
	requested = strings.TrimSpace(requested)
	if requested != "" {
		rules, ae := s.writeRules(ctx, s.database, uid, requested, "", false)
		if ae != nil {
			return none, "", ae
		}
		return rules[0], "manual", rules[0].Check(mime, size)
	}
	routes, ae := s.writeRoutes(ctx, uid, parent)
	if ae != nil {
		return none, "", ae
	}
	rule, reason, ae := s.selectRoute(ctx, uid, routes, mime, size, tried)
	if rule == nil {
		return none, reason, ae
	}
	return *rule, reason, ae
}

// A batch shares one routing snapshot. Its files draw from the same remaining
// capacity, but may need different policies for their size or MIME type.
type writeRoutes struct {
	rules     []storage.WriteRule
	preferred []*storage.WriteRule
	balanced  sql.NullBool
	health    map[string]bool
}

func (s *Service) writeRoutes(ctx context.Context, uid, parent string) (*writeRoutes, *domain.APIError) {
	rules, ae := s.writeRules(ctx, s.database, uid, "", "", false)
	if ae != nil {
		return nil, ae
	}
	prefs, ae := s.preferences(ctx, uid, parent)
	if ae != nil {
		return nil, ae
	}
	routes := &writeRoutes{rules: rules, health: make(map[string]bool)}
	for _, pref := range prefs {
		for i := range rules {
			if rules[i].ID == pref.Policy {
				routes.preferred = append(routes.preferred, &rules[i])
				break
			}
		}
	}
	return routes, nil
}

func (s *Service) selectRoute(ctx context.Context, uid string, routes *writeRoutes, mime string, size int64, tried map[string]bool) (*storage.WriteRule, string, *domain.APIError) {
	healthy := func(id string) bool {
		if v, ok := routes.health[id]; ok {
			return v
		}
		v := s.writeHealthy(ctx, id)
		routes.health[id] = v
		return v
	}
	for _, rule := range routes.preferred {
		if !tried[rule.ID] && rule.Check(mime, size) == nil {
			tried[rule.ID] = true
			if healthy(rule.ID) {
				return rule, "folder", nil
			}
		}
	}
	if !routes.balanced.Valid {
		if err := s.database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM group_policies gp JOIN users u ON u.group_id=gp.group_id WHERE u.id=? AND gp.weight IS NOT NULL)`, uid).Scan(&routes.balanced); err != nil {
			return nil, "", errStorageUnavailable("读取分配权重失败")
		}
	}
	var choices []*storage.WriteRule
	var rejection *domain.APIError
	for i := range routes.rules {
		rule := &routes.rules[i]
		if tried[rule.ID] {
			continue
		}
		if !routes.balanced.Bool && rule.ID == rule.Default {
			return rule, "default", rule.Check(mime, size)
		}
		if rule.Weight.Int64 <= 0 || rule.RegionFilter != "" && rule.Region != rule.RegionFilter {
			continue
		}
		if e := rule.Check(mime, size); e != nil {
			rejection = e
			continue
		}
		choices = append(choices, rule)
	}
	if len(choices) == 0 && rejection != nil {
		return nil, "", rejection
	}
	for len(choices) > 0 {
		i := weightedIndex(choices)
		p := choices[i]
		tried[p.ID] = true
		if healthy(p.ID) {
			return p, "weighted", nil
		}
		choices = append(choices[:i], choices[i+1:]...)
	}
	return nil, "", errStorageUnavailable("没有符合条件的可用存储")
}

func (s *Service) resolveWritePolicy(ctx context.Context, uid, parent, requested, mime string, size int64) (string, domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	p, reason, ae := s.selectWriteRule(ctx, uid, parent, requested, mime, size, make(map[string]bool))
	if ae != nil {
		return "", nil, nil, ae
	}
	driver, info, ae := s.storageReg.DriverForPolicy(ctx, p.ID)
	if ae != nil {
		return "", nil, nil, ae
	}
	if info == nil {
		info = &domain.StoragePolicyInfo{ID: p.ID}
	}
	info.MaxFileSizeBytes = domain.FormatBytesString(min(p.Limit, p.Free))
	s.recordRoute(ctx, uid, parent, p.ID, reason)
	return p.ID, driver, info, nil
}

func (s *Service) recordRoute(ctx context.Context, uid, parent, policy, reason string) {
	s.database.RecordAudit(ctx, domain.AuditEventDTO{Action: "policy.route", ActorID: uid, TargetType: "storage_policy", TargetID: policy, RequestID: httpwrap.RequestID(ctx), Details: map[string]any{"parent_id": parent, "reason": reason}})
}

type policyHint struct {
	Policy    string `json:"policy_id"`
	Effective string `json:"effective_policy_id"`
	Source    string `json:"source"`
	Folder    string `json:"folder_name"`
	CanMove   bool   `json:"can_migrate"`
}

func (s *Service) policyHint(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	id := r.PathValue("id")
	h := policyHint{Source: "default"}
	if err := s.database.QueryRow(ctx, "SELECT g.allow_policy_migration FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=? AND u.status='active'", uid).Scan(&h.CanMove); err != nil {
		return nil, err
	}
	if id != "root" {
		n, _, ae := s.loadOwnedNode(ctx, uid, id, false)
		if ae != nil {
			return nil, ae
		}
		if n.Kind != "folder" {
			h.Source = "file"
			h.Effective = n.PolicyID
			h.CanMove = h.CanMove && !n.Locked
			return h, nil
		}
	}
	rules, ae := s.writeRules(ctx, s.database, uid, "", "", false)
	if ae != nil {
		return nil, ae
	}
	prefs, ae := s.preferences(ctx, uid, id)
	if ae != nil {
		return nil, ae
	}
	for _, pref := range prefs {
		for _, p := range rules {
			if p.ID != pref.Policy || p.Free <= 0 {
				continue
			}
			h.Effective, h.Folder, h.Source = p.ID, pref.Name, "ancestor"
			if pref.Node == id {
				h.Source = "folder"
				h.Policy = p.ID
			}
			return h, nil
		}
	}
	for _, p := range rules {
		if p.Weight.Valid {
			h.Source = "weighted"
			return h, nil
		}
	}
	h.Effective = rules[0].Default
	return h, nil
}

func (s *Service) changeFolderPolicy(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	var req struct {
		Policy *string `json:"policy_id"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Policy == nil {
		return nil, errInvalid("请选择首选策略或继承上级")
	}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		var check string
		if e := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND locked=0 AND deleted_at IS NULL"), id, p.UserID).Scan(&check); e != nil {
			return e
		}
		if ae := CheckDAVLock(ctx, tx, p.UserID, id, false); ae != nil {
			return ae
		}
		if e := s.setFolderPolicyTx(ctx, tx, id, *req.Policy); e != nil {
			return e
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Action: "folder.policy", ActorID: p.UserID, TargetType: "node", TargetID: id, Details: map[string]any{"policy_id": *req.Policy}})
	})
	if err != nil {
		return nil, err
	}
	return s.policyHint(r)
}

package shares

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type ruleDTO struct {
	NodeID  string   `json:"node_id"`
	Subject string   `json:"subject_type"`
	ID      string   `json:"subject_id"`
	Allow   []string `json:"allow"`
	Deny    []string `json:"deny"`
	Pinned  bool     `json:"pinned"`
}

type ruleView struct {
	ruleDTO
	Name  string `json:"node_name"`
	Label string `json:"subject_name"`
	Kind  string `json:"node_kind"`
}

func (s *Service) managed(r *http.Request) (*shareRow, *domain.APIError) {
	p := domain.PrincipalFromContext(r.Context())
	sh, err := scanShare(s.database.QueryRow(r.Context(), "SELECT "+shareSelectColumns+" FROM shares WHERE id=?", r.PathValue("id")))
	if err != nil {
		return nil, asError(err)
	}
	if sh.OwnerID != p.UserID && p.Role != domain.RoleAdmin {
		return nil, errNotFound()
	}
	if sh.UploadOnly {
		return nil, errForbidden("收集链接仅用于提交文件")
	}
	if sh.Collection != "" {
		return nil, errForbidden("请在合集内容中管理预览和下载")
	}
	return sh, nil
}

func (s *Service) getAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sh, ae := s.managed(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sh.SourceID != "" {
		httpwrap.WriteJSON(w, r, 200, map[string]any{"derived": true})
		return
	}
	rows, e := s.database.Query(ctx, `SELECT a.node_id,n.display_name,a.subject_type,a.subject_id,
 COALESCE(u.name,g.name,''),a.allow_mask,a.deny_mask,a.pinned,n.kind
 FROM share_acl a JOIN nodes n ON n.id=a.node_id
 LEFT JOIN users u ON a.subject_type='user' AND u.id=a.subject_id
 LEFT JOIN groups g ON a.subject_type='group' AND g.id=a.subject_id
 WHERE a.share_id=? ORDER BY a.node_id,a.subject_type,a.subject_id`, sh.ID)
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	defer rows.Close()
	rules := []ruleView{}
	for rows.Next() {
		var rule ruleView
		var allow, deny mask
		if e = rows.Scan(&rule.NodeID, &rule.Name, &rule.Subject, &rule.ID, &rule.Label, &allow, &deny, &rule.Pinned, &rule.Kind); e != nil {
			httpwrap.WriteError(w, r, asError(e))
			return
		}
		rule.Allow = allow.names()
		rule.Deny = deny.names()
		rules = append(rules, rule)
	}
	if e = rows.Err(); e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	groups, e := db.Project(ctx, s.database, "SELECT id,name FROM groups ORDER BY name")
	if e != nil {
		httpwrap.WriteError(w, r, asError(e))
		return
	}
	httpwrap.WriteJSON(w, r, 200, map[string]any{"derived": false, "auth_version": sh.AuthVersion, "public_read": sh.PublicRead,
		"price_cents": sh.Price, "rules": rules, "groups": groups, "can_pin": domain.PrincipalFromContext(ctx).Role == domain.RoleAdmin})
}

func (s *Service) targets(w http.ResponseWriter, r *http.Request) {
	sh, ae := s.managed(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sh.SourceID != "" {
		httpwrap.WriteError(w, r, errForbidden("再分享仅可访问原授权内容"))
		return
	}
	ctx := r.Context()
	parent := r.URL.Query().Get("parent_id")
	if _, err := inherit(ctx, s.database, sh.OwnerID, sh.NodeID, parent, nil, grant{}); err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	items, err := db.Project(ctx, s.database, `SELECT id,display_name,kind FROM nodes WHERE owner_id=? AND parent_id=? AND deleted_at IS NULL
 ORDER BY kind DESC,LOWER(display_name),id`, sh.OwnerID, parent)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	httpwrap.WriteJSON(w, r, 200, items)
}

func parseActions(names []string) (mask, error) {
	var m mask
	for _, name := range names {
		i := slices.Index(actionNames, name)
		if i < 0 {
			return 0, errInvalid("权限项无效")
		}
		m |= 1 << i
	}
	return m, nil
}

func flag(v bool) int {
	if v {
		return 1
	}
	return 0
}

func saveRule(ctx context.Context, tx *db.Tx, sh *shareRow, r ruleDTO) error {
	allow, err := parseActions(r.Allow)
	if err != nil {
		return err
	}
	deny, err := parseActions(r.Deny)
	if err != nil {
		return err
	}
	if allow&deny != 0 || allow|deny == 0 {
		return errInvalid("请为同一权限选择允许或拒绝")
	}
	if r.Pinned && (r.Subject != "group" || allow == 0) {
		return errForbidden("仅管理员可将用户组授权设为默认分享")
	}
	if _, err := inherit(ctx, tx, sh.OwnerID, sh.NodeID, r.NodeID, nil, grant{}); err != nil {
		return err
	}
	r.ID = strings.TrimSpace(r.ID)
	switch r.Subject {
	case "user":
		if strings.Contains(r.ID, "@") {
			err = tx.QueryRow(ctx, "SELECT id FROM users WHERE LOWER(email)=LOWER(?) AND status='active'", r.ID).Scan(&r.ID)
		} else {
			err = tx.QueryRow(ctx, "SELECT id FROM users WHERE id=? AND status='active'", r.ID).Scan(&r.ID)
		}
	case "group":
		err = tx.QueryRow(ctx, "SELECT id FROM groups WHERE id=?", r.ID).Scan(&r.ID)
	case "anonymous":
		if r.ID != "" || allow.has(share) {
			return errInvalid("匿名授权无效")
		}
	default:
		return errInvalid("授权对象无效")
	}
	if err == sql.ErrNoRows {
		return errInvalid("用户或用户组不存在")
	}
	if err != nil {
		return err
	}
	res, err := tx.Exec(ctx, `INSERT INTO share_acl(share_id,node_id,subject_type,subject_id,allow_mask,deny_mask,pinned)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, sh.ID, r.NodeID, r.Subject, r.ID, allow, deny, flag(r.Pinned))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errInvalid("同一项目的授权对象重复")
	}
	return nil
}

func (s *Service) setAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sh, ae := s.managed(r)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sh.SourceID != "" || !sh.active() {
		httpwrap.WriteError(w, r, errForbidden("该链接无法编辑权限"))
		return
	}
	var req struct {
		Version int       `json:"auth_version"`
		Public  *bool     `json:"public_read"`
		Price   *int64    `json:"price_cents"`
		Rules   []ruleDTO `json:"rules"`
	}
	if ae = httpwrap.DecodeJSON(r, &req); ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if req.Version < 1 || req.Public == nil || req.Price == nil || *req.Price < 0 || *req.Price > 100000000 || req.Rules == nil || len(req.Rules) > 500 {
		httpwrap.WriteError(w, r, errInvalid("请检查公开范围、价格和授权列表"))
		return
	}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		if e := db.Changed(tx.Exec(ctx, `UPDATE shares SET public_read=?,auth_version=auth_version+1,updated_at=?
  WHERE id=? AND auth_version=? AND revoked_at IS NULL`, flag(*req.Public), nowString(), sh.ID, req.Version)); e != nil {
			return e
		}
		if domain.PrincipalFromContext(ctx).Role != domain.RoleAdmin {
			for _, rule := range req.Rules {
				if !rule.Pinned {
					continue
				}
				var pinned bool
				if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM share_acl WHERE share_id=? AND subject_type='group' AND subject_id=? AND node_id=? AND pinned=1)`, sh.ID, rule.ID, rule.NodeID).Scan(&pinned); e != nil {
					return e
				}
				if !pinned {
					return errForbidden("仅管理员可设置组内默认分享")
				}
			}
		}
		if _, e := tx.Exec(ctx, "DELETE FROM share_acl WHERE share_id=?", sh.ID); e != nil {
			return e
		}
		for _, rule := range req.Rules {
			if e := saveRule(ctx, tx, sh, rule); e != nil {
				return e
			}
		}
		now := nowString()
		if _, e := tx.Exec(ctx, "UPDATE shares SET revoked_at=?,updated_at=?,auth_version=auth_version+1 WHERE source_share_id=? AND revoked_at IS NULL", now, now, sh.ID); e != nil {
			return e
		}
		if *req.Price == 0 {
			_, err := tx.Exec(ctx, "DELETE FROM share_prices WHERE share_id=?", sh.ID)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO share_prices(share_id,price_cents) VALUES(?,?)
  ON CONFLICT(share_id) DO UPDATE SET price_cents=excluded.price_cents`, sh.ID, *req.Price)
		return err
	})
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	s.recordAudit(r, domain.PrincipalFromContext(ctx), "share.access", sh.ID, map[string]any{"rules": len(req.Rules), "price_cents": *req.Price, "public_read": *req.Public})
	httpwrap.WriteNoContent(w, r)
}

// Group shortcuts are projected on first read so new members see existing
// defaults immediately, and group changes never leave stale personal links.
func (s *Service) incoming(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	_, group, _, err := sharingUser(ctx, s.database, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	rows, err := s.database.Query(ctx, `SELECT a.share_id,a.node_id,MAX(a.pinned) AS pinned
 FROM share_acl a JOIN shares s ON s.id=a.share_id
 WHERE s.owner_id<>? AND s.revoked_at IS NULL AND a.allow_mask<>0 AND a.pinned>=? AND
 ((a.subject_type='group' AND a.subject_id=?) OR (a.subject_type='user' AND a.subject_id=?))
 GROUP BY a.share_id,a.node_id ORDER BY pinned DESC,a.share_id,a.node_id`, p.UserID, flag(r.URL.Query().Get("defaults") == "true"), group, p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	defer rows.Close()
	type shortcut struct {
		id, node string
		pinned   bool
	}
	var refs []shortcut
	for rows.Next() {
		var v shortcut
		if err = rows.Scan(&v.id, &v.node, &v.pinned); err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		refs = append(refs, v)
	}
	if err = rows.Err(); err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	out := []map[string]any{}
	opened := map[string]*publicShareContext{}
	for _, v := range refs {
		sc, exists := opened[v.id]
		var ae *domain.APIError
		if !exists {
			sh, e := scanShare(s.database.QueryRow(ctx, "SELECT "+shareSelectColumns+" FROM shares WHERE id=?", v.id))
			if e != nil {
				httpwrap.WriteError(w, r, asError(e))
				return
			}
			sc, ae = openShare(ctx, s.database, sh, st)
			if ae != nil && ae.HTTPStatus >= 500 {
				httpwrap.WriteError(w, r, ae)
				return
			}
			opened[v.id] = sc
		}
		if sc == nil {
			continue
		}
		item, ae := sc.resolve(ctx, s.database, v.node)
		if ae != nil && ae.HTTPStatus >= 500 {
			httpwrap.WriteError(w, r, ae)
			return
		}
		if ae != nil || !item.visible() {
			continue
		}
		token, e := s.decryptShareToken(sc.Share.TokenEnc)
		if e != nil {
			httpwrap.WriteError(w, r, asError(e))
			return
		}
		out = append(out, map[string]any{"share_id": v.id, "token": token, "node_id": v.node, "node_name": item.node.DisplayName,
			"node_kind": item.node.Kind, "owner_name": sc.OwnerName, "pinned": v.pinned, "expires_at": sc.Share.ExpiresAt,
			"has_password": sc.Share.HasPassword, "price_cents": sc.Share.Price, "actions": item.rights().names()})
	}
	httpwrap.WriteJSON(w, r, 200, out)
}

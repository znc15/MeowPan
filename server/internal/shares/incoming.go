package shares

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type incomingItem struct {
	ShareID     string   `json:"share_id"`
	Token       string   `json:"token"`
	NodeID      string   `json:"node_id"`
	NodeName    string   `json:"node_name"`
	NodeKind    string   `json:"node_kind"`
	OwnerName   string   `json:"owner_name"`
	Pinned      bool     `json:"pinned"`
	ExpiresAt   *string  `json:"expires_at"`
	HasPassword bool     `json:"has_password"`
	Price       int64    `json:"price_cents"`
	Actions     []string `json:"actions"`

	tokenEnc string
	rights   mask
}

type incomingPage struct {
	httpwrap.ListPage
	Items []incomingItem `json:"items"`
}

func (s *Service) incoming(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	var result incomingPage
	if params.Has("page") || params.Has("limit") || params.Has("q") || params.Has("kind") {
		page, ae := httpwrap.ParseListPage(r)
		if ae != nil {
			httpwrap.WriteError(w, r, ae)
			return
		}
		result.ListPage = page
	}
	kind := params.Get("kind")
	if kind != "" && kind != "file" && kind != "folder" {
		httpwrap.WriteError(w, r, errInvalid("无效的项目类型"))
		return
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	if err := s.listIncoming(r.Context(), uid, kind, strings.TrimSpace(params.Get("q")), params.Get("defaults") == "true", &result); err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	if result.Limit == 0 {
		httpwrap.WriteJSON(w, r, 200, result.Items)
		return
	}
	result.SetTotal(result.Total)
	httpwrap.WriteJSON(w, r, 200, result)
}

// Only direct shares accept ACLs. Group defaults are evaluated for the current
// member, not copied into a personal list when the rule is created.
const incomingScope = ` FROM share_acl a JOIN shares s ON s.id=a.share_id
 WHERE ((a.subject_type='group' AND a.subject_id=?) OR (a.subject_type='user' AND a.subject_id=?))
 AND a.allow_mask<>0 AND a.pinned>=? AND s.owner_id<>? AND s.revoked_at IS NULL
 AND s.source_share_id IS NULL AND s.collection_name='' AND s.upload_only=0`

// Offline owners may have changed groups. Only users with a due grant need
// the membership transaction, even if they own many of the matching links.
func (s *Service) refreshIncomingOwners(ctx context.Context, args []any) error {
	owners, err := db.Project(ctx, s.database, `SELECT o.owner_id FROM (
 SELECT DISTINCT s.owner_id`+incomingScope+`) o
 WHERE EXISTS (SELECT 1 FROM billing_grants b WHERE b.user_id=o.owner_id AND b.settled=0 AND b.expires_at<=?)`, append(args, domain.NowUTC())...)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if err := s.database.ExpireBenefits(ctx, owner["owner_id"].(string)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) incomingRows(ctx context.Context, uid, group, kind string, defaults bool) (*sql.Rows, error) {
	args := []any{group, uid, flag(defaults), uid}
	if err := s.refreshIncomingOwners(ctx, args); err != nil {
		return nil, err
	}
	where := "n.deleted_at IS NULL AND u.status='active' AND g.share_enabled=1"
	if kind != "" {
		where += " AND n.kind=?"
		args = append(args, kind)
	}
	// Filter the shortcut, never its ancestors. A deny-only rule still
	// participates even when listing only pinned items of one kind.
	query := `WITH RECURSIVE shortcuts AS (
 SELECT a.share_id,a.node_id,MAX(a.pinned) AS pinned,s.owner_id,s.node_id AS root_id` + incomingScope + `
 GROUP BY a.share_id,a.node_id,s.owner_id,s.node_id
 ), paths(share_id,node_id,pinned,owner_id,root_id,id,parent_id) AS (
 SELECT c.share_id,c.node_id,c.pinned,c.owner_id,c.root_id,n.id,n.parent_id
 FROM shortcuts c JOIN nodes n ON n.id=c.node_id AND n.owner_id=c.owner_id
 JOIN users u ON u.id=c.owner_id JOIN groups g ON g.id=u.group_id WHERE ` + where + `
 UNION ALL
 SELECT p.share_id,p.node_id,p.pinned,p.owner_id,p.root_id,n.id,n.parent_id
 FROM paths p JOIN nodes n ON n.id=p.parent_id AND n.owner_id=p.owner_id
 WHERE p.id<>p.root_id AND n.deleted_at IS NULL
 )
 SELECT p.share_id,p.node_id,p.pinned,p.id=p.root_id,COALESCE(a.allow_mask,0),COALESCE(a.deny_mask,0),
 n.display_name,n.kind,n.locked,u.name,s.expires_at,s.has_password,s.public_read,s.allow_preview,s.allow_download,
 COALESCE(price.price_cents,0),s.token_enc
 FROM paths p JOIN shares s ON s.id=p.share_id JOIN nodes n ON n.id=p.node_id JOIN users u ON u.id=p.owner_id
 LEFT JOIN share_prices price ON price.share_id=p.share_id
 LEFT JOIN share_acl a ON a.share_id=p.share_id AND a.node_id=p.id AND
 ((a.subject_type='group' AND a.subject_id=?) OR (a.subject_type='user' AND a.subject_id=?))
 WHERE p.id=p.root_id OR a.share_id IS NOT NULL
 ORDER BY p.pinned DESC,p.share_id,p.node_id`
	return s.database.Query(ctx, query, append(args, group, uid)...)
}

type incomingCandidate struct {
	incomingItem
	grant             grant
	locked, foundRoot bool
}

func (p *incomingPage) add(v *incomingCandidate, term string) {
	sh := shareRow{ExpiresAt: v.ExpiresAt}
	item := resource{node: &domain.NodeDTO{Kind: v.NodeKind, Locked: v.locked}, grant: v.grant}
	if !v.foundRoot || !sh.active() || !item.visible() {
		return
	}
	// PostgreSQL LOWER depends on the database locale. Fold both names
	// like the query so literal substring matches agree across drivers.
	if term != "" && !strings.Contains(strings.ToLower(v.NodeName), term) && !strings.Contains(strings.ToLower(v.OwnerName), term) {
		return
	}
	p.Total++
	// Until the requested page starts, retain the last non-empty page
	// for SetTotal's out-of-range clamping.
	if p.Limit > 0 {
		if (p.Total-1)/p.Limit >= p.Page {
			return
		}
		if len(p.Items) == p.Limit {
			p.Items = p.Items[:0]
		}
	}
	v.rights = item.rights()
	p.Items = append(p.Items, v.incomingItem)
}

func (s *Service) listIncoming(ctx context.Context, uid, kind, term string, defaults bool, result *incomingPage) error {
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return err
	}
	_, group, canShare, err := sharingUser(ctx, s.database, uid)
	if err != nil {
		return err
	}
	result.Items = make([]incomingItem, 0, result.Limit)
	if !st.PublicShareEnabled {
		return nil
	}
	rows, err := s.incomingRows(ctx, uid, group, kind, defaults)
	if err != nil {
		return err
	}
	defer rows.Close()
	term = strings.ToLower(term)
	var current incomingCandidate
	var v incomingItem
	var root, locked, public, preview, allowDownload bool
	var rule grant
	for rows.Next() {
		if err := rows.Scan(&v.ShareID, &v.NodeID, &v.Pinned, &root, &rule.allow, &rule.deny,
			&v.NodeName, &v.NodeKind, &locked, &v.OwnerName, &v.ExpiresAt, &v.HasPassword,
			&public, &preview, &allowDownload, &v.Price, &v.tokenEnc); err != nil {
			return err
		}
		if v.ShareID != current.ShareID || v.NodeID != current.NodeID {
			result.add(&current, term)
			current = incomingCandidate{incomingItem: v, locked: locked}
			if public {
				current.grant.allow = browse
			}
			if !canShare || v.Price > 0 {
				current.grant.deny |= share
			}
			if !preview {
				current.grant.deny |= read
			}
			if !allowDownload || !st.DownloadEnabled {
				current.grant.deny |= download
			}
		}
		current.foundRoot = current.foundRoot || root
		current.grant = current.grant.with(rule)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	result.add(&current, term)
	tokens := make(map[string]string)
	for i := range result.Items {
		v := &result.Items[i]
		if _, ok := tokens[v.ShareID]; !ok {
			token, err := s.decryptShareToken(v.tokenEnc)
			if err != nil {
				return err
			}
			tokens[v.ShareID] = token
		}
		v.Token = tokens[v.ShareID]
		v.Actions = v.rights.names()
	}
	return nil
}

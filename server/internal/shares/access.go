package shares

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type mask int

const (
	list mask = 1 << iota
	read
	download
	create
	update
	remove
	share
	browse = list | read | download
)

var actionNames = []string{"list", "read", "download", "create", "update", "delete", "share"}

func (m mask) has(a mask) bool { return m&a == a }
func (m mask) names() []string {
	out := []string{}
	for i, name := range actionNames {
		if m.has(1 << i) {
			out = append(out, name)
		}
	}
	return out
}

type grant struct{ allow, deny mask }

func (g grant) with(child grant) grant {
	return grant{g.allow | child.allow, g.deny | child.deny}
}

type resource struct {
	node    *domain.NodeDTO
	grant   grant
	derived bool
}

func (v resource) rights() mask {
	m := v.grant.allow &^ v.grant.deny
	if v.derived {
		if !m.has(share) {
			return 0
		}
		m &= browse
	}
	if v.node.Locked {
		m &^= update | remove | create
	}
	if v.node.Kind == "file" {
		m &^= list | create
		if m&(read|download) == 0 {
			m &^= share
		}
	} else if !m.has(list) {
		m &^= share
	}
	return m
}
func (v resource) visible() bool {
	if v.node.Kind == "folder" {
		return v.rights()&(list|create|update|remove|share) != 0
	}
	return v.rights() != 0
}

type publicShareContext struct {
	Share           *shareRow
	OwnerName       string
	Rules           map[string]grant
	Root            resource
	PaymentRequired bool
	MaxUpload       int64
	guestID         string
	unlockUntil     int64
}

func (sc *publicShareContext) child(parent resource, n *domain.NodeDTO) resource {
	return resource{node: n, grant: parent.grant.with(sc.Rules[n.ID]), derived: parent.derived}
}

func asError(err error) *domain.APIError {
	var ae *domain.APIError
	if errors.As(err, &ae) {
		return ae
	}
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound()
	}
	return statusErr(500, domain.CodeInternalError, "处理分享失败", true)
}

func (sh *shareRow) active() bool {
	if sh.RevokedAt != nil {
		return false
	}
	if sh.ExpiresAt == nil {
		return true
	}
	t, err := time.Parse(time.RFC3339Nano, *sh.ExpiresAt)
	return err == nil && time.Now().Before(t)
}

// Only matching subjects participate. Denials accumulate down the tree and
// override grants from both the member and their group.
func loadRules(ctx context.Context, q db.Reader, id, user, group string) (map[string]grant, error) {
	rows, err := q.Query(ctx, `SELECT node_id,allow_mask,deny_mask FROM share_acl WHERE share_id=? AND
 ((subject_type='user' AND subject_id=?) OR (subject_type='group' AND subject_id=?) OR
 (subject_type='anonymous' AND ?=''))`, id, user, group, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := map[string]grant{}
	for rows.Next() {
		var node string
		var g grant
		if err = rows.Scan(&node, &g.allow, &g.deny); err != nil {
			return nil, err
		}
		rules[node] = rules[node].with(g)
	}
	return rules, rows.Err()
}

func sharingUser(ctx context.Context, q db.Reader, id string) (name, group string, enabled bool, err error) {
	// The owner may be offline. ExpireBenefits opens its own transaction;
	// the write-time recheck must use the caller's existing transaction.
	if database, ok := q.(*db.DB); ok {
		if err = database.ExpireBenefits(ctx, id); err != nil {
			return
		}
	}
	err = q.QueryRow(ctx, `SELECT u.name,u.group_id,g.share_enabled FROM users u JOIN groups g ON g.id=u.group_id
 WHERE u.id=? AND u.status='active'`, id).Scan(&name, &group, &enabled)
	return
}

func (s *Service) loadPublicShare(r *http.Request) (*publicShareContext, *domain.APIError) {
	ctx := r.Context()
	query := "SELECT " + shareSelectColumns + " FROM shares WHERE token_hash=?"
	sh, err := scanShare(s.database.QueryRow(ctx, query, hashToken(r.PathValue("token"))))
	if err != nil {
		return nil, asError(err)
	}
	var guestID string
	if sh.Price > 0 {
		if c, err := r.Cookie("mp_share_receipt"); err == nil && c.Value != "" {
			guestID = config.SecretID("guest", c.Value)
		}
	}
	return s.readPublicShare(ctx, s.database, sh, guestID, s.unlockUntil(r, sh))
}

func (s *Service) readPublicShare(ctx context.Context, q db.Reader, sh *shareRow, guestID string, unlockUntil int64) (*publicShareContext, *domain.APIError) {
	st, err := db.Settings(ctx, q, s.cfg)
	if err != nil {
		return nil, asError(err)
	}
	sc, ae := openShare(ctx, q, sh, st)
	if ae != nil {
		return nil, ae
	}
	sc.unlockUntil = unlockUntil
	if sh.Price > 0 {
		var uid string
		if p := domain.PrincipalFromContext(ctx); p != nil {
			uid = p.UserID
		}
		if uid != sh.OwnerID {
			paid, matched, e := db.SharePurchaseByGuestID(ctx, q, sh.ID, uid, guestID)
			if e != nil {
				return nil, asError(e)
			}
			sc.PaymentRequired = !paid
			sc.guestID = matched
		}
	}
	return sc, nil
}

func openShare(ctx context.Context, q db.Reader, sh *shareRow, st db.SiteSettings) (*publicShareContext, *domain.APIError) {
	if !sh.active() {
		return nil, errNotFound()
	}
	if !st.PublicShareEnabled {
		return nil, errForbidden("站点已关闭分享")
	}
	name, group, enabled, err := sharingUser(ctx, q, sh.OwnerID)
	if err != nil {
		return nil, asError(err)
	}
	if !enabled {
		return nil, errForbidden("该用户组已关闭分享")
	}
	sc := &publicShareContext{Share: sh, OwnerName: name, MaxUpload: st.MaxUploadBytes}
	if sh.UploadOnly {
		n, err := loadNode(ctx, q, sh.OwnerID, sh.NodeID)
		if err != nil {
			return nil, asError(err)
		}
		if n.Kind != "folder" || n.Locked {
			return nil, errForbidden("收集文件夹暂不可用")
		}
		sc.Root = resource{node: n, grant: grant{allow: create}}
		sc.MaxUpload = submissionLimit(st.MaxUploadBytes)
		return sc, nil
	}
	var uid, gid string
	var canShare bool
	if p := domain.PrincipalFromContext(ctx); p != nil {
		uid = p.UserID
		if uid == sh.OwnerID {
			gid, canShare = group, enabled
		} else {
			_, gid, canShare, err = sharingUser(ctx, q, uid)
			if err != nil {
				return nil, asError(err)
			}
		}
	}
	base := grant{}
	if sh.PublicRead {
		base.allow = browse
	}
	if sh.Collection != "" {
		// An owner-selected collection is a read-only public tree, never an ACL grant on its first member.
		if !sh.PublicRead {
			return nil, errForbidden("分享未公开")
		}
		if !sh.AllowPreview {
			base.deny |= read
		}
		if !sh.AllowDownload || !st.DownloadEnabled {
			base.deny |= download
		}
		sc.Root = resource{node: &domain.NodeDTO{
			ID: sh.ID, ParentID: "root", DisplayName: sh.Collection, Kind: "folder", FileType: "folder", SizeBytes: "0", Version: sh.AuthVersion,
			CreatedAt: sh.CreatedAt, UpdatedAt: sh.UpdatedAt,
		}, grant: base}
		return sc, nil
	}
	if sh.SourceID != "" {
		// Derived links are read-only. Re-evaluate the delegating member's live
		// group and subtree on every access, including direct file requests.
		src, e := scanShare(q.QueryRow(ctx, "SELECT "+shareSelectColumns+" FROM shares WHERE id=?", sh.SourceID))
		if e != nil {
			return nil, asError(e)
		}
		if src.SourceID != "" || !src.active() || sh.SourceVersion != src.AuthVersion || src.Price != 0 {
			return nil, errNotFound()
		}
		_, _, ok, e := sharingUser(ctx, q, src.OwnerID)
		if e != nil {
			return nil, asError(e)
		}
		if !ok {
			return nil, errForbidden("原分享已关闭")
		}
		sc.Rules, e = loadRules(ctx, q, src.ID, sh.OwnerID, group)
		if e != nil {
			return nil, asError(e)
		}
		receiver, e := loadRules(ctx, q, src.ID, uid, gid)
		if e != nil {
			return nil, asError(e)
		}
		for id, g := range receiver {
			sc.Rules[id] = sc.Rules[id].with(grant{deny: g.deny})
		}
		sh.OwnerID = src.OwnerID
		if !src.PublicRead {
			base.allow = 0
		}
		base, e = inherit(ctx, q, sh.OwnerID, src.NodeID, sh.NodeID, sc.Rules, base)
		if e != nil {
			return nil, asError(e)
		}
		if !(base.allow &^ base.deny).has(share) {
			return nil, errForbidden("再分享授权已失效")
		}
		sh.AllowPreview = sh.AllowPreview && src.AllowPreview
		sh.AllowDownload = sh.AllowDownload && src.AllowDownload
	} else {
		sc.Rules, err = loadRules(ctx, q, sh.ID, uid, gid)
		if err != nil {
			return nil, asError(err)
		}
		base = base.with(sc.Rules[sh.NodeID])
		if !canShare || sh.Price > 0 {
			base.deny |= share
		}
	}
	if !sh.AllowPreview {
		base.deny |= read
	}
	if !sh.AllowDownload || !st.DownloadEnabled {
		base.deny |= download
	}
	n, err := loadNode(ctx, q, sh.OwnerID, sh.NodeID)
	if err != nil {
		return nil, asError(err)
	}
	sc.Root = resource{node: n, grant: base, derived: sh.SourceID != ""}
	return sc, nil
}

func loadNode(ctx context.Context, q db.Reader, owner, id string) (*domain.NodeDTO, error) {
	return scanNode(q.QueryRow(ctx, "SELECT "+nodeSelectColumns+" FROM nodes n WHERE n.id=? AND n.owner_id=? AND n.deleted_at IS NULL", id, owner))
}

// Walk only the path from target to root. A moved or deleted ancestor
// closes access, even when a descendant has its own grant.
func inherit(ctx context.Context, q db.Reader, owner, root, id string, rules map[string]grant, g grant) (grant, error) {
	rows, err := q.Query(ctx, `WITH RECURSIVE path(id,parent_id) AS (
 SELECT id,parent_id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL
 UNION ALL SELECT n.id,n.parent_id FROM nodes n JOIN path p ON p.parent_id=n.id
 WHERE p.id<>? AND n.owner_id=? AND n.deleted_at IS NULL)
 SELECT id FROM path`, id, owner, root, owner)
	if err != nil {
		return grant{}, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return grant{}, err
		}
		if key == root {
			found = true
		}
		g = g.with(rules[key])
	}
	if err = rows.Err(); err != nil {
		return grant{}, err
	}
	if !found {
		return grant{}, errForbidden("无权访问该资源")
	}
	return g, nil
}

func (sc *publicShareContext) resolve(ctx context.Context, q db.Reader, id string) (resource, *domain.APIError) {
	if id == "" || id == sc.Root.node.ID {
		return sc.Root, nil
	}
	if sc.Share.UploadOnly {
		return resource{}, errForbidden("收集链接只接受向指定文件夹提交文件")
	}
	if sc.Share.Collection != "" {
		n, err := collectionNode(ctx, q, sc.Share, id)
		if err != nil {
			return resource{}, asError(err)
		}
		return sc.child(sc.Root, n), nil
	}
	g, err := inherit(ctx, q, sc.Share.OwnerID, sc.Root.node.ID, id, sc.Rules, sc.Root.grant)
	if err != nil {
		return resource{}, asError(err)
	}
	n, err := loadNode(ctx, q, sc.Share.OwnerID, id)
	if err != nil {
		return resource{}, asError(err)
	}
	return resource{node: n, grant: g, derived: sc.Root.derived}, nil
}

func (s *Service) visibleChildren(ctx context.Context, sc *publicShareContext, parent resource) ([]guestNodeDTO, *domain.APIError) {
	if parent.node.Kind != "folder" || !parent.rights().has(list) {
		return nil, errForbidden("无权列出该目录")
	}
	var children []domain.NodeDTO
	var e error
	if sc.Share.Collection != "" && parent.node.ID == sc.Share.ID {
		children, e = collectionMembers(ctx, s.database, sc.Share)
		nameCollectionRoots(children)
		for i := range children {
			children[i].ParentID = sc.Share.ID
		}
	} else {
		children, e = s.listChildren(ctx, sc.Share.OwnerID, parent.node.ID)
	}
	if e != nil {
		return nil, asError(e)
	}
	out := make([]guestNodeDTO, 0, len(children))
	for i := range children {
		child := sc.child(parent, &children[i])
		if sc.listed(child) {
			out = append(out, sc.guestNode(child.node, child.rights()))
		}
	}
	return out, nil
}

func (s *Service) showShare(w http.ResponseWriter, r *http.Request, sc *publicShareContext, unlocked bool) {
	ctx := r.Context()
	focus := r.URL.Query().Get("node_id")
	// An inherited deep link opens on the root's lock screen. Explicit
	// grants may instead be the only entry point to a private subtree.
	if !unlocked && sc.Root.rights().has(list) && sc.Rules[focus].allow == 0 {
		focus = ""
	}
	v, ae := sc.resolve(ctx, s.database, focus)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	// A public link with both content switches off still exposes its own title.
	metadataOnly := sc.Share.PublicRead && !v.derived && len(sc.Rules) == 0 && v.node.ID == sc.Root.node.ID
	if !v.visible() && !metadataOnly {
		httpwrap.WriteError(w, r, errForbidden("无权访问该资源"))
		return
	}
	if sc.PaymentRequired && sc.Root.rights().has(list) && sc.Rules[v.node.ID].allow == 0 {
		v = sc.Root
	}
	n := v.node
	if (!unlocked || sc.PaymentRequired) && n.ID != sc.Root.node.ID && sc.Rules[n.ID].allow == 0 {
		httpwrap.WriteError(w, r, errForbidden("请先解锁分享"))
		return
	}
	if sc.Share.Collection != "" && n.ID != sc.Share.ID {
		name, err := collectionDownloadName(ctx, s.database, sc.Share, n)
		if err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		n.DisplayName = name
	}
	data := map[string]any{"share_id": sc.Share.ID, "owner_name": sc.OwnerName, "expires_at": sc.Share.ExpiresAt, "locked": !unlocked,
		"node_name": n.DisplayName, "node_kind": n.Kind, "file_type": n.FileType}
	if sc.Share.UploadOnly {
		data["upload_only"] = true
		if unlocked {
			data["max_upload_bytes"] = domain.FormatBytesString(sc.MaxUpload)
		}
	}
	if sc.Share.Collection != "" {
		data["is_collection"] = true
	}
	if unlocked {
		if sc.PaymentRequired {
			data["payment_required"] = true
			data["price_cents"] = sc.Share.Price
		} else {
			actions := v.rights()
			dto := sc.guestNode(n, actions)
			dto.ParentID = "root"
			data["node"] = dto
			data["allow_preview"] = actions.has(read)
			data["allow_download"] = actions.has(download)
			data["auth_version"] = sc.Share.AuthVersion
			if n.Kind == "folder" && actions.has(list) {
				if pagedDirectory(r) && !(sc.Share.Collection != "" && n.ID == sc.Share.ID) {
					page, err := s.directoryPage(r, sc, v)
					if err != nil {
						httpwrap.WriteError(w, r, asError(err))
						return
					}
					data["children_page"] = page
				} else {
					children, ae := s.visibleChildren(ctx, sc, v)
					if ae != nil {
						httpwrap.WriteError(w, r, ae)
						return
					}
					data["children"] = children
					if sc.Share.Collection != "" && n.ID == sc.Share.ID {
						data["item_count"] = len(children)
					}
				}
			}
			_, _ = s.database.Exec(ctx, "UPDATE shares SET views=views+1 WHERE id=?", sc.Share.ID)
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpwrap.WriteJSON(w, r, 200, data)
}

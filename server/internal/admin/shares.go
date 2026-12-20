package admin

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type share struct {
	UploadOnly   bool    `json:"upload_only,omitempty"`
	ID           string  `json:"id"`
	NodeID       string  `json:"node_id"`
	NodeName     string  `json:"node_name"`
	NodeKind     string  `json:"node_kind"`
	NodePath     string  `json:"node_path"`
	IsCollection bool    `json:"is_collection,omitempty"`
	ItemCount    *int    `json:"item_count,omitempty"`
	OwnerID      string  `json:"owner_id"`
	OwnerName    string  `json:"owner_name"`
	OwnerEmail   string  `json:"owner_email"`
	PriceCents   int64   `json:"price_cents"`
	PublicRead   bool    `json:"public_read"`
	Derived      bool    `json:"derived"`
	RuleCount    int     `json:"rule_count"`
	TokenPrefix  string  `json:"token_prefix"`
	HasPassword  bool    `json:"has_password"`
	Preview      bool    `json:"allow_preview"`
	Download     bool    `json:"allow_download"`
	Views        int64   `json:"views"`
	Downloads    int64   `json:"downloads"`
	Status       string  `json:"status"`
	ExpiresAt    *string `json:"expires_at"`
	RevokedAt    *string `json:"revoked_at"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

const shareTitle = `COALESCE(NULLIF(s.collection_name,''),n.display_name,'')`
const shareItemCount = `CASE WHEN s.collection_name<>'' THEN (SELECT COUNT(*) FROM share_items i WHERE i.share_id=s.id) END AS item_count`

// Collections have no physical path. For individual shares, walk only their
// ancestors, including detached trash roots, rather than every user's tree.
const shareQuery = `SELECT s.id,
 CASE WHEN s.collection_name<>'' THEN s.id ELSE s.node_id END AS node_id,
 ` + shareTitle + ` AS node_name,
 CASE WHEN s.collection_name<>'' THEN 'folder' ELSE n.kind END AS node_kind,
 CASE WHEN s.collection_name<>'' THEN s.collection_name ELSE (
   WITH RECURSIVE ancestors(parent_id,path,depth) AS (
     SELECT n.parent_id,'/' || n.display_name,0
     UNION ALL
     SELECT p.parent_id,'/' || p.display_name || a.path,a.depth+1
     FROM ancestors a JOIN nodes p ON p.id=a.parent_id AND p.owner_id=n.owner_id
     WHERE a.parent_id<>'root'
   ) SELECT path FROM ancestors ORDER BY depth DESC LIMIT 1
 ) END AS node_path,
 ` + shareItemCount + `,s.owner_id,
 u.name AS owner_name,u.email AS owner_email,s.token_prefix,s.has_password,s.allow_preview,s.allow_download,s.views,s.downloads,
 CASE WHEN s.revoked_at IS NOT NULL OR n.deleted_at IS NOT NULL OR
 (s.source_share_id IS NOT NULL AND (src.revoked_at IS NOT NULL OR src.auth_version<>s.source_version)) THEN 'revoked'
 WHEN REPLACE(s.expires_at,'Z','')<=REPLACE(?,'Z','') THEN 'expired' ELSE 'active' END AS status,
 s.expires_at,s.revoked_at,s.created_at,s.updated_at,
 COALESCE(pr.price_cents,0) AS price_cents,s.public_read,(s.source_share_id IS NOT NULL) AS derived,
 (SELECT COUNT(*) FROM share_acl a WHERE a.share_id=s.id) AS rule_count,s.upload_only
 FROM shares s LEFT JOIN shares src ON src.id=s.source_share_id LEFT JOIN share_prices pr ON pr.share_id=s.id JOIN nodes n ON n.id=s.node_id JOIN users u ON u.id=s.owner_id`

func scanShare(sc scanner) (share, error) {
	var v share
	err := sc.Scan(&v.ID, &v.NodeID, &v.NodeName, &v.NodeKind, &v.NodePath, &v.ItemCount, &v.OwnerID, &v.OwnerName, &v.OwnerEmail, &v.TokenPrefix, &v.HasPassword, &v.Preview, &v.Download, &v.Views, &v.Downloads, &v.Status, &v.ExpiresAt, &v.RevokedAt, &v.CreatedAt, &v.UpdatedAt, &v.PriceCents, &v.PublicRead, &v.Derived, &v.RuleCount, &v.UploadOnly)
	v.IsCollection = v.ItemCount != nil
	return v, err
}

// Match individual member names without multiplying rows in the paged results.
func (s *Service) searchShareTargets(f *filters, q, shareID string, columns ...string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	pattern := db.ContainsPattern(q)
	match := s.db.NameMatch()
	var terms []string
	for _, col := range columns {
		terms = append(terms, strings.Replace(match, "n.display_name", col, 1))
		f.args = append(f.args, pattern)
	}
	if count, err := strconv.Atoi(q); err == nil {
		terms = append(terms, "item_count=?")
		f.args = append(f.args, count)
	}
	terms = append(terms, `EXISTS (SELECT 1 FROM share_items i JOIN nodes n ON n.id=i.node_id
 WHERE i.share_id=listing.`+shareID+" AND "+match+")")
	f.add("("+strings.Join(terms, " OR ")+")", pattern)
}

func (s *Service) listShares(r *http.Request) (any, error) {
	q := r.URL.Query()
	f := filters{args: []any{domain.NowUTC()}}
	s.searchShareTargets(&f, q.Get("q"), "id", "node_name", "owner_name", "owner_email", "token_prefix")
	f.equal("owner_id", q.Get("owner_id"))
	status := q.Get("status")
	if status != "" && status != "active" && status != "expired" && status != "revoked" {
		return nil, invalid("status", "分享状态无效")
	}
	f.equal("status", status)
	if v := q.Get("has_password"); v != "" {
		if v != "true" && v != "false" {
			return nil, invalid("has_password", "请输入 true 或 false")
		}
		f.add("has_password=?", boolInt(v == "true"))
	}
	return paginate(r.Context(), s.db, r, shareQuery, f, "created_at", nil, scanShare)
}
func (s *Service) getShare(r *http.Request) (any, error) {
	return scanShare(s.db.QueryRow(r.Context(), shareQuery+" WHERE s.id=?", domain.NowUTC(), r.PathValue("id")))
}
func (s *Service) updateShare(r *http.Request) (any, error) {
	var req struct {
		Revoked   *bool           `json:"revoked"`
		ExpiresAt json.RawMessage `json:"expires_at"`
		Preview   *bool           `json:"allow_preview"`
		Download  *bool           `json:"allow_download"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.Revoked == nil && req.ExpiresAt == nil && req.Preview == nil && req.Download == nil {
		return nil, invalid("request", "请提供分享设置")
	}
	ctx, id := r.Context(), r.PathValue("id")
	err := s.mutate(r, "share.update", "share", id, func(tx *db.Tx) error {
		var expiry, revoked, deleted *string
		var preview, download, emptyCollection, uploadOnly bool
		if err := tx.QueryRow(ctx, s.lock(`SELECT s.expires_at,s.revoked_at,s.allow_preview,s.allow_download,n.deleted_at,
 (s.collection_name<>'' AND NOT EXISTS(SELECT 1 FROM share_items i WHERE i.share_id=s.id)),s.upload_only
 FROM shares s JOIN nodes n ON n.id=s.node_id WHERE s.id=?`), id).Scan(&expiry, &revoked, &preview, &download, &deleted, &emptyCollection, &uploadOnly); err != nil {
			return err
		}
		now := domain.NowUTC()
		apply(&preview, req.Preview)
		apply(&download, req.Download)
		if uploadOnly && (preview || download) {
			return conflict("收集链接只允许提交文件")
		}
		if req.Revoked != nil {
			if *req.Revoked {
				if revoked == nil {
					revoked = &now
				}
			} else {
				if emptyCollection {
					return conflict("合集已无内容，请重新分享")
				}
				var valid bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shares s LEFT JOIN shares src ON src.id=s.source_share_id WHERE s.id=? AND
				 (s.source_share_id IS NULL OR (src.auth_version=s.source_version AND src.revoked_at IS NULL)))`, id).Scan(&valid); err != nil {
					return err
				}
				if !valid {
					return conflict("原分享授权已变更，请重新分享")
				}
				if deleted != nil {
					return conflict("请先还原已删除的文件")
				}
				revoked = nil
			}
		}
		if req.ExpiresAt != nil {
			var val string
			if json.Unmarshal(req.ExpiresAt, &val) != nil {
				return invalid("expires_at", "请填写 RFC 3339 时间或留空")
			}
			expiry = nil
			if strings.TrimSpace(val) != "" {
				t, err := time.Parse(time.RFC3339Nano, val)
				if err != nil {
					return invalid("expires_at", "请填写 RFC 3339 时间")
				}
				stamp := t.UTC().Format(time.RFC3339Nano)
				expiry = &stamp
			}
		}
		_, err := tx.Exec(ctx, `UPDATE shares SET allow_preview=?,allow_download=?,expires_at=?,revoked_at=?,updated_at=?,auth_version=auth_version+1 WHERE id=?`, boolInt(preview), boolInt(download), expiry, revoked, now, id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE shares SET revoked_at=?,updated_at=?,auth_version=auth_version+1 WHERE source_share_id=? AND revoked_at IS NULL", now, now, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.getShare(r)
}
func (s *Service) deleteShare(r *http.Request) (any, error) {
	id := r.PathValue("id")
	return nil, s.mutate(r, "share.delete", "share", id, func(tx *db.Tx) error {
		if _, err := tx.Exec(r.Context(), "DELETE FROM share_prices WHERE share_id=?", id); err != nil {
			return err
		}
		res, err := tx.Exec(r.Context(), "DELETE FROM shares WHERE id=?", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
}

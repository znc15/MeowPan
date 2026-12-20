package shares

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type sharePage struct {
	httpwrap.ListPage
	Items          []domain.ShareDTO `json:"items"`
	AllTotal       int               `json:"all_total"`
	ActiveCount    int               `json:"active_count"`
	TotalViews     int64             `json:"total_views"`
	TotalDownloads int64             `json:"total_downloads"`
	NextExpiry     *string           `json:"next_expiry"`
}

func (s *Service) visibleDerived(ctx context.Context, uid, id string, st db.SiteSettings) (bool, *domain.APIError) {
	sh, ae := s.loadOwnedShare(ctx, uid, id)
	if ae != nil {
		return false, ae
	}
	// An expired delegation remains manageable while its source still grants
	// access. The listing and public endpoint read the actual deadline.
	sh.ExpiresAt = nil
	sc, ae := openShare(ctx, s.database, sh, st)
	if ae != nil && ae.HTTPStatus >= 500 {
		return false, ae
	}
	return ae == nil && sc.Root.visible(), nil
}

// Evaluate the source ACL before counting or slicing. A hidden re-share must
// leave neither a hole on the page nor a match in name search.
func (s *Service) visibleScope(ctx context.Context, uid string) (string, []any, error) {
	const base = "s.owner_id=? AND (s.source_share_id IS NULL OR s.revoked_at IS NOT NULL"
	links, err := db.Project(ctx, s.database, `SELECT id FROM shares
		WHERE owner_id=? AND source_share_id IS NOT NULL AND revoked_at IS NULL`, uid)
	if err != nil || len(links) == 0 {
		return base + ")", []any{uid}, err
	}
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return "", nil, err
	}
	ids := make([]string, 0, len(links))
	for _, link := range links {
		id := link["id"].(string)
		visible, ae := s.visibleDerived(ctx, uid, id, st)
		if ae != nil {
			return "", nil, ae
		}
		if visible {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return base + ")", []any{uid}, nil
	}
	values := "SELECT value FROM json_each(?)"
	if s.database.Dialect == db.DialectPostgres {
		values = "SELECT json_array_elements_text(?::json)"
	}
	raw, err := json.Marshal(ids)
	return base + " OR s.id IN (" + values + "))", []any{uid, string(raw)}, err
}

func (s *Service) CountVisible(ctx context.Context, uid string) (int, error) {
	scope, args, err := s.visibleScope(ctx, uid)
	if err != nil {
		return 0, err
	}
	var count int
	err = s.database.QueryRow(ctx, "SELECT COUNT(*) FROM shares s WHERE "+scope, args...).Scan(&count)
	return count, err
}

const shareColumns = `SELECT s.id, s.node_id, s.token_enc, s.has_password, s.allow_preview, s.allow_download, s.expires_at, s.revoked_at,
	s.views, s.downloads, s.created_at, n.display_name, n.kind, n.file_type, n.size_bytes,
	COALESCE(p.label, ''),s.source_share_id IS NOT NULL,s.upload_only,s.collection_name,
 CASE WHEN s.collection_name<>'' THEN (SELECT COUNT(*) FROM share_items i WHERE i.share_id=s.id) ELSE 0 END
	FROM shares s JOIN nodes n ON n.id = s.node_id
	LEFT JOIN storage_policies p ON p.id = n.policy_id WHERE `
const shareOrder = " ORDER BY s.created_at DESC, s.id DESC"

func (s *Service) handleListShares(w http.ResponseWriter, r *http.Request) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	params := r.URL.Query()
	if params.Has("page") || params.Has("limit") || params.Has("filter") || params.Has("status") || params.Has("q") {
		page, err := s.listSharePage(r, p.UserID)
		if err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		httpwrap.WriteJSON(w, r, 200, page)
		return
	}
	scope, args, err := s.visibleScope(r.Context(), p.UserID)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	items, err := s.readShareRows(s.database.Query(r.Context(), shareColumns+scope+shareOrder, args...))
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	total := int64(len(items))
	httpwrap.WriteList(w, r, http.StatusOK, items, domain.PageMeta{Total: &total})
}

func (s *Service) listSharePage(r *http.Request, uid string) (sharePage, error) {
	ctx, params := r.Context(), r.URL.Query()
	page, ae := httpwrap.ParseListPage(r)
	p := sharePage{ListPage: page}
	if ae != nil {
		return p, ae
	}
	filters := []string{"1=1"}
	var values []any
	switch params.Get("filter") {
	case "", "all":
	case "private":
		filters = append(filters, "s.has_password=1")
	case "public":
		filters = append(filters, "s.has_password=0")
	default:
		return p, errInvalid("无效的提取码筛选条件")
	}
	now := domain.NowUTC()
	future := "julianday(s.expires_at) > julianday(?)"
	if s.database.Dialect == db.DialectPostgres {
		future = "s.expires_at::timestamptz > ?::timestamptz"
	}
	active := "s.revoked_at IS NULL AND (s.expires_at IS NULL OR " + future + ")"
	switch params.Get("status") {
	case "", "all":
	case "active":
		filters = append(filters, active)
		values = append(values, now)
	case "expired":
		filters = append(filters, "s.revoked_at IS NULL AND s.expires_at IS NOT NULL AND NOT ("+future+")")
		values = append(values, now)
	case "revoked":
		filters = append(filters, "s.revoked_at IS NOT NULL")
	default:
		return p, errInvalid("无效的分享状态")
	}
	from := " FROM shares s"
	if term := strings.TrimSpace(params.Get("q")); term != "" {
		from += " JOIN nodes n ON n.id=s.node_id"
		// Revoked delegated links retain only a placeholder in the list.
		matchName := s.database.NameMatch()
		title := strings.Replace(matchName, "n.display_name", "COALESCE(NULLIF(s.collection_name,''),n.display_name)", 1)
		member := strings.Replace(matchName, "n.display_name", "m.display_name", 1)
		filters = append(filters, `(s.source_share_id IS NULL OR s.revoked_at IS NULL) AND (`+title+` OR
    (s.collection_name<>'' AND EXISTS(SELECT 1 FROM share_items i JOIN nodes m ON m.id=i.node_id
     WHERE i.share_id=s.id AND m.deleted_at IS NULL AND `+member+`)))`)
		pat := db.ContainsPattern(term)
		values = append(values, pat, pat)
	}
	match := strings.Join(filters, " AND ")
	scope, args, err := s.visibleScope(ctx, uid)
	if err != nil {
		return p, err
	}
	tx, err := s.database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	summary := `SELECT COUNT(*),COUNT(*) FILTER (WHERE ` + active + `),
		COALESCE(SUM(s.views),0),COALESCE(SUM(s.downloads),0),
		MIN(s.expires_at) FILTER (WHERE ` + active + `),
		COUNT(*) FILTER (WHERE ` + match + ")" + from + " WHERE " + scope
	summaryArgs := append([]any{now, now}, values...)
	err = tx.QueryRowContext(ctx, s.database.Rebind(summary), append(summaryArgs, args...)...).Scan(&p.AllTotal, &p.ActiveCount, &p.TotalViews, &p.TotalDownloads, &p.NextExpiry, &p.Total)
	if err != nil {
		return p, err
	}
	p.SetTotal(p.Total)
	query := shareColumns + scope + " AND " + match + shareOrder + " LIMIT ? OFFSET ?"
	args = append(args, values...)
	p.Items, err = s.readShareRows(tx.QueryContext(ctx, s.database.Rebind(query), append(args, p.Limit, p.Offset())...))
	return p, err
}

func (s *Service) readShareRows(rows *sql.Rows, err error) ([]domain.ShareDTO, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.ShareDTO, 0)
	for rows.Next() {
		var dto domain.ShareDTO
		var hasPw, allowPrev, allowDl int
		var expires, revoked sql.NullString
		var size int64
		var tokenEnc string
		var fromSource bool
		var collection string
		var count int
		if err := rows.Scan(&dto.ID, &dto.NodeID, &tokenEnc, &hasPw, &allowPrev, &allowDl, &expires, &revoked,
			&dto.Views, &dto.Downloads, &dto.CreatedAt,
			&dto.NodeName, &dto.NodeKind, &dto.FileType, &size, &dto.PolicyName, &fromSource, &dto.UploadOnly, &collection, &count); err != nil {
			return nil, err
		}
		dto.SizeBytes = domain.FormatBytesString(size)
		if collection != "" {
			markCollection(&dto, collection, count)
		}
		if fromSource && revoked.Valid {
			dto.NodeName = "原授权已失效"
			dto.SizeBytes = "0"
			dto.PolicyName = ""
			dto.FileType = ""
		} else if strings.TrimSpace(tokenEnc) != "" {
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
		items = append(items, dto)
	}
	return items, rows.Err()
}

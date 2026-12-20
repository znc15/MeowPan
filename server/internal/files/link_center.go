package files

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type directLinkCounts struct {
	Active    int `json:"active"`
	Expired   int `json:"expired"`
	Exhausted int `json:"exhausted"`
	Revoked   int `json:"revoked"`
}

type directLinkItem struct {
	ID            string  `json:"id"`
	NodeID        string  `json:"node_id"`
	NodeName      string  `json:"node_name"`
	NodeKind      string  `json:"node_kind"`
	FileType      string  `json:"file_type,omitempty"`
	NodeAvailable bool    `json:"node_available"`
	URL           string  `json:"url"`
	Status        string  `json:"status"`
	Downloads     int64   `json:"downloads"`
	MaxDownloads  int64   `json:"max_downloads"`
	ExpiresAt     *string `json:"expires_at"`
	RevokedAt     *string `json:"revoked_at,omitempty"`
	CreatedAt     string  `json:"created_at"`
}

type directLinkPage struct {
	httpwrap.ListPage
	Items              []directLinkItem `json:"items"`
	AllTotal           int              `json:"all_total"`
	Counts             directLinkCounts `json:"counts"`
	DownloadEnabled    bool             `json:"download_enabled"`
	PublicShareEnabled bool             `json:"public_share_enabled"`
	SharingAllowed     bool             `json:"sharing_allowed"`
}

func (s *Service) directLinkURL(id, tokenEnc, kind, displayName string) string {
	if strings.TrimSpace(tokenEnc) == "" {
		return ""
	}
	token, err := s.cfg.OpenSecret(tokenEnc, id)
	if err != nil || token == "" {
		return ""
	}
	address := strings.TrimRight(s.cfg.BaseURL, "/") + "/d/" + token + "/"
	if kind == "file" {
		address += url.PathEscape(displayName)
	}
	return address
}

func (s *Service) listDirectLinks(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return nil, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false)
	}
	if p.TokenScope != "" {
		return nil, statusErr(http.StatusForbidden, domain.CodePermissionDenied, "请使用网盘账号登录", false)
	}

	page, ae := httpwrap.ParseListPage(r)
	if ae != nil {
		return nil, ae
	}

	params := r.URL.Query()
	now := domain.NowUTC()
	future := "julianday(NULLIF(d.expires_at,'')) > julianday(?)"
	if s.database.Dialect == db.DialectPostgres {
		future = "NULLIF(d.expires_at,'')::timestamptz > ?::timestamptz"
	}
	revokedCond := "(d.revoked_at IS NOT NULL OR n.deleted_at IS NOT NULL)"
	notRevokedCond := "d.revoked_at IS NULL AND n.deleted_at IS NULL"
	expiredCond := notRevokedCond + " AND NULLIF(d.expires_at,'') IS NOT NULL AND NOT (" + future + ")"
	notExpiredCond := "(NULLIF(d.expires_at,'') IS NULL OR " + future + ")"
	exhaustedCond := notRevokedCond + " AND " + notExpiredCond + " AND d.max_downloads > 0 AND d.downloads >= d.max_downloads"
	activeCond := notRevokedCond + " AND " + notExpiredCond + " AND (d.max_downloads <= 0 OR d.downloads < d.max_downloads)"

	filters := []string{"1=1"}
	var filterArgs []any
	switch strings.TrimSpace(params.Get("status")) {
	case "", "all":
	case "active":
		filters = append(filters, activeCond)
		filterArgs = append(filterArgs, now)
	case "expired":
		filters = append(filters, expiredCond)
		filterArgs = append(filterArgs, now)
	case "exhausted":
		filters = append(filters, exhaustedCond)
		filterArgs = append(filterArgs, now)
	case "revoked":
		filters = append(filters, revokedCond)
	default:
		return nil, errInvalid("无效的直链状态")
	}

	switch kind := strings.TrimSpace(params.Get("kind")); kind {
	case "", "all":
	case "file", "folder":
		filters = append(filters, "n.kind = ?")
		filterArgs = append(filterArgs, kind)
	default:
		return nil, errInvalid("无效的直链类型")
	}

	if term := strings.TrimSpace(params.Get("q")); term != "" {
		filters = append(filters, s.database.NameMatch())
		filterArgs = append(filterArgs, db.ContainsPattern(term))
	}

	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		return nil, err
	}
	out := directLinkPage{
		ListPage:           page,
		Items:              make([]directLinkItem, 0),
		DownloadEnabled:    st.DownloadEnabled,
		PublicShareEnabled: st.PublicShareEnabled,
		SharingAllowed:     s.directSharingAllowed(ctx, p.UserID),
	}

	tx, err := s.database.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	match := strings.Join(filters, " AND ")
	const fromScope = ` FROM direct_links d
		JOIN nodes n ON n.id = d.node_id AND n.owner_id = d.user_id
		WHERE d.user_id = ? AND n.kind IN ('file','folder')`

	summarySQL := `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE ` + activeCond + `),
		COUNT(*) FILTER (WHERE ` + expiredCond + `),
		COUNT(*) FILTER (WHERE ` + exhaustedCond + `),
		COUNT(*) FILTER (WHERE ` + revokedCond + `),
		COUNT(*) FILTER (WHERE ` + match + `)` + fromScope
	summaryArgs := make([]any, 0, 4+len(filterArgs))
	summaryArgs = append(summaryArgs, now, now, now)
	summaryArgs = append(summaryArgs, filterArgs...)
	summaryArgs = append(summaryArgs, p.UserID)

	var total int
	if err := tx.QueryRowContext(ctx, s.database.Rebind(summarySQL), summaryArgs...).Scan(
		&out.AllTotal,
		&out.Counts.Active,
		&out.Counts.Expired,
		&out.Counts.Exhausted,
		&out.Counts.Revoked,
		&total,
	); err != nil {
		return nil, err
	}
	out.SetTotal(total)
	if total == 0 {
		return out, nil
	}

	statusExpr := `CASE
		WHEN ` + revokedCond + ` THEN 'revoked'
		WHEN NULLIF(d.expires_at,'') IS NOT NULL AND NOT (` + future + `) THEN 'expired'
		WHEN d.max_downloads > 0 AND d.downloads >= d.max_downloads THEN 'exhausted'
		ELSE 'active'
	END`
	rowsSQL := `SELECT
		d.id, d.node_id, n.display_name, n.kind, COALESCE(n.file_type,''),
		n.deleted_at IS NULL, d.token, ` + statusExpr + `,
		d.downloads, d.max_downloads, d.expires_at, COALESCE(d.revoked_at, n.deleted_at), d.created_at` +
		fromScope + ` AND ` + match + ` ORDER BY d.created_at DESC, d.id DESC LIMIT ? OFFSET ?`
	rowsArgs := make([]any, 0, 4+len(filterArgs))
	rowsArgs = append(rowsArgs, now, p.UserID)
	rowsArgs = append(rowsArgs, filterArgs...)
	rowsArgs = append(rowsArgs, out.Limit, out.Offset())

	rows, err := tx.QueryContext(ctx, s.database.Rebind(rowsSQL), rowsArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var item directLinkItem
		var tokenEnc string
		var expires, revoked sql.NullString
		if err := rows.Scan(
			&item.ID, &item.NodeID, &item.NodeName, &item.NodeKind, &item.FileType,
			&item.NodeAvailable, &tokenEnc, &item.Status,
			&item.Downloads, &item.MaxDownloads, &expires, &revoked, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		if expires.Valid && strings.TrimSpace(expires.String) != "" {
			v := expires.String
			item.ExpiresAt = &v
		}
		if revoked.Valid && strings.TrimSpace(revoked.String) != "" {
			v := revoked.String
			item.RevokedAt = &v
		}
		if item.Status == "active" {
			item.URL = s.directLinkURL(item.ID, tokenEnc, item.NodeKind, item.NodeName)
		}
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

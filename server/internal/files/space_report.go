package files

import (
	"context"
	"database/sql"
	"net/http"
	"sort"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type spaceReportResponse struct {
	Summary spaceReportSummary `json:"summary"`
	Items   []spaceReportItem  `json:"items"`
	Total   int                `json:"total"`
	Page    int                `json:"page"`
	Pages   int                `json:"pages"`
}

type spaceReportSummary struct {
	ActiveBytes     string                `json:"active_bytes"`
	TrashBytes      string                `json:"trash_bytes"`
	HistoryBytes    string                `json:"history_bytes"`
	ReservedBytes   string                `json:"reserved_bytes"`
	QuotaUsedBytes  string                `json:"quota_used_bytes"`
	QuotaLimitBytes string                `json:"quota_limit_bytes"`
	DuplicateBytes  string                `json:"duplicate_bytes"`
	DuplicateGroups int                   `json:"duplicate_groups"`
	Types           []spaceReportTypeStat `json:"types"`
}

type spaceReportTypeStat struct {
	FileType string `json:"file_type"`
	Count    int    `json:"count"`
	Bytes    string `json:"bytes"`
}

type spaceReportItem struct {
	ID             string `json:"id"`
	DisplayName    string `json:"display_name"`
	ParentID       string `json:"parent_id"`
	ParentName     string `json:"parent_name"`
	Version        int    `json:"version"`
	ETag           string `json:"etag"`
	FileType       string `json:"file_type"`
	SizeBytes      string `json:"size_bytes"`
	UpdatedAt      string `json:"updated_at"`
	HistoryBytes   string `json:"history_bytes"`
	DuplicateCount int    `json:"duplicate_count"`
	DuplicateKey   string `json:"duplicate_key,omitempty"`
	KeptName       string `json:"kept_name,omitempty"`
}

type spaceReportRow struct {
	item      spaceReportItem
	sizeBytes int64
	shaKey    string
}

type spaceDupKey struct {
	sha  string
	size int64
}

type spaceDupMeta struct {
	count int
	key   string
}

func (s *Service) spaceReport(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return nil, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false)
	}
	if p.TokenScope != "" {
		return nil, statusErr(http.StatusForbidden, domain.CodePermissionDenied, "请使用网盘账号登录", false)
	}

	params := r.URL.Query()
	view := strings.TrimSpace(params.Get("view"))
	if view == "" {
		view = "large"
	}
	switch view {
	case "large", "duplicates", "versions":
	default:
		return nil, errInvalid("视图参数无效")
	}

	pageCfg, ae := httpwrap.ParseListPage(r)
	if ae != nil {
		return nil, ae
	}

	_, search := normalizeName(params.Get("q"))
	nameClause, nameArg := s.spaceNameFilter(search)

	quotaLimit, quotaUsed, reserved, err := s.loadUserQuotaSummary(ctx, p.UserID)
	if err != nil {
		return nil, err
	}

	activeBytes, trashBytes, activeCount, types, err := s.loadSpaceTypeSummary(ctx, p.UserID)
	if err != nil {
		return nil, err
	}

	var (
		historyBytes int64
		dupBytes     int64
		dupGroups    int
		rows         []spaceReportRow
		total        int
		curPage      = 1
		pages        = 1
	)

	switch view {
	case "large":
		rows, total, curPage, pages, err = s.loadLargeSpacePage(ctx, p.UserID, activeCount, nameClause, nameArg, pageCfg.Page, pageCfg.Limit)
		if err != nil {
			return nil, err
		}
		historyBytes, err = s.loadHistorySummaryBytes(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		var dupMap map[spaceDupKey]spaceDupMeta
		dupGroups, dupBytes, dupMap, err = s.loadDuplicateSummaryAndPageMeta(ctx, p.UserID, rows)
		if err != nil {
			return nil, err
		}
		applyDuplicateMeta(rows, dupMap)
		if len(rows) > 0 && historyBytes > 0 {
			if err = s.enrichRowHistoryBytes(ctx, rows); err != nil {
				return nil, err
			}
		}

	case "versions":
		historyBytes, rows, total, curPage, pages, err = s.loadVersionsSpacePage(ctx, p.UserID, nameClause, nameArg, pageCfg.Page, pageCfg.Limit)
		if err != nil {
			return nil, err
		}
		var dupMap map[spaceDupKey]spaceDupMeta
		dupGroups, dupBytes, dupMap, err = s.loadDuplicateSummaryAndPageMeta(ctx, p.UserID, rows)
		if err != nil {
			return nil, err
		}
		applyDuplicateMeta(rows, dupMap)

	case "duplicates":
		historyBytes, err = s.loadHistorySummaryBytes(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		dupGroups, dupBytes, rows, total, curPage, pages, err = s.loadDuplicatesSpacePage(ctx, p.UserID, nameClause, nameArg, pageCfg.Page, pageCfg.Limit)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 && historyBytes > 0 {
			if err = s.enrichRowHistoryBytes(ctx, rows); err != nil {
				return nil, err
			}
		}
	}

	if len(rows) > 0 {
		if err = s.enrichRowParentNames(ctx, p.UserID, rows); err != nil {
			return nil, err
		}
	}

	items := make([]spaceReportItem, len(rows))
	for i := range rows {
		items[i] = rows[i].item
	}
	if pages < 1 {
		pages = 1
	}
	if curPage < 1 {
		curPage = 1
	} else if curPage > pages {
		curPage = pages
	}

	return spaceReportResponse{
		Summary: spaceReportSummary{
			ActiveBytes:     domain.FormatBytesString(activeBytes),
			TrashBytes:      domain.FormatBytesString(trashBytes),
			HistoryBytes:    domain.FormatBytesString(historyBytes),
			ReservedBytes:   domain.FormatBytesString(reserved),
			QuotaUsedBytes:  domain.FormatBytesString(quotaUsed),
			QuotaLimitBytes: domain.FormatBytesString(quotaLimit),
			DuplicateBytes:  domain.FormatBytesString(dupBytes),
			DuplicateGroups: dupGroups,
			Types:           types,
		},
		Items: items,
		Total: total,
		Page:  curPage,
		Pages: pages,
	}, nil
}

func (s *Service) spaceNameFilter(search string) (clause, arg string) {
	if search == "" {
		return "", ""
	}
	return s.browseLower(search) + "(n.display_name) LIKE ? ESCAPE '!'", db.ContainsPattern(search)
}

func (s *Service) loadUserQuotaSummary(ctx context.Context, uid string) (limit, used, reserved int64, err error) {
	err = s.database.QueryRow(ctx, `
		SELECT quota_limit_bytes, quota_used_bytes, quota_reserved_bytes
		FROM users
		WHERE id = ?
	`, uid).Scan(&limit, &used, &reserved)
	if err == sql.ErrNoRows {
		return 0, 0, 0, errNotFound()
	}
	return limit, used, reserved, err
}

// loadSpaceTypeSummary aggregates active bytes, trash bytes, active file count and
// per-type breakdowns in one pass over the user's file nodes.
func (s *Service) loadSpaceTypeSummary(ctx context.Context, uid string) (activeBytes, trashBytes int64, activeCount int, types []spaceReportTypeStat, err error) {
	rows, err := s.database.Query(ctx, `
		SELECT
			CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END AS is_trash,
			CASE WHEN deleted_at IS NULL THEN file_type ELSE '' END AS file_type,
			COUNT(*) AS cnt,
			CAST(COALESCE(SUM(size_bytes), 0) AS BIGINT) AS total_bytes
		FROM nodes
		WHERE owner_id = ? AND kind = 'file'
		GROUP BY
			CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END,
			CASE WHEN deleted_at IS NULL THEN file_type ELSE '' END
	`, uid)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	defer rows.Close()

	type typeBucket struct {
		fileType string
		count    int
		bytes    int64
	}
	buckets := make([]typeBucket, 0, 6)
	for rows.Next() {
		var isTrash, cnt int
		var fileType string
		var totalBytes int64
		if err := rows.Scan(&isTrash, &fileType, &cnt, &totalBytes); err != nil {
			return 0, 0, 0, nil, err
		}
		if isTrash != 0 {
			trashBytes += totalBytes
			continue
		}
		activeBytes += totalBytes
		activeCount += cnt
		buckets = append(buckets, typeBucket{fileType: fileType, count: cnt, bytes: totalBytes})
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, nil, err
	}

	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].bytes != buckets[j].bytes {
			return buckets[i].bytes > buckets[j].bytes
		}
		if buckets[i].count != buckets[j].count {
			return buckets[i].count > buckets[j].count
		}
		return buckets[i].fileType < buckets[j].fileType
	})
	types = make([]spaceReportTypeStat, len(buckets))
	for i, b := range buckets {
		types[i] = spaceReportTypeStat{
			FileType: b.fileType,
			Count:    b.count,
			Bytes:    domain.FormatBytesString(b.bytes),
		}
	}
	return activeBytes, trashBytes, activeCount, types, nil
}

func (s *Service) loadHistorySummaryBytes(ctx context.Context, uid string) (int64, error) {
	var used int64
	err := s.database.QueryRow(ctx, `
		SELECT CAST(COALESCE(SUM(h.size_bytes), 0) AS BIGINT)
		FROM nodes n
		JOIN file_history h ON h.node_id = n.id
		WHERE n.owner_id = ? AND n.kind = 'file'
	`, uid).Scan(&used)
	return used, err
}

func (s *Service) loadLargeSpacePage(ctx context.Context, uid string, activeCount int, nameClause, nameArg string, reqPage, limit int) ([]spaceReportRow, int, int, int, error) {
	if activeCount == 0 {
		return nil, 0, 1, 1, nil
	}
	if nameClause == "" {
		pages := max(1, (activeCount+limit-1)/limit)
		curPage := min(reqPage, pages)
		offset := int64(curPage-1) * int64(limit)
		rows, err := s.database.Query(ctx, `
			SELECT n.id, n.display_name, n.parent_id, n.version, n.etag, n.file_type,
			       n.size_bytes, n.updated_at, n.sha256
			FROM nodes n
			WHERE n.owner_id = ? AND n.kind = 'file' AND n.deleted_at IS NULL
			ORDER BY n.size_bytes DESC, n.updated_at DESC, n.id DESC
			LIMIT ? OFFSET ?
		`, uid, int64(limit), offset)
		if err != nil {
			return nil, 0, 1, 1, err
		}
		defer rows.Close()
		var out []spaceReportRow
		for rows.Next() {
			var r spaceReportRow
			var rawSHA string
			if err := rows.Scan(
				&r.item.ID, &r.item.DisplayName, &r.item.ParentID, &r.item.Version,
				&r.item.ETag, &r.item.FileType, &r.sizeBytes, &r.item.UpdatedAt, &rawSHA,
			); err != nil {
				return nil, 0, 1, 1, err
			}
			r.item.SizeBytes = domain.FormatBytesString(r.sizeBytes)
			r.item.HistoryBytes = "0"
			r.shaKey = strings.ToLower(strings.TrimSpace(rawSHA))
			out = append(out, r)
		}
		return out, activeCount, curPage, pages, rows.Err()
	}

	limit64 := int64(limit)
	reqPage64 := int64(reqPage)
	qRows, err := s.database.Query(ctx, `
		WITH filtered AS MATERIALIZED (
			SELECT n.id, n.display_name, n.parent_id, n.version, n.etag, n.file_type,
			       n.size_bytes, n.updated_at, n.sha256
			FROM nodes n
			WHERE n.owner_id = ? AND n.kind = 'file' AND n.deleted_at IS NULL AND `+nameClause+`
		),
		bounds AS (
			SELECT
				COUNT(*) AS total,
				CASE WHEN COUNT(*) = 0 THEN CAST(1 AS BIGINT) ELSE (COUNT(*) + CAST(? AS BIGINT) - 1) / CAST(? AS BIGINT) END AS pages
			FROM filtered
		),
		clamped AS (
			SELECT
				total,
				pages,
				CASE WHEN CAST(? AS BIGINT) < pages THEN CAST(? AS BIGINT) ELSE pages END AS page_no
			FROM bounds
		)
		SELECT 0 AS row_kind,
		       CAST('' AS TEXT) AS id, CAST('' AS TEXT) AS display_name, CAST('' AS TEXT) AS parent_id,
		       0 AS version, CAST('' AS TEXT) AS etag, CAST('' AS TEXT) AS file_type,
		       CAST(0 AS BIGINT) AS size_bytes, CAST('' AS TEXT) AS updated_at, CAST('' AS TEXT) AS sha256,
		       c.total, c.page_no, c.pages
		FROM clamped c
		UNION ALL
		SELECT 1 AS row_kind,
		       p.id, p.display_name, p.parent_id,
		       p.version, p.etag, p.file_type,
		       p.size_bytes, p.updated_at, p.sha256,
		       CAST(0 AS BIGINT) AS total, CAST(0 AS BIGINT) AS page_no, CAST(0 AS BIGINT) AS pages
		FROM (
			SELECT f.id, f.display_name, f.parent_id, f.version, f.etag, f.file_type,
			       f.size_bytes, f.updated_at, f.sha256
			FROM filtered f
			ORDER BY f.size_bytes DESC, f.updated_at DESC, f.id DESC
			LIMIT ? OFFSET (SELECT (page_no - 1) * CAST(? AS BIGINT) FROM clamped)
		) p
		ORDER BY row_kind ASC, size_bytes DESC, updated_at DESC, id DESC
	`, uid, nameArg, limit64, limit64, reqPage64, reqPage64, limit64, limit64)
	if err != nil {
		return nil, 0, 1, 1, err
	}
	defer qRows.Close()

	var (
		out     []spaceReportRow
		total   int
		curPage = 1
		pages   = 1
	)
	for qRows.Next() {
		var rowKind int
		var r spaceReportRow
		var rawSHA string
		var tot, pg, pgs int64
		if err := qRows.Scan(
			&rowKind,
			&r.item.ID, &r.item.DisplayName, &r.item.ParentID, &r.item.Version,
			&r.item.ETag, &r.item.FileType, &r.sizeBytes, &r.item.UpdatedAt, &rawSHA,
			&tot, &pg, &pgs,
		); err != nil {
			return nil, 0, 1, 1, err
		}
		if rowKind == 0 {
			total, curPage, pages = int(tot), int(pg), int(pgs)
			continue
		}
		r.item.SizeBytes = domain.FormatBytesString(r.sizeBytes)
		r.item.HistoryBytes = "0"
		r.shaKey = strings.ToLower(strings.TrimSpace(rawSHA))
		out = append(out, r)
	}
	return out, total, curPage, pages, qRows.Err()
}

func (s *Service) loadVersionsSpacePage(ctx context.Context, uid, nameClause, nameArg string, reqPage, limit int) (int64, []spaceReportRow, int, int, int, error) {
	filterWhere := "n.kind = 'file' AND n.deleted_at IS NULL"
	args := []any{uid}
	if nameClause != "" {
		filterWhere += " AND " + nameClause
		args = append(args, nameArg)
	}
	limit64 := int64(limit)
	reqPage64 := int64(reqPage)
	args = append(args, limit64, limit64, reqPage64, reqPage64, limit64, limit64)

	qRows, err := s.database.Query(ctx, `
		WITH hist_by_node AS MATERIALIZED (
			SELECT h.node_id, CAST(SUM(h.size_bytes) AS BIGINT) AS history_bytes
			FROM nodes n
			JOIN file_history h ON h.node_id = n.id
			WHERE n.owner_id = ? AND n.kind = 'file'
			GROUP BY h.node_id
		),
		hist_summary AS (
			SELECT CAST(COALESCE(SUM(history_bytes), 0) AS BIGINT) AS total_history_bytes
			FROM hist_by_node
		),
		filtered AS MATERIALIZED (
			SELECT n.id, n.display_name, n.parent_id, n.version, n.etag, n.file_type,
			       n.size_bytes, n.updated_at, n.sha256, hb.history_bytes
			FROM hist_by_node hb
			JOIN nodes n ON n.id = hb.node_id
			WHERE `+filterWhere+`
		),
		bounds AS (
			SELECT
				COUNT(*) AS total,
				CASE WHEN COUNT(*) = 0 THEN CAST(1 AS BIGINT) ELSE (COUNT(*) + CAST(? AS BIGINT) - 1) / CAST(? AS BIGINT) END AS pages
			FROM filtered
		),
		clamped AS (
			SELECT
				total,
				pages,
				CASE WHEN CAST(? AS BIGINT) < pages THEN CAST(? AS BIGINT) ELSE pages END AS page_no
			FROM bounds
		)
		SELECT 0 AS row_kind,
		       CAST('' AS TEXT) AS id, CAST('' AS TEXT) AS display_name, CAST('' AS TEXT) AS parent_id,
		       0 AS version, CAST('' AS TEXT) AS etag, CAST('' AS TEXT) AS file_type,
		       CAST(0 AS BIGINT) AS size_bytes, CAST('' AS TEXT) AS updated_at, CAST('' AS TEXT) AS sha256,
		       hs.total_history_bytes AS history_bytes,
		       c.total, c.page_no, c.pages
		FROM hist_summary hs CROSS JOIN clamped c
		UNION ALL
		SELECT 1 AS row_kind,
		       p.id, p.display_name, p.parent_id,
		       p.version, p.etag, p.file_type,
		       p.size_bytes, p.updated_at, p.sha256,
		       p.history_bytes,
		       CAST(0 AS BIGINT) AS total, CAST(0 AS BIGINT) AS page_no, CAST(0 AS BIGINT) AS pages
		FROM (
			SELECT f.id, f.display_name, f.parent_id, f.version, f.etag, f.file_type,
			       f.size_bytes, f.updated_at, f.sha256, f.history_bytes
			FROM filtered f
			ORDER BY f.history_bytes DESC, f.size_bytes DESC, f.updated_at DESC, f.id DESC
			LIMIT ? OFFSET (SELECT (page_no - 1) * CAST(? AS BIGINT) FROM clamped)
		) p
		ORDER BY row_kind ASC, history_bytes DESC, size_bytes DESC, updated_at DESC, id DESC
	`, args...)
	if err != nil {
		return 0, nil, 0, 1, 1, err
	}
	defer qRows.Close()

	var (
		historyTotal int64
		out          []spaceReportRow
		total        int
		curPage      = 1
		pages        = 1
	)
	for qRows.Next() {
		var rowKind int
		var r spaceReportRow
		var rawSHA string
		var histBytes, tot, pg, pgs int64
		if err := qRows.Scan(
			&rowKind,
			&r.item.ID, &r.item.DisplayName, &r.item.ParentID, &r.item.Version,
			&r.item.ETag, &r.item.FileType, &r.sizeBytes, &r.item.UpdatedAt, &rawSHA,
			&histBytes, &tot, &pg, &pgs,
		); err != nil {
			return 0, nil, 0, 1, 1, err
		}
		if rowKind == 0 {
			historyTotal = histBytes
			total, curPage, pages = int(tot), int(pg), int(pgs)
			continue
		}
		r.item.SizeBytes = domain.FormatBytesString(r.sizeBytes)
		r.item.HistoryBytes = domain.FormatBytesString(histBytes)
		r.shaKey = strings.ToLower(strings.TrimSpace(rawSHA))
		out = append(out, r)
	}
	return historyTotal, out, total, curPage, pages, qRows.Err()
}

func (s *Service) loadDuplicatesSpacePage(ctx context.Context, uid, nameClause, nameArg string, reqPage, limit int) (int, int64, []spaceReportRow, int, int, int, error) {
	filterWhere := ""
	args := []any{uid}
	if nameClause != "" {
		filterWhere = " WHERE " + nameClause
		args = append(args, nameArg)
	}
	limit64 := int64(limit)
	reqPage64 := int64(reqPage)
	args = append(args, limit64, limit64, reqPage64, reqPage64, limit64, limit64)

	// Partition thin rows by (size_bytes, sha_key) once so nodes is scanned a single time
	// and integer size comparison filters out non-matching groups first.
	qRows, err := s.database.Query(ctx, `
		WITH active_hashed AS (
			SELECT id, size_bytes, LOWER(TRIM(sha256)) AS sha_key
			FROM nodes
			WHERE owner_id = ?
			  AND kind = 'file'
			  AND deleted_at IS NULL
			  AND sha256 <> ''
			  AND TRIM(sha256) <> ''
		),
		ranked AS (
			SELECT
				id, size_bytes,
				COUNT(*) OVER (PARTITION BY size_bytes, sha_key) AS dup_count,
				MIN(id) OVER (PARTITION BY size_bytes, sha_key) AS dup_key
			FROM active_hashed
		),
		dup_members AS MATERIALIZED (
			SELECT id, size_bytes, dup_count, dup_key,
			       CAST((dup_count - 1) * size_bytes AS BIGINT) AS extra_bytes
			FROM ranked
			WHERE dup_count > 1
		),
		dup_summary AS (
			SELECT
				COUNT(*) AS dup_groups,
				CAST(COALESCE(SUM(extra_bytes), 0) AS BIGINT) AS dup_bytes
			FROM dup_members
			WHERE id = dup_key
		),
		filtered AS MATERIALIZED (
			SELECT n.id, n.display_name, n.parent_id, n.version, n.etag, n.file_type,
			       n.size_bytes, n.updated_at, d.dup_count, d.dup_key, d.extra_bytes
			FROM dup_members d
			JOIN nodes n ON n.id = d.id`+filterWhere+`
		),
		bounds AS (
			SELECT
				COUNT(*) AS total,
				CASE WHEN COUNT(*) = 0 THEN CAST(1 AS BIGINT) ELSE (COUNT(*) + CAST(? AS BIGINT) - 1) / CAST(? AS BIGINT) END AS pages
			FROM filtered
		),
		clamped AS (
			SELECT
				total,
				pages,
				CASE WHEN CAST(? AS BIGINT) < pages THEN CAST(? AS BIGINT) ELSE pages END AS page_no
			FROM bounds
		)
		SELECT 0 AS row_kind,
		       CAST('' AS TEXT) AS id, CAST('' AS TEXT) AS display_name, CAST('' AS TEXT) AS parent_id,
		       0 AS version, CAST('' AS TEXT) AS etag, CAST('' AS TEXT) AS file_type,
		       ds.dup_bytes AS size_bytes, CAST('' AS TEXT) AS updated_at,
		       ds.dup_groups AS dup_count, CAST('' AS TEXT) AS dup_key,
		       CAST(0 AS BIGINT) AS extra_bytes, 0 AS is_copy,
		       c.total, c.page_no, c.pages
		FROM dup_summary ds CROSS JOIN clamped c
		UNION ALL
		SELECT 1 AS row_kind,
		       p.id, p.display_name, p.parent_id,
		       p.version, p.etag, p.file_type,
		       p.size_bytes, p.updated_at,
		       p.dup_count, p.dup_key,
		       p.extra_bytes, p.is_copy,
		       CAST(0 AS BIGINT) AS total, CAST(0 AS BIGINT) AS page_no, CAST(0 AS BIGINT) AS pages
		FROM (
			SELECT f.id, f.display_name, f.parent_id, f.version, f.etag, f.file_type,
			       f.size_bytes, f.updated_at, f.dup_count, f.dup_key, f.extra_bytes,
			       CASE WHEN f.id = f.dup_key THEN 0 ELSE 1 END AS is_copy
			FROM filtered f
			ORDER BY f.extra_bytes DESC, f.size_bytes DESC, f.dup_count DESC, f.dup_key ASC,
			         is_copy ASC, f.updated_at DESC, f.id ASC
			LIMIT ? OFFSET (SELECT (page_no - 1) * CAST(? AS BIGINT) FROM clamped)
		) p
		ORDER BY row_kind ASC, extra_bytes DESC, size_bytes DESC, dup_count DESC, dup_key ASC,
		         is_copy ASC, updated_at DESC, id ASC
	`, args...)
	if err != nil {
		return 0, 0, nil, 0, 1, 1, err
	}
	defer qRows.Close()

	var (
		dupGroups int
		dupBytes  int64
		out       []spaceReportRow
		total     int
		curPage   = 1
		pages     = 1
	)
	for qRows.Next() {
		var rowKind, isCopy int
		var r spaceReportRow
		var dupCount, extraBytes, tot, pg, pgs int64
		if err := qRows.Scan(
			&rowKind,
			&r.item.ID, &r.item.DisplayName, &r.item.ParentID, &r.item.Version,
			&r.item.ETag, &r.item.FileType, &r.sizeBytes, &r.item.UpdatedAt,
			&dupCount, &r.item.DuplicateKey, &extraBytes, &isCopy, &tot, &pg, &pgs,
		); err != nil {
			return 0, 0, nil, 0, 1, 1, err
		}
		if rowKind == 0 {
			dupGroups = int(dupCount)
			dupBytes = r.sizeBytes
			total, curPage, pages = int(tot), int(pg), int(pgs)
			continue
		}
		r.item.SizeBytes = domain.FormatBytesString(r.sizeBytes)
		r.item.HistoryBytes = "0"
		r.item.DuplicateCount = int(dupCount)
		out = append(out, r)
	}
	return dupGroups, dupBytes, out, total, curPage, pages, qRows.Err()
}

func (s *Service) loadDuplicateSummaryAndPageMeta(ctx context.Context, uid string, pageRows []spaceReportRow) (int, int64, map[spaceDupKey]spaceDupMeta, error) {
	seen := make(map[string]struct{}, len(pageRows))
	shaArgs := make([]any, 0, len(pageRows))
	for _, r := range pageRows {
		if r.shaKey == "" {
			continue
		}
		if _, ok := seen[r.shaKey]; ok {
			continue
		}
		seen[r.shaKey] = struct{}{}
		shaArgs = append(shaArgs, r.shaKey)
	}

	if len(shaArgs) == 0 {
		var groups int
		var dupBytes int64
		err := s.database.QueryRow(ctx, `
			WITH dup_groups AS (
				SELECT size_bytes, COUNT(*) AS dup_count
				FROM nodes
				WHERE owner_id = ?
				  AND kind = 'file'
				  AND deleted_at IS NULL
				  AND sha256 <> ''
				  AND TRIM(sha256) <> ''
				GROUP BY size_bytes, LOWER(TRIM(sha256))
				HAVING COUNT(*) > 1
			)
			SELECT COUNT(*), CAST(COALESCE(SUM((dup_count - 1) * size_bytes), 0) AS BIGINT)
			FROM dup_groups
		`, uid).Scan(&groups, &dupBytes)
		return groups, dupBytes, nil, err
	}

	args := make([]any, 0, 1+len(shaArgs))
	args = append(args, uid)
	args = append(args, shaArgs...)

	qRows, err := s.database.Query(ctx, `
		WITH dup_groups AS MATERIALIZED (
			SELECT
				size_bytes,
				LOWER(TRIM(sha256)) AS sha_key,
				COUNT(*) AS dup_count,
				MIN(id) AS dup_key
			FROM nodes
			WHERE owner_id = ?
			  AND kind = 'file'
			  AND deleted_at IS NULL
			  AND sha256 <> ''
			  AND TRIM(sha256) <> ''
			GROUP BY size_bytes, LOWER(TRIM(sha256))
			HAVING COUNT(*) > 1
		)
		SELECT 0 AS row_kind, CAST('' AS TEXT) AS sha_key,
		       CAST(COALESCE(SUM((dup_count - 1) * size_bytes), 0) AS BIGINT) AS bytes_val,
		       COUNT(*) AS count_val, CAST('' AS TEXT) AS dup_key
		FROM dup_groups
		UNION ALL
		SELECT 1 AS row_kind, sha_key, size_bytes AS bytes_val, dup_count AS count_val, dup_key
		FROM dup_groups
		WHERE sha_key IN (`+placeholders(len(shaArgs))+`)
	`, args...)
	if err != nil {
		return 0, 0, nil, err
	}
	defer qRows.Close()

	var (
		groups   int
		dupBytes int64
		meta     = make(map[spaceDupKey]spaceDupMeta, len(shaArgs))
	)
	for qRows.Next() {
		var rowKind int
		var shaKey, dupKey string
		var bytesVal, countVal int64
		if err := qRows.Scan(&rowKind, &shaKey, &bytesVal, &countVal, &dupKey); err != nil {
			return 0, 0, nil, err
		}
		if rowKind == 0 {
			groups = int(countVal)
			dupBytes = bytesVal
			continue
		}
		meta[spaceDupKey{sha: shaKey, size: bytesVal}] = spaceDupMeta{
			count: int(countVal),
			key:   dupKey,
		}
	}
	return groups, dupBytes, meta, qRows.Err()
}

func applyDuplicateMeta(rows []spaceReportRow, dupMap map[spaceDupKey]spaceDupMeta) {
	if len(dupMap) == 0 {
		return
	}
	for i := range rows {
		if rows[i].shaKey == "" {
			continue
		}
		if m, ok := dupMap[spaceDupKey{sha: rows[i].shaKey, size: rows[i].sizeBytes}]; ok && m.count > 1 {
			rows[i].item.DuplicateCount = m.count
			rows[i].item.DuplicateKey = m.key
		}
	}
}

func (s *Service) enrichRowHistoryBytes(ctx context.Context, rows []spaceReportRow) error {
	args := make([]any, 0, len(rows))
	idxByID := make(map[string]int, len(rows))
	for i := range rows {
		id := rows[i].item.ID
		idxByID[id] = i
		args = append(args, id)
	}
	qRows, err := s.database.Query(ctx, `
		SELECT h.node_id, CAST(COALESCE(SUM(h.size_bytes), 0) AS BIGINT)
		FROM file_history h
		WHERE h.node_id IN (`+placeholders(len(args))+`)
		GROUP BY h.node_id
	`, args...)
	if err != nil {
		return err
	}
	defer qRows.Close()
	for qRows.Next() {
		var nodeID string
		var histBytes int64
		if err := qRows.Scan(&nodeID, &histBytes); err != nil {
			return err
		}
		if idx, ok := idxByID[nodeID]; ok {
			rows[idx].item.HistoryBytes = domain.FormatBytesString(histBytes)
		}
	}
	return qRows.Err()
}

func (s *Service) enrichRowParentNames(ctx context.Context, uid string, rows []spaceReportRow) error {
	parents := map[string]string{"root": "/", "": ""}
	args := []any{uid}
	for i := range rows {
		for _, id := range []string{rows[i].item.ParentID, rows[i].item.DuplicateKey} {
			if _, ok := parents[id]; !ok {
				parents[id] = ""
				args = append(args, id)
			}
		}
	}
	if len(args) > 1 {
		qRows, err := s.database.Query(ctx, `
			SELECT id, display_name
			FROM nodes
			WHERE owner_id = ? AND deleted_at IS NULL AND id IN (`+placeholders(len(args)-1)+`)
		`, args...)
		if err != nil {
			return err
		}
		defer qRows.Close()
		for qRows.Next() {
			var id, name string
			if err := qRows.Scan(&id, &name); err != nil {
				return err
			}
			parents[id] = name
		}
		if err := qRows.Err(); err != nil {
			return err
		}
	}
	for i := range rows {
		rows[i].item.ParentName = parents[rows[i].item.ParentID]
		rows[i].item.KeptName = parents[rows[i].item.DuplicateKey]
	}
	return nil
}

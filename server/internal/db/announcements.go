package db

import (
	"context"
	"time"
)

// Fixed precision keeps comparisons of UTC text timestamps chronological in both databases.
const AnnouncementTimeLayout = "2006-01-02T15:04:05.000000000Z"

type AnnouncementDTO struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Content   string  `json:"content"`
	Revision  int64   `json:"revision"`
	Pinned    bool    `json:"pinned"`
	Popup     bool    `json:"popup"`
	StartsAt  *string `json:"starts_at"`
	EndsAt    *string `json:"ends_at"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	ReadAt    *string `json:"read_at"`
}

type AnnouncementSummaryDTO struct {
	Unread       int              `json:"unread"`
	NextChangeAt *string          `json:"next_change_at"`
	Popup        *AnnouncementDTO `json:"popup"`
}

type AnnouncementPageDTO struct {
	Items        []AnnouncementDTO `json:"items"`
	Total        int               `json:"total"`
	TotalPages   int               `json:"total_pages"`
	Page         int               `json:"page"`
	Limit        int               `json:"limit"`
	Unread       int               `json:"unread"`
	NextChangeAt *string           `json:"next_change_at"`
}

func announcementGroups(q Reader, source string) string {
	var dialect Dialect
	switch v := q.(type) {
	case *DB:
		dialect = v.Dialect
	case *Tx:
		dialect = v.dialect
	}
	if dialect == DialectPostgres {
		return "SELECT json_array_elements_text(" + source + "::json)"
	}
	return "SELECT value FROM json_each(" + source + ")"
}

func (tx *Tx) ValidateAnnouncementGroups(ctx context.Context, groups string, count int) (bool, error) {
	var found int
	err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM groups WHERE id IN ("+announcementGroups(tx, "?")+")", groups).Scan(&found)
	return count == found, err
}

// Read the live group after RequireAuth has applied any expired benefits.
// Scheduled announcements participate in next_change_at, but not in the visible rows.
func announcementAudience(q Reader) string {
	groups := announcementGroups(q, "a.group_ids_json")
	return ` FROM announcements a JOIN users u ON u.id=? AND u.status='active'
        WHERE a.status='published' AND (a.ends_at IS NULL OR a.ends_at>?)
          AND (a.group_ids_json='[]' OR u.group_id IN (` + groups + `))`
}

func AnnouncementSummary(ctx context.Context, q Reader, uid string) (AnnouncementSummaryDTO, error) {
	p, err := announcementWindow(ctx, q, uid, 1, 1, true)
	summary := AnnouncementSummaryDTO{Unread: p.Unread, NextChangeAt: p.NextChangeAt}
	if len(p.Items) > 0 {
		summary.Popup = &p.Items[0]
	}
	return summary, err
}

func ListAnnouncements(ctx context.Context, q Reader, uid string, page, limit int) (AnnouncementPageDTO, error) {
	return announcementWindow(ctx, q, uid, page, limit, false)
}

// Compute totals and the selected page in one snapshot. Only fetch bodies for
// selected rows, including at most one unread popup for the notification poll.
func announcementWindow(ctx context.Context, q Reader, uid string, page, limit int, popupOnly bool) (AnnouncementPageDTO, error) {
	now := time.Now().UTC().Format(AnnouncementTimeLayout)
	p := AnnouncementPageDTO{Items: []AnnouncementDTO{}, Page: page, Limit: limit}
	filter := ""
	if popupOnly {
		filter = " AND popup=1 AND read_at IS NULL"
	}
	rows, err := q.Query(ctx, `WITH audience AS (
        SELECT a.id,a.pinned,a.popup,a.updated_at,
            CASE WHEN a.starts_at>? THEN 0 ELSE 1 END AS active,
            CASE WHEN a.starts_at>? THEN a.starts_at ELSE a.ends_at END AS change_at,
            (SELECT r.read_at FROM announcement_receipts r
             WHERE r.announcement_id=a.id AND r.revision=a.revision AND r.user_id=u.id) AS read_at`+
		announcementAudience(q)+`
    ), totals AS (
        SELECT COUNT(*) FILTER (WHERE active=1) AS total,
            COUNT(*) FILTER (WHERE active=1 AND read_at IS NULL) AS unread,
            MIN(change_at) AS next_change_at FROM audience
    ), selected AS (
        SELECT id,read_at FROM audience WHERE active=1`+filter+`
        ORDER BY pinned DESC,updated_at DESC,id DESC LIMIT ? OFFSET ?
    )
    SELECT t.total,t.unread,t.next_change_at,COALESCE(a.id,''),COALESCE(a.title,''),
        COALESCE(a.content,''),COALESCE(a.revision,0),COALESCE(a.pinned,0),COALESCE(a.popup,0),
        a.starts_at,a.ends_at,COALESCE(a.created_at,''),COALESCE(a.updated_at,''),s.read_at
    FROM totals t LEFT JOIN selected s ON TRUE LEFT JOIN announcements a ON a.id=s.id
    ORDER BY a.pinned DESC,a.updated_at DESC,a.id DESC`, now, now, uid, now, limit, int64(page-1)*int64(limit))
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AnnouncementDTO
		if err := rows.Scan(&p.Total, &p.Unread, &p.NextChangeAt, &a.ID, &a.Title, &a.Content, &a.Revision, &a.Pinned, &a.Popup,
			&a.StartsAt, &a.EndsAt, &a.CreatedAt, &a.UpdatedAt, &a.ReadAt); err != nil {
			return p, err
		}
		if a.ID != "" {
			p.Items = append(p.Items, a)
		}
	}
	p.TotalPages = (p.Total + limit - 1) / limit
	return p, rows.Err()
}

func (d *DB) ReadAnnouncement(ctx context.Context, uid, id string, revision int64) error {
	now := time.Now().UTC().Format(AnnouncementTimeLayout)
	// A retry must still be eligible, and must retain the first read time.
	return Changed(d.Exec(ctx, `INSERT INTO announcement_receipts(announcement_id,revision,user_id,read_at)
        SELECT a.id,a.revision,u.id,?`+announcementAudience(d)+`
          AND (a.starts_at IS NULL OR a.starts_at<=?) AND a.id=? AND a.revision=?
        ON CONFLICT(announcement_id,revision,user_id) DO UPDATE SET read_at=announcement_receipts.read_at`,
		now, uid, now, now, id, revision))
}

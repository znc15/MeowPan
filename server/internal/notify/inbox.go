package notify

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const legacyInboxScope = "notifications:seq:desc"

type event struct {
	ShareID     string  `json:"share_id,omitempty"`
	FileID      string  `json:"file_id,omitempty"`
	Seq         int     `json:"id,string"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Detail      string  `json:"detail"`
	UploadCount int     `json:"upload_count,omitempty"`
	ReportID    string  `json:"report_id,omitempty"`
	Occurred    string  `json:"occurred_at"`
	Read        *string `json:"read_at"`
}

var titles = map[string]string{
	"share.submitted":      "收到新投稿",
	"report.reviewed":      "分享处理结果",
	"appeal.reviewed":      "申诉处理结果",
	"file.uploaded":        "文件上传完成",
	"offline.succeeded":    "离线下载完成",
	"offline.failed":       "离线下载失败",
	"membership.expiring":  "会员即将到期",
	"auth.login":           "新设备登录",
	"oauth.login":          "第三方账号登录",
	"auth.password_change": "登录密码已修改",
	"auth.identity_unlink": "第三方账号已解绑",
	"oauth.bind":           "已绑定第三方账号",
	"totp.verify":          "已开启两步验证",
	"totp.disable":         "已关闭两步验证",
	"token.create":         "已创建 API 令牌",
	"email.failed":         "邮件投递失败",
	"webhook.failed":       "Webhook 投递失败",
}

var categoryTypes = map[string]string{
	"uploads":    "('file.uploaded')",
	"tasks":      "('offline.succeeded','offline.failed')",
	"shares":     "('share.submitted','report.reviewed','appeal.reviewed')",
	"account":    "('auth.login','oauth.login','auth.password_change','auth.identity_unlink','oauth.bind','totp.verify','totp.disable','token.create')",
	"membership": "('membership.expiring')",
	"delivery":   "('email.failed','webhook.failed')",
}

// Deduplicate before applying the cursor so earlier members never reappear on later pages.
const latestBatchFilter = `(e.upload_batch_id IS NULL OR e.event_type<>'file.uploaded' OR NOT EXISTS (
	SELECT 1 FROM notify_events newer
	WHERE newer.user_id=e.user_id
	  AND newer.upload_batch_id=e.upload_batch_id
	  AND newer.upload_batch_id IS NOT NULL
	  AND newer.event_type='file.uploaded'
	  AND newer.seq>e.seq
))`

const ownedFileIDExpr = `CASE WHEN p.event_type='file.uploaded' AND p.resource_id<>'' AND EXISTS (
	SELECT 1 FROM nodes n
	WHERE n.id=p.resource_id AND n.owner_id=p.user_id AND n.kind='file' AND n.deleted_at IS NULL
) THEN p.resource_id ELSE '' END`

func parseSeq(raw string) (int, bool) {
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= 1 && strconv.Itoa(n) == raw
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	q := r.URL.Query()
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			httpwrap.WriteError(w, r, invalid("每页可读取 1 至 100 条通知"))
			return
		}
		limit = n
	}

	var scope, stmt string
	var args []any
	if q.Has("batch") {
		if q.Has("category") || q.Has("unread") {
			httpwrap.WriteError(w, r, invalid("查看批次明细时请清除分类和未读筛选"))
			return
		}
		batchSeq, ok := parseSeq(q.Get("batch"))
		if !ok {
			httpwrap.WriteError(w, r, invalid("通知编号无效"))
			return
		}
		scope = "notifications:batch:desc:" + strconv.Itoa(batchSeq)
		before, apiErr := httpwrap.DecodeCursor(s.cfg.CursorSecret, q.Get("cursor"), uid, scope)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		var batchKey string
		err := s.db.QueryRow(ctx, `SELECT upload_batch_id FROM notify_events
			WHERE user_id=? AND seq=? AND event_type='file.uploaded' AND upload_batch_id IS NOT NULL`, uid, batchSeq).Scan(&batchKey)
		if errors.Is(err, sql.ErrNoRows) {
			httpwrap.WriteError(w, r, domain.NewAPIError(404, domain.CodeResourceNotFound, "记录不存在", false))
			return
		}
		if err != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		inner := `SELECT e.seq,e.user_id,e.event_type,e.resource_id,e.detail,e.occurred_at,e.read_at
			FROM notify_events e
			WHERE e.user_id=? AND e.upload_batch_id=? AND e.upload_batch_id IS NOT NULL
			  AND e.event_type='file.uploaded' AND e.seq<=?`
		args = []any{uid, batchKey, batchSeq}
		if before > 0 {
			inner += " AND e.seq<?"
			args = append(args, before)
		}
		args = append(args, limit+1)
		stmt = `SELECT p.seq,p.event_type,p.detail,p.occurred_at,p.read_at,CAST('' AS TEXT),CAST('' AS TEXT),0,` + ownedFileIDExpr + `
			FROM (` + inner + ` ORDER BY e.seq DESC LIMIT ?) p ORDER BY p.seq DESC`
	} else {
		var category, catSQL string
		if q.Has("category") {
			category = q.Get("category")
			var ok bool
			catSQL, ok = categoryTypes[category]
			if !ok {
				httpwrap.WriteError(w, r, invalid("通知分类无效"))
				return
			}
		}
		unreadOnly := false
		if q.Has("unread") {
			if q.Get("unread") != "1" {
				httpwrap.WriteError(w, r, invalid("未读筛选参数无效"))
				return
			}
			unreadOnly = true
		}
		// Preserve the legacy scope string for unfiltered inbox cursors.
		scope = legacyInboxScope
		if category != "" || unreadOnly {
			scope += ":" + category + ":" + q.Get("unread")
		}
		before, apiErr := httpwrap.DecodeCursor(s.cfg.CursorSecret, q.Get("cursor"), uid, scope)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		inner := `SELECT e.seq,e.user_id,e.event_type,e.resource_id,e.detail,e.occurred_at,e.read_at,e.upload_batch_id
			FROM notify_events e WHERE e.user_id=?`
		args = []any{uid}
		if catSQL != "" {
			inner += " AND e.event_type IN " + catSQL
		}
		withBatches := category == "" || category == "uploads"
		if withBatches {
			inner += " AND " + latestBatchFilter
		}
		if unreadOnly {
			inner += " AND e.read_at IS NULL"
		}
		if before > 0 {
			inner += " AND e.seq<?"
			args = append(args, before)
		}
		args = append(args, limit+1)
		batchCountExpr := "0"
		fileIDExpr := "CAST('' AS TEXT)"
		if withBatches {
			batchCountExpr = `CASE WHEN p.event_type='file.uploaded' AND p.upload_batch_id IS NOT NULL THEN (
				SELECT COUNT(*) FROM notify_events g
				WHERE g.user_id=p.user_id
				  AND g.upload_batch_id=p.upload_batch_id
				  AND g.upload_batch_id IS NOT NULL
				  AND g.event_type='file.uploaded'
				  AND g.seq<=p.seq
			) ELSE 0 END`
			fileIDExpr = ownedFileIDExpr
		}
		stmt = `SELECT p.seq,p.event_type,p.detail,p.occurred_at,p.read_at,
			CASE WHEN p.event_type IN ('report.reviewed','appeal.reviewed') THEN p.resource_id ELSE '' END,
			CASE WHEN p.event_type='share.submitted' THEN p.resource_id ELSE '' END,
			` + batchCountExpr + `,
			` + fileIDExpr + `
			FROM (` + inner + ` ORDER BY e.seq DESC LIMIT ?) p ORDER BY p.seq DESC`
	}

	rows, err := s.db.Query(ctx, stmt, args...)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	defer rows.Close()
	items := []event{}
	var page domain.PageMeta
	for rows.Next() {
		if len(items) == limit {
			token := httpwrap.EncodeCursor(s.cfg.CursorSecret, uid, scope, items[limit-1].Seq)
			page = domain.PageMeta{HasMore: true, NextCursor: &token}
			break
		}
		var e event
		var batchCount int
		if err = rows.Scan(&e.Seq, &e.Type, &e.Detail, &e.Occurred, &e.Read, &e.ReportID, &e.ShareID, &batchCount, &e.FileID); err != nil {
			httpwrap.WriteError(w, r, nil)
			return
		}
		if batchCount > 1 {
			e.UploadCount = batchCount
			e.FileID = ""
		}
		e.Title = titles[e.Type]
		items = append(items, e)
	}
	if rows.Err() != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	httpwrap.WriteList(w, r, 200, items, page)
}

// The bell refreshes during uploads. Check for a newer event once per unread
// batch, rather than looking up the same batch for every completed file.
const unreadInboxQuery = `SELECT
	(SELECT COUNT(*) FROM notify_events
	 WHERE user_id=? AND read_at IS NULL AND upload_batch_id IS NULL) +
	(SELECT COUNT(*) FROM (
		SELECT user_id,upload_batch_id,MAX(seq) AS seq
		FROM notify_events
		WHERE user_id=? AND read_at IS NULL AND upload_batch_id IS NOT NULL
		GROUP BY user_id,upload_batch_id
	) b WHERE NOT EXISTS (
		SELECT 1 FROM notify_events newer
		WHERE newer.user_id=b.user_id AND newer.upload_batch_id=b.upload_batch_id
		  AND newer.seq>b.seq
	))`

func (s *Service) unread(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var count int
	err := s.db.QueryRow(ctx, unreadInboxQuery, uid, uid).Scan(&count)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"unread": count}
	if r.URL.Query().Get("announcements") == "1" {
		summary, err := db.AnnouncementSummary(ctx, s.db, uid)
		if err != nil {
			return nil, err
		}
		result["announcements"] = summary
		result["server_time"] = domain.NowUTC()
	}
	return result, nil
}

func (s *Service) markRead(r *http.Request) (any, error) {
	var in struct {
		ID       string   `json:"id"`
		IDs      []string `json:"ids"`
		Through  string   `json:"through"`
		Category string   `json:"category"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	modes := 0
	if in.ID != "" {
		modes++
	}
	if in.IDs != nil {
		modes++
	}
	if in.Through != "" {
		modes++
	}
	if modes != 1 {
		return nil, invalid("请选择要标记的通知或全部标为已读")
	}
	var catSQL string
	if in.Category != "" {
		if in.Through == "" {
			return nil, invalid("仅全部已读支持按分类标记")
		}
		var ok bool
		catSQL, ok = categoryTypes[in.Category]
		if !ok {
			return nil, invalid("通知分类无效")
		}
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	if in.Through != "" {
		seq, ok := parseSeq(in.Through)
		if !ok {
			return nil, invalid("通知编号无效")
		}
		return nil, s.markReadThrough(ctx, uid, seq, catSQL)
	}
	rawIDs := in.IDs
	if in.ID != "" {
		rawIDs = []string{in.ID}
	}
	if len(rawIDs) < 1 || len(rawIDs) > 100 {
		return nil, invalid("每次可标记 1 至 100 条通知")
	}
	seqs := make([]int, 0, len(rawIDs))
	seen := make(map[int]struct{}, len(rawIDs))
	for _, raw := range rawIDs {
		seq, ok := parseSeq(raw)
		if !ok {
			return nil, invalid("通知编号无效")
		}
		if _, dup := seen[seq]; !dup {
			seen[seq] = struct{}{}
			seqs = append(seqs, seq)
		}
	}
	return nil, s.markReadIDs(ctx, uid, seqs)
}

func (s *Service) markReadThrough(ctx context.Context, uid string, seq int, catSQL string) error {
	return s.db.WithTx(ctx, func(tx *db.Tx) error {
		var exists int
		if err := tx.QueryRow(ctx, "SELECT 1 FROM notify_events WHERE user_id=? AND seq=?", uid, seq).Scan(&exists); err != nil {
			return err
		}
		stmt := "UPDATE notify_events SET read_at=? WHERE user_id=? AND seq<=? AND read_at IS NULL"
		if catSQL != "" {
			stmt += " AND event_type IN " + catSQL
		}
		_, err := tx.Exec(ctx, stmt, domain.NowUTC(), uid, seq)
		return err
	})
}

func (s *Service) markReadIDs(ctx context.Context, uid string, seqs []int) error {
	return s.db.WithTx(ctx, func(tx *db.Tx) error {
		in := strings.TrimSuffix(strings.Repeat("?,", len(seqs)), ",")
		checkArgs := make([]any, 0, len(seqs)+1)
		checkArgs = append(checkArgs, uid)
		for _, seq := range seqs {
			checkArgs = append(checkArgs, seq)
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM notify_events WHERE user_id=? AND seq IN ("+in+")", checkArgs...).Scan(&count); err != nil {
			return err
		}
		if count != len(seqs) {
			return sql.ErrNoRows
		}
		// Match the at-most-100 selected boundaries directly. Expanding them into
		// all member sequences first makes a large batch join against itself.
		_, err := tx.Exec(ctx, `WITH selected AS (
			SELECT seq, upload_batch_id FROM notify_events WHERE user_id=? AND seq IN (`+in+`)
		)
		UPDATE notify_events SET read_at=?
		WHERE user_id=? AND read_at IS NULL AND (
			seq IN (SELECT seq FROM selected)
			OR (upload_batch_id IS NOT NULL AND EXISTS (
				SELECT 1 FROM selected s
				WHERE s.upload_batch_id=notify_events.upload_batch_id AND s.seq>=notify_events.seq
			))
		)`, append(checkArgs, domain.NowUTC(), uid)...)
		return err
	})
}

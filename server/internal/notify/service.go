// Package notify delivers personal inbox events to explicitly subscribed channels.
package notify

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type Service struct {
	db     *db.DB
	cfg    *config.Config
	auth   domain.AuthService
	mail   mailer
	client *http.Client
}

func NewService(database *db.DB, cfg *config.Config, authSvc domain.AuthService) *Service {
	return &Service{db: database, cfg: cfg, auth: authSvc, mail: mailer{cfg: cfg}, client: webhookClient()}
}

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	session := func(next http.Handler) http.Handler {
		return s.auth.RequireAuth(s.auth.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := domain.PrincipalFromContext(r.Context())
			if p.TokenScope != "" || p.SessionID == "" {
				httpwrap.WriteError(w, r, domain.NewAPIError(403, domain.CodePermissionDenied, "请使用登录会话", false))
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})))
	}
	endpoint := func(status int, fn func(*http.Request) (any, error)) http.Handler {
		return session(httpwrap.Endpoint(status, fn))
	}
	mux.Handle("GET /api/v1/notifications", session(http.HandlerFunc(s.list)))
	mux.Handle("GET /api/v1/notifications/unread", endpoint(200, s.unread))
	mux.Handle("PUT /api/v1/notifications/read", endpoint(204, s.markRead))
	mux.Handle("GET /api/v1/notifications/subscriptions", endpoint(200, s.subscriptions))
	mux.Handle("POST /api/v1/notifications/email/code", endpoint(204, s.sendCode))
	mux.Handle("PUT /api/v1/notifications/email", endpoint(204, s.confirmEmail))
	mux.Handle("DELETE /api/v1/notifications/email", endpoint(204, s.unsubscribe("email")))
	mux.Handle("POST /api/v1/notifications/webhook", endpoint(201, s.createWebhook))
	mux.Handle("POST /api/v1/notifications/webhook/rotate", endpoint(200, s.rotateWebhook))
	mux.Handle("DELETE /api/v1/notifications/webhook", endpoint(204, s.unsubscribe("webhook")))
}

func invalid(message string) *domain.APIError {
	return domain.NewAPIError(400, domain.CodeInvalidArgument, message, false)
}

type event struct {
	ShareID  string  `json:"share_id,omitempty"`
	Seq      int     `json:"id,string"`
	Type     string  `json:"type"`
	Title    string  `json:"title"`
	Detail   string  `json:"detail"`
	ReportID string  `json:"report_id,omitempty"`
	Occurred string  `json:"occurred_at"`
	Read     *string `json:"read_at"`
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
	// Use the last sequence as the cursor boundary, so a new arrival cannot shift later pages.
	before, apiErr := httpwrap.DecodeCursor(s.cfg.CursorSecret, q.Get("cursor"), uid, "notifications:seq:desc")
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	stmt := `SELECT seq,event_type,detail,occurred_at,read_at,
		CASE WHEN event_type IN ('report.reviewed','appeal.reviewed') THEN resource_id ELSE '' END,
		CASE WHEN event_type='share.submitted' THEN resource_id ELSE '' END
		FROM notify_events WHERE user_id=?`
	args := []any{uid}
	if before > 0 {
		stmt += " AND seq<?"
		args = append(args, before)
	}
	rows, err := s.db.Query(ctx, stmt+" ORDER BY seq DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		httpwrap.WriteError(w, r, nil)
		return
	}
	defer rows.Close()
	items := []event{}
	var page domain.PageMeta
	for rows.Next() {
		if len(items) == limit {
			token := httpwrap.EncodeCursor(s.cfg.CursorSecret, uid, "notifications:seq:desc", items[limit-1].Seq)
			page = domain.PageMeta{HasMore: true, NextCursor: &token}
			break
		}
		var e event
		if err = rows.Scan(&e.Seq, &e.Type, &e.Detail, &e.Occurred, &e.Read, &e.ReportID, &e.ShareID); err != nil {
			httpwrap.WriteError(w, r, nil)
			return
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

func (s *Service) unread(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	var count int
	if err := s.db.QueryRow(ctx, "SELECT COUNT(*) FROM notify_events WHERE user_id=? AND read_at IS NULL", uid).Scan(&count); err != nil {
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
		ID      string `json:"id"`
		Through string `json:"through"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	if (in.ID == "") == (in.Through == "") {
		return nil, invalid("请选择一条通知或全部标为已读")
	}
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	raw := in.ID
	if in.Through != "" {
		raw = in.Through
	}
	seq, e := strconv.Atoi(raw)
	if e != nil || seq < 1 || strconv.Itoa(seq) != raw {
		return nil, invalid("通知编号无效")
	}
	stmt := "UPDATE notify_events SET read_at=COALESCE(read_at,?) WHERE user_id=? AND seq=?"
	args := []any{domain.NowUTC(), uid, seq}
	if in.Through != "" {
		// Always match the boundary, including retries after all older items are already read.
		args = []any{domain.NowUTC(), uid, seq, uid, seq}
		stmt = `UPDATE notify_events SET read_at=COALESCE(read_at,?)
 WHERE user_id=? AND (read_at IS NULL OR seq=?) AND seq<=(SELECT seq FROM notify_events WHERE user_id=? AND seq=?)`
	}
	res, e := s.db.Exec(ctx, stmt, args...)
	if e != nil {
		return nil, e
	}
	n, e := res.RowsAffected()
	if e == nil && n == 0 {
		return nil, sql.ErrNoRows
	}
	return nil, e
}

func audit(ctx context.Context, tx *db.Tx, action string) error {
	p := domain.PrincipalFromContext(ctx)
	return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Action: "notify." + action, ActorID: p.UserID, ActorRole: p.Role, TargetType: "user", TargetID: p.UserID, RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx)})
}

func (s *Service) subscriptions(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	var email, hook string
	err := s.db.QueryRow(ctx, `SELECT
 COALESCE(MAX(CASE WHEN channel='email' THEN destination END),''),
 COALESCE(MAX(CASE WHEN channel='webhook' THEN destination END),'')
 FROM notify_subscriptions WHERE user_id=?`, p.UserID).Scan(&email, &hook)
	if err != nil {
		return nil, err
	}
	var uploads, tasks, membership, security bool
	if err = s.db.QueryRow(ctx, "SELECT uploads,tasks,membership,security_alerts FROM notify_recipients WHERE id=?", p.UserID).Scan(&uploads, &tasks, &membership, &security); err != nil {
		return nil, err
	}
	smtp, err := db.Registration(ctx, s.db)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"email": p.Email, "email_available": mailAvailable(smtp, p.Email),
		"email_subscribed": email != "" && email == p.Email, "webhook_host": hook,
		"topics": map[string]bool{"uploads": uploads, "tasks": tasks, "membership": membership, "security": security},
	}, nil
}

func (s *Service) unsubscribe(channel string) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		ctx := r.Context()
		uid := domain.PrincipalFromContext(ctx).UserID
		return nil, s.db.WithTx(ctx, func(tx *db.Tx) error {
			if channel == "email" {
				if _, err := tx.Exec(ctx, "DELETE FROM notify_codes WHERE user_id=?", uid); err != nil {
					return err
				}
			}
			res, err := tx.Exec(ctx, "DELETE FROM notify_subscriptions WHERE user_id=? AND channel=?", uid, channel)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
			return audit(ctx, tx, channel+".remove")
		})
	}
}

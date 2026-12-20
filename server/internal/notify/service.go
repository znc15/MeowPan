// Package notify delivers personal inbox events to explicitly subscribed channels.
package notify

import (
	"context"
	"net/http"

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

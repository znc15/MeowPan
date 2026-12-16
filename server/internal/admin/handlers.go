package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func respond(status int, fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		data, err := fn(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if status == http.StatusNoContent {
			httpwrap.WriteNoContent(w, r)
			return
		}
		httpwrap.WriteJSON(w, r, status, data)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *domain.APIError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, sql.ErrNoRows):
		ae = domain.NewAPIError(404, domain.CodeResourceNotFound, "记录不存在", false)
	case isUniqueConstraintError(err):
		ae = domain.NewAPIError(409, domain.CodeNameConflict, "名称或唯一标识已被使用", false)
	case isForeignKeyConstraintError(err):
		ae = conflict("记录仍被引用，请先移除关联")
	default:
		ae = domain.NewAPIError(500, domain.CodeInternalError, "管理操作失败", true)
	}
	httpwrap.WriteError(w, r, ae)
}

func invalid(field, msg string) *domain.APIError {
	e := domain.NewAPIError(400, domain.CodeInvalidArgument, msg, false)
	e.FieldErrors = map[string]string{field: msg}
	return e
}
func conflict(msg string) *domain.APIError {
	return domain.NewAPIError(409, domain.CodeInvalidArgument, msg, false)
}

// Serialize policy switches and last-admin checks with registration, across API instances.
// SQLite already serializes writers in WithTx. Never perform remote I/O in fn.
func (s *Service) mutate(r *http.Request, action, target, id string, fn func(*db.Tx) error) error {
	ctx := r.Context()
	actor := domain.PrincipalFromContext(ctx)
	return s.db.WithTx(ctx, func(tx *db.Tx) error {
		if s.db.Dialect == db.DialectPostgres {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(77656977)`); err != nil {
				return err
			}
		}
		var role, status string
		err := tx.QueryRow(ctx, "SELECT role,status FROM users WHERE id=?", actor.UserID).Scan(&role, &status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if role != domain.RoleAdmin || status != "active" {
			return domain.NewAPIError(403, domain.CodePermissionDenied, "管理员权限已失效", false)
		}
		if err := fn(tx); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Service: "admin", Action: "admin." + action, ActorID: actor.UserID, ActorRole: role, TargetType: target, TargetID: id, RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx)})
	})
}

func (s *Service) lock(query string) string {
	if s.db.Dialect == db.DialectPostgres {
		return query + " FOR UPDATE"
	}
	return query
}

// Byte inputs accept decimal strings and integer JSON numbers, never float64.
func bytesValue(raw json.RawMessage, field string, fallback int64) (int64, error) {
	if len(raw) == 0 {
		return fallback, nil
	}
	t := string(raw)
	if raw[0] == '"' {
		if err := json.Unmarshal(raw, &t); err != nil {
			return 0, invalid(field, "字节数格式无效")
		}
	}
	n, err := strconv.ParseUint(t, 10, 63)
	if err != nil {
		return 0, invalid(field, "请输入非负十进制整数字节数")
	}
	return int64(n), nil
}

func apply[T any](dest *T, v *T) {
	if v != nil {
		*dest = *v
	}
}

type scanner interface{ Scan(...any) error }

func collect[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

type filters struct {
	clauses []string
	args    []any
}

func (f *filters) add(clause string, args ...any) {
	f.clauses = append(f.clauses, clause)
	f.args = append(f.args, args...)
}
func (f *filters) where() string {
	if len(f.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.clauses, " AND ")
}
func (f *filters) equal(column, value string) {
	if value != "" {
		f.add(column+" = ?", value)
	}
}
func (f *filters) search(q string, columns ...string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	q = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q)
	terms := []string{}
	for _, col := range columns {
		terms = append(terms, "LOWER("+col+") LIKE LOWER(?) ESCAPE '!'")
		f.args = append(f.args, "%"+q+"%")
	}
	f.clauses = append(f.clauses, "("+strings.Join(terms, " OR ")+")")
}

type page[T any] struct {
	Items      []T `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	TotalPages int `json:"total_pages"`
}

// base is a projection with explicitly named and allowlisted columns. Bind every filter value.
func paginate[T any](ctx context.Context, q db.Reader, r *http.Request, base string, f filters, defaultSort string, sorts map[string]string, scan func(scanner) (T, error)) (*page[T], error) {
	params := r.URL.Query()
	p := page[T]{Page: 1, Limit: 20}
	for key, dst := range map[string]*int{"page": &p.Page, "limit": &p.Limit} {
		if v := params.Get(key); v != "" {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n < 1 {
				return nil, invalid(key, "请输入正整数")
			}
			*dst = int(n)
		}
	}
	p.Limit = min(p.Limit, 100)
	sort := defaultSort
	if name := params.Get("sort"); name != "" {
		sort = sorts[name]
		if sort == "" {
			return nil, invalid("sort", "排序字段无效")
		}
	}
	order := strings.ToUpper(params.Get("order"))
	if order == "" {
		order = "DESC"
	}
	if order != "DESC" && order != "ASC" {
		return nil, invalid("order", "排序方向无效")
	}
	query := " FROM (" + base + ") listing" + f.where()
	if err := q.QueryRow(ctx, "SELECT COUNT(*)"+query, f.args...).Scan(&p.Total); err != nil {
		return nil, err
	}
	p.TotalPages = (p.Total + p.Limit - 1) / p.Limit
	rows, err := q.Query(ctx, "SELECT *"+query+" ORDER BY "+sort+" "+order+", id "+order+" LIMIT ? OFFSET ?", append(f.args, p.Limit, int64(p.Page-1)*int64(p.Limit))...)
	if err != nil {
		return nil, err
	}
	p.Items, err = collect(rows, scan)
	return &p, err
}

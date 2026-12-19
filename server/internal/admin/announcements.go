package admin

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) registerAnnouncements(mux *http.ServeMux, secure func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/v1/announcements", s.authSvc.RequireAuth(respond(200, s.memberAnnouncements)))
	mux.Handle("POST /api/v1/announcements/{id}/read", s.authSvc.RequireAuth(s.authSvc.RequireCSRF(respond(204, s.confirmAnnouncement))))
	mux.Handle("GET /api/v1/admin/announcements", secure(respond(200, s.listAnnouncements)))
	mux.Handle("GET /api/v1/admin/announcements/{id}", secure(respond(200, s.getAnnouncement)))
	mux.Handle("POST /api/v1/admin/announcements", secure(respond(201, s.saveAnnouncement)))
	mux.Handle("PATCH /api/v1/admin/announcements/{id}", secure(respond(200, s.saveAnnouncement)))
	mux.Handle("DELETE /api/v1/admin/announcements/{id}", secure(respond(204, s.deleteAnnouncement)))
}

func (s *Service) memberAnnouncements(r *http.Request) (any, error) {
	p, err := httpwrap.ParseListPage(r)
	if err != nil {
		return nil, err
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	return db.ListAnnouncements(r.Context(), s.db, uid, p.Page, p.Limit)
}

func (s *Service) confirmAnnouncement(r *http.Request) (any, error) {
	var in struct {
		Revision int64 `json:"revision"`
	}
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	if in.Revision < 1 {
		return nil, invalid("revision", "缺少公告版本")
	}
	uid := domain.PrincipalFromContext(r.Context()).UserID
	return nil, s.db.ReadAnnouncement(r.Context(), uid, r.PathValue("id"), in.Revision)
}

type announcement struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	GroupIDs  []string `json:"group_ids"`
	Status    string   `json:"status"`
	State     string   `json:"state"`
	Revision  int64    `json:"revision"`
	Pinned    bool     `json:"pinned"`
	Popup     bool     `json:"popup"`
	StartsAt  *string  `json:"starts_at"`
	EndsAt    *string  `json:"ends_at"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
	ReadCount int      `json:"read_count"`
}

const announcementQuery = `SELECT a.id,a.title,a.content,a.group_ids_json,a.status,a.revision,
    a.pinned,a.popup,a.starts_at,a.ends_at,a.created_at,a.updated_at,
    (SELECT COUNT(*) FROM announcement_receipts r WHERE r.announcement_id=a.id AND r.revision=a.revision) AS read_count
    FROM announcements a`

func (a *announcement) setState(now string) {
	a.State = a.Status
	if a.Status == "published" {
		switch {
		case a.StartsAt != nil && *a.StartsAt > now:
			a.State = "scheduled"
		case a.EndsAt != nil && *a.EndsAt <= now:
			a.State = "expired"
		default:
			a.State = "active"
		}
	}
}

func scanAnnouncement(now string) func(scanner) (announcement, error) {
	return func(row scanner) (announcement, error) {
		var a announcement
		var groups string
		if err := row.Scan(&a.ID, &a.Title, &a.Content, &groups, &a.Status, &a.Revision, &a.Pinned, &a.Popup,
			&a.StartsAt, &a.EndsAt, &a.CreatedAt, &a.UpdatedAt, &a.ReadCount); err != nil {
			return a, err
		}
		a.setState(now)
		err := json.Unmarshal([]byte(groups), &a.GroupIDs)
		return a, err
	}
}

func (s *Service) listAnnouncements(r *http.Request) (any, error) {
	now := time.Now().UTC().Format(db.AnnouncementTimeLayout)
	params := r.URL.Query()
	var f filters
	f.search(params.Get("q"), "title", "content")
	switch status := params.Get("status"); status {
	case "", "draft", "published", "withdrawn":
		f.equal("status", status)
	case "scheduled":
		f.add("status='published' AND starts_at>?", now)
	case "active":
		f.add("status='published' AND (starts_at IS NULL OR starts_at<=?) AND (ends_at IS NULL OR ends_at>?)", now, now)
	case "expired":
		f.add("status='published' AND ends_at<=?", now)
	default:
		return nil, invalid("status", "公告状态无效")
	}
	return paginate(r.Context(), s.db, r, announcementQuery, f, "updated_at", nil, scanAnnouncement(now))
}

func (s *Service) getAnnouncement(r *http.Request) (any, error) {
	return scanAnnouncement(time.Now().UTC().Format(db.AnnouncementTimeLayout))(
		s.db.QueryRow(r.Context(), announcementQuery+" WHERE a.id=?", r.PathValue("id")))
}

type announcementChange struct {
	Revision int64           `json:"revision"`
	Title    *string         `json:"title"`
	Content  *string         `json:"content"`
	GroupIDs []string        `json:"group_ids"`
	Status   *string         `json:"status"`
	Pinned   *bool           `json:"pinned"`
	Popup    *bool           `json:"popup"`
	StartsAt json.RawMessage `json:"starts_at"`
	EndsAt   json.RawMessage `json:"ends_at"`
}

func announcementDate(raw json.RawMessage, dst **string, field string) error {
	if len(raw) == 0 {
		return nil
	}
	if string(raw) == "null" {
		*dst = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(raw, &t); err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return invalid(field, "请填写有效的 RFC 3339 时间")
	}
	value := t.UTC().Format(db.AnnouncementTimeLayout)
	*dst = &value
	return nil
}

var announcementTag = regexp.MustCompile(`</?[a-zA-Z][^<>]*>|<!--`)

func (a *announcement) edit(in announcementChange) error {
	apply(&a.Title, in.Title)
	apply(&a.Content, in.Content)
	apply(&a.Status, in.Status)
	apply(&a.Pinned, in.Pinned)
	apply(&a.Popup, in.Popup)
	a.Title = strings.TrimSpace(a.Title)
	a.Content = strings.TrimSpace(a.Content)
	if a.Title == "" || utf8.RuneCountInString(a.Title) > 120 || strings.ContainsAny(a.Title, "\r\n") {
		return invalid("title", "请输入 1 至 120 字的单行标题")
	}
	if a.Content == "" || utf8.RuneCountInString(a.Content) > 10000 {
		return invalid("content", "请输入 1 至 10000 字的正文")
	}
	for field, value := range map[string]string{"title": a.Title, "content": a.Content} {
		if announcementTag.MatchString(value) || strings.ContainsRune(value, 0) {
			return invalid(field, "请使用纯文本，移除 HTML 标签或无效字符")
		}
	}
	switch a.Status {
	case "draft", "published", "withdrawn":
	default:
		return invalid("status", "公告状态无效")
	}
	if err := announcementDate(in.StartsAt, &a.StartsAt, "starts_at"); err != nil {
		return err
	}
	if err := announcementDate(in.EndsAt, &a.EndsAt, "ends_at"); err != nil {
		return err
	}
	if a.StartsAt != nil && a.EndsAt != nil && *a.StartsAt >= *a.EndsAt {
		return invalid("ends_at", "结束时间须晚于开始时间")
	}
	if in.GroupIDs != nil {
		slices.Sort(in.GroupIDs)
		a.GroupIDs = slices.Compact(in.GroupIDs)
	}
	return nil
}

func (s *Service) saveAnnouncement(r *http.Request) (any, error) {
	var in announcementChange
	if e := httpwrap.DecodeJSON(r, &in); e != nil {
		return nil, e
	}
	ctx, id, action := r.Context(), r.PathValue("id"), "announcement.update"
	create := r.Method == http.MethodPost
	if create {
		id, action = "ann-"+uuid.NewString(), "announcement.create"
	} else if in.Revision < 1 {
		return nil, invalid("revision", "缺少公告版本")
	}
	var a announcement
	err := s.mutate(r, action, "announcement", id, func(tx *db.Tx) error {
		now := time.Now().UTC().Format(db.AnnouncementTimeLayout)
		a = announcement{ID: id, Status: "draft", GroupIDs: []string{}, CreatedAt: now}
		if !create {
			var err error
			a, err = scanAnnouncement(now)(tx.QueryRow(ctx, announcementQuery+" WHERE a.id=? AND a.revision=?", id, in.Revision))
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NewAPIError(409, domain.CodeVersionConflict, "公告已更新或删除，请刷新后重试", false)
			}
			if err != nil {
				return err
			}
		}
		before := a
		if err := a.edit(in); err != nil {
			return err
		}
		if !create && reflect.DeepEqual(before, a) {
			return nil
		}
		groups, err := json.Marshal(a.GroupIDs)
		if err != nil {
			return err
		}
		if len(a.GroupIDs) > 0 && (a.Status == "published" || !slices.Equal(before.GroupIDs, a.GroupIDs)) {
			ok, err := tx.ValidateAnnouncementGroups(ctx, string(groups), len(a.GroupIDs))
			if err != nil {
				return err
			}
			if !ok {
				return invalid("group_ids", "用户组已不存在，请重新选择")
			}
		}
		a.UpdatedAt = now
		a.Revision++
		a.ReadCount = 0
		a.setState(now)
		if create {
			_, err = tx.Exec(ctx, `INSERT INTO announcements(id,title,content,group_ids_json,status,pinned,popup,
                starts_at,ends_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				id, a.Title, a.Content, string(groups), a.Status, boolInt(a.Pinned), boolInt(a.Popup), a.StartsAt, a.EndsAt, now, now)
			return err
		}
		return db.Changed(tx.Exec(ctx, `UPDATE announcements SET title=?,content=?,group_ids_json=?,status=?,pinned=?,popup=?,
            starts_at=?,ends_at=?,updated_at=?,revision=revision+1 WHERE id=? AND revision=?`,
			a.Title, a.Content, string(groups), a.Status, boolInt(a.Pinned), boolInt(a.Popup), a.StartsAt, a.EndsAt, now, id, in.Revision))
	})
	return a, err
}

func (s *Service) deleteAnnouncement(r *http.Request) (any, error) {
	revision, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
	if err != nil || revision < 1 {
		return nil, invalid("revision", "缺少公告版本")
	}
	id := r.PathValue("id")
	return nil, s.mutate(r, "announcement.delete", "announcement", id, func(tx *db.Tx) error {
		return db.Changed(tx.Exec(r.Context(), "DELETE FROM announcements WHERE id=? AND revision=?", id, revision))
	})
}

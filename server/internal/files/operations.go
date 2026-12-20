package files

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type operationChange struct {
	BeforeName     string `json:"before_name"`
	BeforeParentID string `json:"before_parent_id"`
	BeforeStarred  bool   `json:"before_starred"`
	DisplayName    string `json:"display_name"`
	ParentID       string `json:"parent_id"`
	Starred        bool   `json:"starred"`
	Version        int    `json:"version"`
	OperationCount int    `json:"operation_count"`
}

func operationDetails(beforeName, beforeParent string, beforeStar bool, name, parent string, star bool, version, count int) map[string]any {
	return map[string]any{
		"before_name": beforeName, "before_parent_id": beforeParent, "before_starred": beforeStar,
		"display_name": name, "parent_id": parent, "starred": star, "version": version, "operation_count": count,
	}
}

type fileOperation struct {
	ID               string `json:"id"`
	Action           string `json:"action"`
	OccurredAt       string `json:"occurred_at"`
	NodeID           string `json:"node_id"`
	DisplayName      string `json:"display_name"`
	BeforeName       string `json:"before_name,omitempty"`
	ParentName       string `json:"parent_name,omitempty"`
	BeforeParentName string `json:"before_parent_name,omitempty"`
	Starred          *bool  `json:"starred,omitempty"`
	OperationID      string `json:"operation_id,omitempty"`
	OperationCount   int    `json:"operation_count,omitempty"`
	CanUndo          bool   `json:"can_undo"`
	Undone           bool   `json:"undone"`
	Available        bool   `json:"available"`
	DeletedAt        string `json:"deleted_at,omitempty"`
}

// Keep the personal feed separate from the admin audit projection. Only these
// actions and explicitly selected fields are visible to the actor.
var historyActions = []struct{ label, condition string }{
	{"rename", "a.action='file.rename'"},
	{"move", "a.action='file.move'"},
	{"star", "(a.action='file.update' AND a.file_operation_id IS NOT NULL)"},
	{"create", "a.action IN ('folder.create','file.markdown.create','file.compress','file.extract')"},
	{"upload", "a.action IN ('file.upload','file.webdav','file.sync','file.import')"},
	{"copy", "a.action='file.copy'"},
	{"trash", "a.action='file.trash'"},
	{"restore", "a.action='trash.restore'"},
	{"update", "(a.action IN ('file.edit','file.image_edit','file.restore_version','file.office_save') OR (a.action='file.update' AND a.file_operation_id IS NULL))"},
	{"undo", "a.action='file.undo'"},
}

func (s *Service) listFileOperations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil || p.TokenScope != "" {
		httpwrap.WriteError(w, r, statusErr(http.StatusForbidden, domain.CodePermissionDenied, "请使用网盘账号登录", false))
		return
	}
	q := r.URL.Query()
	limit := 10
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			httpwrap.WriteError(w, r, errInvalid("每页应为 1 至 100 条"))
			return
		}
		limit = n
	}
	action := q.Get("action")
	where := []string{"a.actor_id=?", "a.target_type='node'", "a.error_code=''", "a.archive_id IS NULL"}
	args := []any{p.UserID}
	var labels []string
	for _, a := range historyActions {
		if action == "" || action == a.label {
			labels = append(labels, "WHEN "+a.condition+" THEN '"+a.label+"'")
		}
	}
	if len(labels) == 0 {
		httpwrap.WriteError(w, r, errInvalid("操作类型无效"))
		return
	}
	kind := "CASE " + strings.Join(labels, " ") + " END"
	where = append(where, "("+kind+") IS NOT NULL")
	name := strings.TrimSpace(q.Get("q"))
	if name != "" {
		after := `COALESCE(json_extract(a.details_json,'$.display_name'),json_extract(a.details_json,'$.name'),n.display_name,'')`
		before := `json_extract(a.details_json,'$.before_name')`
		if s.database.Dialect == db.DialectPostgres {
			after = `COALESCE(a.details_json::jsonb->>'display_name',a.details_json::jsonb->>'name',n.display_name,'')`
			before = `a.details_json::jsonb->>'before_name'`
		}
		lower := s.browseLower(name)
		pattern := db.ContainsPattern(name)
		where = append(where, "("+lower+"("+after+") LIKE ? ESCAPE '!' OR "+lower+"("+before+") LIKE ? ESCAPE '!')")
		args = append(args, pattern, pattern)
	}
	var start time.Time
	for _, key := range []string{"from", "until"} {
		raw := q.Get(key)
		if raw == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || key == "until" && !start.IsZero() && !start.Before(at) {
			httpwrap.WriteError(w, r, errInvalid("日期范围无效"))
			return
		}
		// The stored UTC timestamp omits trailing fractional zeroes.
		op := "<"
		if key == "from" {
			op = ">="
			start = at
		}
		where = append(where, "RTRIM(a.occurred_at,'Z') "+op+" ?")
		args = append(args, strings.TrimSuffix(at.UTC().Format(time.RFC3339Nano), "Z"))
	}
	binding, _ := json.Marshal([]string{"file-operations", name, action, q.Get("from"), q.Get("until")})
	pos, ae := httpwrap.DecodePosition(s.cursorSecret(), q.Get("cursor"), p.UserID, string(binding))
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if pos.BeforeID != "" {
		where = append(where, "(a.occurred_at,a.id)<(?,?)")
		args = append(args, pos.BeforeTime, pos.BeforeID)
	}
	query := `SELECT a.id,a.occurred_at,a.target_id,` + kind + `,COALESCE(a.file_operation_id,''),a.details_json,
 COALESCE(n.display_name,''),n.id IS NOT NULL AND n.deleted_at IS NULL,
 CASE WHEN n.deleted_root_id=n.id THEN COALESCE(n.deleted_at,'') ELSE '' END
 FROM audit_logs a LEFT JOIN nodes n ON n.id=a.target_id AND n.owner_id=a.actor_id
 WHERE ` + strings.Join(where, " AND ") + ` ORDER BY a.occurred_at DESC,a.id DESC LIMIT ?`
	items, err := s.operationRows(ctx, query, append(args, limit+1))
	page := domain.PageMeta{HasMore: len(items) > limit}
	if page.HasMore {
		items = items[:limit]
		last := items[limit-1]
		next := httpwrap.EncodePosition(s.cursorSecret(), httpwrap.CursorPayload{UserID: p.UserID, ScopeHash: string(binding), BeforeTime: last.OccurredAt, BeforeID: last.ID})
		page.NextCursor = &next
	}
	if err == nil {
		err = s.resolveOperations(ctx, p.UserID, items)
	}
	if err != nil {
		httpwrap.WriteError(w, r, statusErr(500, domain.CodeInternalError, "读取文件操作记录失败", true))
		return
	}
	httpwrap.WriteList(w, r, 200, items, page)
}

func (s *Service) operationRows(ctx context.Context, query string, args []any) ([]fileOperation, error) {
	rows, err := s.database.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []fileOperation{}
	for rows.Next() {
		var item fileOperation
		var raw, current, deleted string
		if err := rows.Scan(&item.ID, &item.OccurredAt, &item.NodeID, &item.Action, &item.OperationID, &raw, &current, &item.Available, &deleted); err != nil {
			return nil, err
		}
		var d struct {
			operationChange
			Name           string `json:"name"`
			DeletedAt      string `json:"deleted_at"`
			OriginalParent string `json:"original_parent_id"`
			TargetParent   string `json:"target_parent_id"`
		}
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		item.DisplayName = d.DisplayName
		if item.DisplayName == "" {
			item.DisplayName = d.Name
		}
		if item.DisplayName == "" {
			item.DisplayName = current
		}
		item.ParentName = d.ParentID
		if item.ParentName == "" {
			item.ParentName = d.TargetParent
		}
		if item.Action == "trash" {
			item.ParentName = d.OriginalParent
			if d.DeletedAt == deleted {
				item.DeletedAt = deleted
			}
		}
		if item.Action == "move" {
			item.BeforeParentName = d.BeforeParentID
		}
		if d.BeforeName != item.DisplayName {
			item.BeforeName = d.BeforeName
		}
		if item.Action == "star" {
			item.Starred = &d.Starred
		}
		item.OperationCount = d.OperationCount
		items = append(items, item)
	}
	return items, rows.Err()
}

// Resolve folder names and inspect every member of the visible batches, even
// when the other members are on another page or hidden by the current filter.
func (s *Service) resolveOperations(ctx context.Context, uid string, items []fileOperation) error {
	folders := map[string]string{"root": "/", "": ""}
	parents := []any{uid}
	type group struct {
		valid  int
		undone bool
	}
	groups := map[string]*group{}
	ops := []any{uid}
	for _, item := range items {
		for _, id := range []string{item.ParentName, item.BeforeParentName} {
			if _, seen := folders[id]; !seen {
				folders[id] = ""
				parents = append(parents, id)
			}
		}
		if id := item.OperationID; id != "" && item.Action != "undo" && groups[id] == nil {
			groups[id] = &group{}
			ops = append(ops, id)
		}
	}
	if len(parents) > 1 {
		rows, err := s.database.Query(ctx, "SELECT id,display_name FROM nodes WHERE owner_id=? AND id IN ("+placeholders(len(parents)-1)+")", parents...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			folders[id] = name
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if len(ops) > 1 {
		rows, err := s.database.Query(ctx, `SELECT a.file_operation_id,a.action,a.details_json,COALESCE(n.version,0)
  FROM audit_logs a LEFT JOIN nodes n ON n.id=a.target_id AND n.owner_id=a.actor_id AND n.deleted_at IS NULL
  WHERE a.actor_id=? AND a.target_type='node' AND a.error_code='' AND a.archive_id IS NULL
  AND a.file_operation_id IN (`+placeholders(len(ops)-1)+")", ops...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, action, raw string
			var version int
			if err := rows.Scan(&id, &action, &raw, &version); err != nil {
				return err
			}
			g := groups[id]
			if action == "file.undo" {
				g.undone = true
				continue
			}
			var d operationChange
			if err := json.Unmarshal([]byte(raw), &d); err != nil {
				return err
			}
			if version > 0 && version == d.Version {
				g.valid++
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for i := range items {
		item := &items[i]
		item.ParentName = folders[item.ParentName]
		item.BeforeParentName = folders[item.BeforeParentName]
		if g := groups[item.OperationID]; g != nil && item.Action != "undo" {
			item.Undone = g.undone
			item.CanUndo = !g.undone && g.valid > 0 && g.valid == item.OperationCount
		}
	}
	return nil
}

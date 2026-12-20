package files

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type fileBatch struct {
	Operation  string           `json:"operation"`
	Preview    bool             `json:"preview"`
	Items      []fileBatchInput `json:"items"`
	Target     string           `json:"target_parent_id"`
	AutoRename bool             `json:"auto_rename"`
	Starred    *bool            `json:"starred"`
}

type fileBatchInput struct {
	ID   string `json:"id"`
	ETag string `json:"etag"`
	Name string `json:"display_name"`
}

type fileBatchResult struct {
	OperationID string          `json:"operation_id,omitempty"`
	Applied     bool            `json:"applied"`
	Items       []fileBatchItem `json:"items"`
}

type fileBatchItem struct {
	ID      string           `json:"id"`
	Name    string           `json:"display_name,omitempty"`
	Changed bool             `json:"changed"`
	Error   *domain.APIError `json:"error,omitempty"`
	vacate  bool
}

type batchNode struct {
	id, parent, name, kind, etag string
	version, starred             int
}

func (b *fileBatch) validate() *domain.APIError {
	if len(b.Items) < 1 || len(b.Items) > 100 {
		return errInvalid("每次请选择 1 至 100 项")
	}
	switch b.Operation {
	case "move":
		b.Target = strings.TrimSpace(b.Target)
		if b.Target == "" {
			return errInvalid("请选择目标目录")
		}
	case "star":
		if b.Starred == nil {
			return errInvalid("请指定星标状态")
		}
	case "rename":
	default:
		return errInvalid("无效的批量操作")
	}
	seen := make(map[string]bool, len(b.Items))
	for _, item := range b.Items {
		if seen[item.ID] || item.ID == "" || strings.TrimSpace(item.ETag) == "" {
			return errInvalid("每项需要唯一的文件 ID 和当前版本")
		}
		seen[item.ID] = true
	}
	return nil
}

func (s *Service) batchFiles(r *http.Request) (any, error) {
	var b fileBatch
	if ae := httpwrap.DecodeJSON(r, &b); ae != nil {
		return nil, ae
	}
	if ae := b.validate(); ae != nil {
		return nil, ae
	}
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	result := fileBatchResult{Items: make([]fileBatchItem, len(b.Items))}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		nodes, err := s.batchNodes(ctx, tx, p.UserID, b)
		if err != nil {
			return err
		}
		if err = b.plan(ctx, tx, p.UserID, nodes, result.Items); err != nil {
			return err
		}
		for i := range result.Items {
			item := &result.Items[i]
			if item.Error != nil {
				item.Changed = false
				if item.Error.HTTPStatus >= 500 {
					return item.Error
				}
			}
		}
		if b.Preview {
			return nil
		}
		if b.Operation == "rename" {
			// Swaps and shifts are indivisible. Vacate unique keys once, only inside this transaction.
			args := []any{newID("rename"), p.UserID}
			for _, out := range result.Items {
				if out.Error != nil {
					return nil
				}
				if out.vacate {
					args = append(args, out.ID)
				}
			}
			if len(args) > 2 {
				if _, err = tx.Exec(ctx, `UPDATE nodes SET normalized_name=? || id WHERE owner_id=? AND deleted_at IS NULL AND id IN (`+placeholders(len(args)-2)+`)`, args...); err != nil {
					return err
				}
			}
		}
		count := 0
		for _, item := range result.Items {
			if item.Changed {
				count++
			}
		}
		if count > 0 {
			result.OperationID = newID("op")
		}
		if err := b.apply(r, tx, nodes, result, count); err != nil {
			return err
		}
		result.Applied = true
		return nil
	})
	return result, err
}

// Keep database round trips independent of the selection size on the common path.
func (b fileBatch) apply(r *http.Request, tx *db.Tx, nodes map[string]batchNode, result fileBatchResult, count int) error {
	items := result.Items
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	now := nowString()
	events := make([]domain.AuditEventDTO, 0, len(items))
	args := make([]any, 0, len(items)*5+3)
	for _, item := range items {
		if !item.Changed {
			continue
		}
		n := nodes[item.ID]
		action := "file.update"
		switch b.Operation {
		case "rename":
			action = "file.rename"
			n.name = item.Name
		case "move":
			action = "file.move"
			n.parent, n.name = b.Target, item.Name
		}
		args = append(args, n.id, n.version, computeETag(n.id, n.version+1, now, n.name))
		starred := n.starred != 0
		if b.Operation == "star" {
			starred = *b.Starred
		} else {
			args = append(args, n.parent, n.name)
		}
		old := nodes[item.ID]
		details := operationDetails(old.name, old.parent, old.starred != 0, n.name, n.parent, starred, n.version+1, count)
		events = append(events, domain.AuditEventDTO{
			FileOperationID: result.OperationID, OccurredAt: now,
			ActorID: p.UserID, ActorRole: p.Role, TargetType: "node", TargetID: n.id, Action: action,
			RequestID: httpwrap.RequestID(ctx), TraceID: httpwrap.TraceID(ctx), Details: details,
		})
	}
	if len(events) == 0 {
		return nil
	}
	columns, row, set := "node_id,expected,tag,new_parent,new_name", "(?,CAST(? AS INTEGER),?,?,?),", "parent_id=c.new_parent,display_name=c.new_name,normalized_name=c.new_name"
	if b.Operation == "star" {
		columns, row, set = "node_id,expected,tag", "(?,CAST(? AS INTEGER),?),", "starred=?"
		star := 0
		if *b.Starred {
			star = 1
		}
		args = append(args, star)
	}
	values := strings.TrimSuffix(strings.Repeat(row, len(events)), ",")
	query := `WITH changes(` + columns + `) AS (VALUES ` + values + `)
 UPDATE nodes SET ` + set + `,version=version+1,etag=c.tag,updated_at=?
 FROM changes c WHERE owner_id=? AND deleted_at IS NULL AND id=c.node_id AND version=c.expected`
	res, err := tx.Exec(ctx, query, append(args, now, p.UserID)...)
	if err != nil {
		if uniqueViolation(err) {
			return errConflict("目标目录已有同名项目，请刷新后重试")
		}
		return err
	}
	if count, err := res.RowsAffected(); err != nil {
		return err
	} else if count != int64(len(events)) {
		return versionConflict()
	}
	return db.InsertAudit(ctx, tx, events...)
}

func (s *Service) batchNodes(ctx context.Context, tx *db.Tx, uid string, b fileBatch) (map[string]batchNode, error) {
	args := []any{uid}
	for _, item := range b.Items {
		args = append(args, item.ID)
	}
	if b.Operation == "move" && b.Target != "root" {
		args = append(args, b.Target)
	}
	query := `SELECT id,parent_id,display_name,kind,etag,version,starred FROM nodes
 WHERE owner_id=? AND deleted_at IS NULL AND id IN (` + placeholders(len(args)-1) + `) ORDER BY id`
	if !b.Preview {
		query = s.forUpdate(query)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := make(map[string]batchNode, len(b.Items))
	for rows.Next() {
		var n batchNode
		if err = rows.Scan(&n.id, &n.parent, &n.name, &n.kind, &n.etag, &n.version, &n.starred); err != nil {
			return nil, err
		}
		nodes[n.id] = n
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if b.Operation == "move" && b.Target != "root" && nodes[b.Target].kind != "folder" {
		return nil, errInvalid("目标目录无效")
	}
	return nodes, nil
}

func (b fileBatch) plan(ctx context.Context, tx *db.Tx, uid string, nodes map[string]batchNode, out []fileBatchItem) error {
	var locks bool
	now := time.Now()
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dav_locks WHERE user_id=? AND expires_at>?)
  OR EXISTS(SELECT 1 FROM wopi_locks WHERE expires_ms>?)`, uid, now.Unix(), now.UnixMilli()).Scan(&locks); err != nil {
		return err
	}
	ancestors := map[string]bool{}
	if b.Operation == "move" && b.Target != "root" {
		rows, err := tx.Query(ctx, `WITH RECURSIVE path(id) AS (
   SELECT CAST(? AS TEXT) UNION ALL SELECT n.parent_id FROM nodes n JOIN path p ON p.id=n.id WHERE n.owner_id=?
  ) SELECT id FROM path`, b.Target, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				return err
			}
			ancestors[id] = true
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	for i, input := range b.Items {
		item := &out[i]
		item.ID = input.ID
		n, ok := nodes[input.ID]
		if !ok {
			item.Error = errNotFound()
			continue
		}
		match := strings.Trim(strings.TrimPrefix(input.ETag, "W/"), "\" ")
		if match != strings.Trim(n.etag, "\" ") && match != strconv.Itoa(n.version) {
			item.Error = versionConflict()
			continue
		}
		switch b.Operation {
		case "star":
			item.Changed = (n.starred != 0) != *b.Starred
		case "move":
			if ancestors[n.id] {
				item.Error = errInvalid("目标目录是所选目录或其子目录")
				continue
			}
			item.Name = n.name
			item.Changed = n.parent != b.Target
		case "rename":
			item.Name, _ = normalizeName(input.Name)
			if !safeName(item.Name) {
				item.Error = errInvalid("名称无效或超过 255 字节")
				continue
			}
			item.Changed = item.Name != n.name
		}
		if !item.Changed || !locks {
			continue
		}
		item.Error = CheckDAVLock(ctx, tx, uid, n.id, n.kind == "folder" && b.Operation != "star")
		if item.Error == nil && b.Operation != "star" {
			item.Error = CheckDAVLock(ctx, tx, uid, n.parent, false)
		}
		if item.Error == nil && b.Operation == "move" {
			item.Error = CheckDAVLock(ctx, tx, uid, b.Target, false)
		}
	}
	if b.Operation == "star" {
		return nil
	}
	return b.resolveNames(ctx, tx, uid, nodes, out)
}

type batchName struct{ parent, name string }

// Probe only the proposed destinations, including names on other pages.
func occupiedNames(ctx context.Context, tx *db.Tx, uid string, keys []batchName) (map[batchName]string, error) {
	used := make(map[batchName]string)
	if len(keys) == 0 {
		return used, nil
	}
	args := make([]any, 0, 2*len(keys)+1)
	for _, k := range keys {
		args = append(args, k.parent, k.name)
	}
	args = append(args, uid)
	values := strings.TrimSuffix(strings.Repeat("(?,?),", len(keys)), ",")
	rows, err := tx.Query(ctx, `WITH wanted(parent,name) AS (VALUES `+values+`)
 SELECT n.parent_id,n.normalized_name,n.id FROM wanted w CROSS JOIN nodes n
 WHERE n.owner_id=? AND n.parent_id=w.parent AND n.normalized_name=w.name AND n.deleted_at IS NULL`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k batchName
		var id string
		if err = rows.Scan(&k.parent, &k.name, &id); err != nil {
			return nil, err
		}
		used[k] = id
	}
	return used, rows.Err()
}

func (b fileBatch) resolveNames(ctx context.Context, tx *db.Tx, uid string, nodes map[string]batchNode, out []fileBatchItem) error {
	proposed := make([]batchName, 0, len(out))
	keys := make([]batchName, len(out))
	counts := map[batchName]int{}
	occupiedBySelection := map[string]int{}
	reserved := map[string]bool{}
	for i, item := range out {
		if item.Error != nil {
			continue
		}
		parent := nodes[item.ID].parent
		if b.Operation == "move" {
			parent = b.Target
			reserved[item.Name] = true
		}
		k := batchName{parent, item.Name}
		keys[i] = k
		occupiedBySelection[item.ID] = i
		counts[k]++
		if counts[k] == 1 {
			proposed = append(proposed, k)
		}
	}
	used, err := occupiedNames(ctx, tx, uid, proposed)
	if err != nil {
		return err
	}
	for i, k := range keys {
		item := &out[i]
		if item.Error != nil || !item.Changed {
			continue
		}
		if b.Operation == "rename" {
			// A selected occupant can vacate its name in this same atomic rename.
			idx, selected := occupiedBySelection[used[k]]
			if counts[k] > 1 || (used[k] != "" && !selected) {
				item.Error = errConflict("同一目录下已存在同名项目")
			} else if selected {
				out[idx].vacate = true
			}
			continue
		}
		if used[k] != "" {
			if !b.AutoRename {
				item.Error = errConflict("目标目录下已存在同名项目")
				continue
			}
			name, err := nextCopyName(ctx, tx, uid, k.parent, k.name, nodes[item.ID].kind == "folder", reserved)
			if err != nil {
				if ae, ok := err.(*domain.APIError); ok && ae.Code == domain.CodeNameConflict {
					item.Error = ae
					continue
				}
				return err
			}
			k.name = name
			reserved[name] = true
			item.Name = k.name
		}
		used[k] = item.ID
	}
	return nil
}

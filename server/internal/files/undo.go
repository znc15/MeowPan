package files

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type undoAuditRow struct {
	action     string
	targetType string
	targetID   string
	errorCode  string
	details    string
}

type undoItem struct {
	id         string
	change     operationChange
	beforeName string
	beforeNorm string
}

func (s *Service) undoFileOperation(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		return nil, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false)
	}
	if p.TokenScope != "" {
		return nil, statusErr(http.StatusForbidden, domain.CodePermissionDenied, "请使用网盘账号登录", false)
	}
	opID := strings.TrimSpace(r.PathValue("id"))
	if opID == "" {
		return nil, errInvalid("操作 ID 无效")
	}

	var count int
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		rows, done, err := s.loadUndoAudit(ctx, tx, p.UserID, opID)
		if err != nil {
			return err
		}
		if done > 0 {
			count = done
			return nil
		}
		action, items, apiErr := parseUndoGroup(rows)
		if apiErr != nil {
			return apiErr
		}
		nodes, err := s.lockUndoNodes(ctx, tx, p.UserID, action, items)
		if err != nil {
			return err
		}
		for _, item := range items {
			live, ok := nodes[item.id]
			if !ok {
				return statusErr(http.StatusPreconditionFailed, domain.CodeVersionConflict, "文件已删除或状态已变化，无法撤销", false)
			}
			if live.version != item.change.Version ||
				live.parent != item.change.ParentID ||
				live.name != item.change.DisplayName ||
				(live.starred != 0) != item.change.Starred {
				return statusErr(http.StatusPreconditionFailed, domain.CodeVersionConflict, "文件状态已变化，无法撤销", false)
			}
			if action == "file.move" && item.change.BeforeParentID != "root" {
				parent, ok := nodes[item.change.BeforeParentID]
				if !ok || parent.kind != "folder" {
					return statusErr(http.StatusConflict, domain.CodeVersionConflict, "原目录已不存在，无法撤销", false)
				}
			}
		}
		if action == "file.move" {
			if err := checkUndoCycles(ctx, tx, p.UserID, items, nodes); err != nil {
				return err
			}
		}
		if err := checkUndoLocks(ctx, tx, p.UserID, action, items, nodes); err != nil {
			return err
		}
		var vacateIDs []string
		if action != "file.update" {
			vacateIDs, err = planUndoNames(ctx, tx, p.UserID, items)
			if err != nil {
				return err
			}
		}
		if err := applyUndo(r, tx, p, opID, action, items, nodes, vacateIDs); err != nil {
			return err
		}
		count = len(items)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": count}, nil
}

func (s *Service) loadUndoAudit(ctx context.Context, tx *db.Tx, uid, opID string) ([]undoAuditRow, int, error) {
	query := `SELECT action, target_type, target_id, error_code, details_json
		FROM audit_logs
		WHERE actor_id = ? AND file_operation_id = ? AND file_operation_id IS NOT NULL AND archive_id IS NULL
		ORDER BY id`
	rows, err := tx.Query(ctx, tx.ForUpdate(query), uid, opID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var orig []undoAuditRow
	undoCount := 0
	undoOpCount := 0
	for rows.Next() {
		var row undoAuditRow
		if err := rows.Scan(&row.action, &row.targetType, &row.targetID, &row.errorCode, &row.details); err != nil {
			return nil, 0, err
		}
		if row.action == "file.undo" {
			if row.errorCode == "" {
				undoCount++
				var ch operationChange
				if json.Unmarshal([]byte(row.details), &ch) == nil && ch.OperationCount > undoOpCount {
					undoOpCount = ch.OperationCount
				}
			}
			continue
		}
		orig = append(orig, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if undoCount > 0 {
		if undoOpCount > undoCount {
			return nil, undoOpCount, nil
		}
		return nil, undoCount, nil
	}
	if len(orig) == 0 {
		return nil, 0, errNotFound()
	}
	if s.database.Dialect == db.DialectPostgres {
		// Re-check under READ COMMITTED after locking original rows so concurrent
		// duplicate undo requests observe a just-committed file.undo and succeed idempotently.
		var done int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs
			WHERE actor_id = ? AND file_operation_id = ? AND file_operation_id IS NOT NULL AND archive_id IS NULL
				AND action = 'file.undo' AND error_code = ''`, uid, opID).Scan(&done); err != nil {
			return nil, 0, err
		}
		if done > 0 {
			return nil, done, nil
		}
	}
	return orig, 0, nil
}

func parseUndoGroup(rows []undoAuditRow) (string, []undoItem, *domain.APIError) {
	items := make([]undoItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	groupAction := ""
	expectedCount := 0

	for _, row := range rows {
		if row.errorCode != "" || row.targetType != "node" || strings.TrimSpace(row.targetID) == "" || row.targetID == "root" {
			return "", nil, errInvalid("该操作不支持撤销")
		}
		switch row.action {
		case "file.rename", "file.move", "file.update":
		default:
			return "", nil, errInvalid("该操作不支持撤销")
		}
		if groupAction == "" {
			groupAction = row.action
		} else if row.action != groupAction {
			return "", nil, errInvalid("该操作不支持撤销")
		}

		var ch operationChange
		if err := json.Unmarshal([]byte(row.details), &ch); err != nil {
			return "", nil, errInvalid("该操作不支持撤销")
		}
		if ch.OperationCount < 1 || ch.OperationCount > 100 || ch.Version < 1 {
			return "", nil, errInvalid("该操作不支持撤销")
		}
		if expectedCount == 0 {
			expectedCount = ch.OperationCount
		} else if ch.OperationCount != expectedCount {
			return "", nil, statusErr(http.StatusConflict, domain.CodeVersionConflict, "操作记录不完整，无法撤销", false)
		}
		if seen[row.targetID] {
			return "", nil, statusErr(http.StatusConflict, domain.CodeVersionConflict, "操作记录不完整，无法撤销", false)
		}
		seen[row.targetID] = true

		beforeName, beforeNorm := normalizeName(ch.BeforeName)
		afterName, _ := normalizeName(ch.DisplayName)
		if beforeName == "" || strings.ContainsRune(beforeName, 0) || afterName == "" || ch.BeforeParentID == "" || ch.ParentID == "" {
			return "", nil, errInvalid("该操作不支持撤销")
		}
		switch groupAction {
		case "file.update":
			if ch.BeforeStarred == ch.Starred || ch.BeforeName != ch.DisplayName || ch.BeforeParentID != ch.ParentID {
				return "", nil, errInvalid("该操作不支持撤销")
			}
		case "file.rename":
			if ch.BeforeParentID != ch.ParentID || beforeName == ch.DisplayName || ch.BeforeStarred != ch.Starred {
				return "", nil, errInvalid("该操作不支持撤销")
			}
		case "file.move":
			if ch.BeforeParentID == ch.ParentID || ch.BeforeStarred != ch.Starred {
				return "", nil, errInvalid("该操作不支持撤销")
			}
		}

		items = append(items, undoItem{
			id:         row.targetID,
			change:     ch,
			beforeName: beforeName,
			beforeNorm: beforeNorm,
		})
	}
	if len(items) != expectedCount {
		return "", nil, statusErr(http.StatusConflict, domain.CodeVersionConflict, "操作记录不完整，无法撤销", false)
	}
	return groupAction, items, nil
}

func (s *Service) lockUndoNodes(ctx context.Context, tx *db.Tx, uid, action string, items []undoItem) (map[string]batchNode, error) {
	seen := make(map[string]bool, len(items)*2)
	args := make([]any, 0, len(items)*2+1)
	args = append(args, uid)
	addID := func(id string) {
		if id == "" || id == "root" || seen[id] {
			return
		}
		seen[id] = true
		args = append(args, id)
	}
	for _, item := range items {
		addID(item.id)
		if action == "file.move" {
			addID(item.change.BeforeParentID)
		}
	}
	query := `SELECT id,parent_id,display_name,kind,etag,version,starred FROM nodes
		WHERE owner_id=? AND deleted_at IS NULL AND id IN (` + placeholders(len(args)-1) + `) ORDER BY id`
	rows, err := tx.Query(ctx, s.forUpdate(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	nodes := make(map[string]batchNode, len(args)-1)
	for rows.Next() {
		var n batchNode
		if err := rows.Scan(&n.id, &n.parent, &n.name, &n.kind, &n.etag, &n.version, &n.starred); err != nil {
			return nil, err
		}
		nodes[n.id] = n
	}
	return nodes, rows.Err()
}

func checkUndoCycles(ctx context.Context, tx *db.Tx, uid string, items []undoItem, nodes map[string]batchNode) error {
	var movedFolders []undoItem
	destSeen := make(map[string]bool)
	var destParents []any
	for _, item := range items {
		if nodes[item.id].kind != "folder" {
			continue
		}
		movedFolders = append(movedFolders, item)
		if p := item.change.BeforeParentID; p != "root" && !destSeen[p] {
			destSeen[p] = true
			destParents = append(destParents, p)
		}
	}
	if len(movedFolders) == 0 || len(destParents) == 0 {
		return nil
	}

	args := make([]any, 0, len(destParents)+2)
	args = append(args, uid)
	args = append(args, destParents...)
	args = append(args, uid)
	rows, err := tx.Query(ctx, `WITH RECURSIVE anc(id, parent_id) AS (
		SELECT id, parent_id FROM nodes
		WHERE owner_id = ? AND deleted_at IS NULL AND id IN (`+placeholders(len(destParents))+`)
		UNION
		SELECT n.id, n.parent_id FROM nodes n
		JOIN anc a ON n.id = a.parent_id
		WHERE n.owner_id = ? AND n.deleted_at IS NULL
	)
	SELECT id, parent_id FROM anc`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	parentOf := make(map[string]string)
	for rows.Next() {
		var id, parentID string
		if err := rows.Scan(&id, &parentID); err != nil {
			return err
		}
		parentOf[id] = parentID
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Evaluate the post-undo parent graph to detect both direct and multi-folder cycles.
	for _, item := range movedFolders {
		parentOf[item.id] = item.change.BeforeParentID
	}
	for _, item := range movedFolders {
		cur := item.change.BeforeParentID
		visited := map[string]bool{item.id: true}
		for cur != "root" {
			if visited[cur] {
				return statusErr(http.StatusConflict, domain.CodeVersionConflict, "原目录已移至当前目录或其子目录，无法撤销", false)
			}
			visited[cur] = true
			next, ok := parentOf[cur]
			if !ok || next == "" {
				return statusErr(http.StatusConflict, domain.CodeVersionConflict, "原目录路径无效，无法撤销", false)
			}
			cur = next
		}
	}
	return nil
}

func checkUndoLocks(ctx context.Context, tx *db.Tx, uid, action string, items []undoItem, nodes map[string]batchNode) error {
	var locks bool
	now := time.Now()
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dav_locks WHERE user_id=? AND expires_at>?)
		OR EXISTS(SELECT 1 FROM wopi_locks WHERE expires_ms>?)`, uid, now.Unix(), now.UnixMilli()).Scan(&locks); err != nil {
		return err
	}
	if !locks {
		return nil
	}
	checkedParents := make(map[string]bool)
	checkParent := func(parentID string) *domain.APIError {
		if checkedParents[parentID] {
			return nil
		}
		checkedParents[parentID] = true
		return CheckDAVLock(ctx, tx, uid, parentID, false)
	}
	for _, item := range items {
		live := nodes[item.id]
		if ae := CheckDAVLock(ctx, tx, uid, live.id, live.kind == "folder" && action != "file.update"); ae != nil {
			return ae
		}
		if action != "file.update" {
			if ae := checkParent(live.parent); ae != nil {
				return ae
			}
		}
		if action == "file.move" {
			if ae := checkParent(item.change.BeforeParentID); ae != nil {
				return ae
			}
		}
	}
	return nil
}

func planUndoNames(ctx context.Context, tx *db.Tx, uid string, items []undoItem) ([]string, error) {
	proposed := make([]batchName, 0, len(items))
	counts := make(map[batchName]int, len(items))
	inBatch := make(map[string]bool, len(items))
	for _, item := range items {
		inBatch[item.id] = true
		k := batchName{parent: item.change.BeforeParentID, name: item.beforeNorm}
		counts[k]++
		if counts[k] > 1 {
			return nil, errConflict("原目录存在同名冲突，无法撤销")
		}
		proposed = append(proposed, k)
	}
	used, err := occupiedNames(ctx, tx, uid, proposed)
	if err != nil {
		return nil, err
	}
	vacateSeen := make(map[string]bool)
	var vacateIDs []string
	for _, item := range items {
		k := batchName{parent: item.change.BeforeParentID, name: item.beforeNorm}
		occupant := used[k]
		if occupant == "" || occupant == item.id {
			continue
		}
		if !inBatch[occupant] {
			return nil, errConflict("原目录已存在同名项目，无法撤销")
		}
		if !vacateSeen[occupant] {
			vacateSeen[occupant] = true
			vacateIDs = append(vacateIDs, occupant)
		}
	}
	slices.Sort(vacateIDs)
	return vacateIDs, nil
}

func applyUndo(r *http.Request, tx *db.Tx, p *domain.Principal, opID, action string, items []undoItem, nodes map[string]batchNode, vacateIDs []string) error {
	ctx := r.Context()
	if len(vacateIDs) > 0 {
		vacateArgs := make([]any, 0, len(vacateIDs)+2)
		vacateArgs = append(vacateArgs, newID("undo"), p.UserID)
		for _, id := range vacateIDs {
			vacateArgs = append(vacateArgs, id)
		}
		if _, err := tx.Exec(ctx, `UPDATE nodes SET normalized_name=? || id WHERE owner_id=? AND deleted_at IS NULL AND id IN (`+placeholders(len(vacateIDs))+`)`, vacateArgs...); err != nil {
			return err
		}
	}

	now := nowString()
	events := make([]domain.AuditEventDTO, 0, len(items))
	args := make([]any, 0, len(items)*5+2)
	for _, item := range items {
		live := nodes[item.id]
		newVersion := live.version + 1
		newParent := live.parent
		newName := live.name
		newStarred := live.starred != 0
		if action == "file.update" {
			newStarred = item.change.BeforeStarred
			star := 0
			if newStarred {
				star = 1
			}
			args = append(args, live.id, live.version, computeETag(live.id, newVersion, now, newName), star)
		} else {
			newParent = item.change.BeforeParentID
			newName = item.beforeName
			args = append(args, live.id, live.version, computeETag(live.id, newVersion, now, newName), newParent, newName)
		}
		details := operationDetails(live.name, live.parent, live.starred != 0, newName, newParent, newStarred, newVersion, len(items))
		events = append(events, domain.AuditEventDTO{
			FileOperationID: opID,
			OccurredAt:      now,
			ActorID:         p.UserID,
			ActorRole:       p.Role,
			TargetType:      "node",
			TargetID:        live.id,
			Action:          "file.undo",
			RequestID:       httpwrap.RequestID(ctx),
			TraceID:         httpwrap.TraceID(ctx),
			Details:         details,
		})
	}

	columns, row, set := "node_id,expected,tag,new_parent,new_name", "(?,CAST(? AS INTEGER),?,?,?),", "parent_id=c.new_parent,display_name=c.new_name,normalized_name=c.new_name"
	if action == "file.update" {
		columns, row, set = "node_id,expected,tag,new_starred", "(?,CAST(? AS INTEGER),?,CAST(? AS INTEGER)),", "starred=c.new_starred"
	}
	values := strings.TrimSuffix(strings.Repeat(row, len(items)), ",")
	query := `WITH changes(` + columns + `) AS (VALUES ` + values + `)
 UPDATE nodes SET ` + set + `,version=version+1,etag=c.tag,updated_at=?
 FROM changes c WHERE owner_id=? AND deleted_at IS NULL AND id=c.node_id AND version=c.expected`
	res, err := tx.Exec(ctx, query, append(args, now, p.UserID)...)
	if err != nil {
		if uniqueViolation(err) {
			return errConflict("原目录已存在同名项目，无法撤销")
		}
		return err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected != int64(len(items)) {
		return statusErr(http.StatusPreconditionFailed, domain.CodeVersionConflict, "文件状态已变化，无法撤销", false)
	}
	return db.InsertAudit(ctx, tx, events...)
}

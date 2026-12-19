package files

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

const batchSize = 500

type policyBatch struct {
	ID      string       `json:"id"`
	Actor   string       `json:"-"`
	Kind    string       `json:"kind"`
	Target  string       `json:"target_id"`
	Owner   string       `json:"owner_id"`
	Parent  string       `json:"parent_id"`
	Root    string       `json:"root_name"`
	Path    string       `json:"source_path"`
	Reason  string       `json:"reason"`
	Job     string       `json:"job_id"`
	Created string       `json:"created_at"`
	Status  string       `json:"status"`
	Items   []policyItem `json:"items,omitempty"`
}
type policyItem struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	Node     string `json:"node_id"`
	Revision int    `json:"node_version"`
	Version  int    `json:"version_no"`
	Source   string `json:"-"`
	Stamp    string `json:"-"`
	Size     int64  `json:"size_bytes,string"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

func migrationRole(ctx context.Context, q db.Reader, uid string) (bool, error) {
	var admin, allowed bool
	err := q.QueryRow(ctx, `SELECT u.role='admin',g.allow_policy_migration FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=? AND u.status='active'`, uid).Scan(&admin, &allowed)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	if !allowed {
		return false, statusErr(403, domain.CodePermissionDenied, "请在用户组中启用存储迁移权限", false)
	}
	return admin, nil
}

func (b *policyBatch) authorize(ctx context.Context, q db.Reader) (bool, error) {
	admin, err := migrationRole(ctx, q, b.Actor)
	if err != nil {
		return false, err
	}
	if (b.Actor != b.Owner || b.Kind == "import") && !admin {
		return false, policyDenied()
	}
	if admin && b.Reason == "" {
		return false, errInvalid("请填写操作理由")
	}
	if !admin {
		var grant string
		if err = q.QueryRow(ctx, "SELECT p.id"+storage.PolicyGrantSQL+" AND p.id=?", b.Owner, b.Target).Scan(&grant); err != nil {
			return false, policyDenied()
		}
	}
	return admin, nil
}

func batchActor(r *http.Request) (string, error) {
	p := domain.PrincipalFromContext(r.Context())
	if p == nil || p.TokenScope != "" {
		return "", policyDenied()
	}
	return p.UserID, nil
}

const batchQuery = `SELECT b.id,b.actor_id,b.kind,b.target_id,b.owner_id,b.parent_id,b.root_name,b.source_path,b.reason,b.job_id,b.created_at,COALESCE(j.status,'preview')
 FROM policy_batches b LEFT JOIN jobs j ON b.job_id=j.id`

func scanBatch(row rowScanner) (policyBatch, error) {
	var b policyBatch
	err := row.Scan(&b.ID, &b.Actor, &b.Kind, &b.Target, &b.Owner, &b.Parent, &b.Root, &b.Path, &b.Reason, &b.Job, &b.Created, &b.Status)
	return b, err
}

func (s *Service) policyBatches(r *http.Request) (any, error) {
	uid, err := batchActor(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	admin, err := migrationRole(ctx, s.database, uid)
	if err != nil {
		return nil, err
	}
	roots := []string{}
	if admin {
		for name := range importRoots() {
			roots = append(roots, name)
		}
		sort.Strings(roots)
	}
	page, err := httpwrap.History(r, s.database, 50, "SELECT COUNT(*) FROM policy_batches WHERE actor_id=?", uid)
	if err != nil {
		return nil, err
	}
	rows, err := s.database.Query(ctx, batchQuery+" WHERE b.actor_id=? ORDER BY b.created_at DESC, b.id DESC LIMIT ? OFFSET ?", uid, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []policyBatch{}
	for rows.Next() {
		b, err := scanBatch(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return page.Result(map[string]any{"roots": roots, "batches": list}), rows.Err()
}

func (s *Service) loadBatch(ctx context.Context, uid, id string) (policyBatch, error) {
	b, err := scanBatch(s.database.QueryRow(ctx, batchQuery+" WHERE b.actor_id=? AND b.id=?", uid, id))
	if err != nil {
		return b, err
	}
	if _, err = b.authorize(ctx, s.database); err != nil {
		return b, err
	}
	rows, err := s.database.Query(ctx, `SELECT position,name,node_id,node_version,version_no,source_id,source_stamp,size_bytes,status,message
 FROM policy_batch_items WHERE batch_id=? ORDER BY position`, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var it policyItem
		if err = rows.Scan(&it.Position, &it.Name, &it.Node, &it.Revision, &it.Version, &it.Source, &it.Stamp, &it.Size, &it.Status, &it.Message); err != nil {
			return b, err
		}
		b.Items = append(b.Items, it)
	}
	return b, rows.Err()
}
func (s *Service) policyBatch(r *http.Request) (any, error) {
	uid, err := batchActor(r)
	if err != nil {
		return nil, err
	}
	return s.loadBatch(r.Context(), uid, r.PathValue("id"))
}

func (s *Service) previewPolicyBatch(r *http.Request) (any, error) {
	uid, err := batchActor(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	var req struct {
		Kind   string   `json:"kind"`
		Target string   `json:"target_id"`
		Owner  string   `json:"owner_id"`
		Parent string   `json:"parent_id"`
		Root   string   `json:"root_name"`
		Path   string   `json:"source_path"`
		Reason string   `json:"reason"`
		Nodes  []string `json:"node_ids"`
		Source string   `json:"source_policy_id"`
		After  string   `json:"after_batch_id"`
	}
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	b := policyBatch{ID: newID("pb"), Actor: uid, Kind: req.Kind, Owner: req.Owner, Target: req.Target, Parent: req.Parent, Root: req.Root, Path: strings.TrimSpace(req.Path), Reason: strings.TrimSpace(req.Reason), Created: nowString(), Status: "preview"}
	if b.Owner == "" {
		b.Owner = uid
	}
	if b.Parent == "" {
		b.Parent = "root"
	}
	if b.Target == "" || len([]rune(b.Reason)) > 500 {
		return nil, errInvalid("请选择目标存储并检查操作理由")
	}
	admin, err := b.authorize(ctx, s.database)
	if err != nil {
		return nil, err
	}
	rules, ae := s.writeRules(ctx, s.database, b.Owner, b.Target, "", admin && b.Kind == "move")
	if ae != nil {
		return nil, ae
	}
	var after policyItem
	if req.After != "" {
		err = s.database.QueryRow(ctx, `SELECT i.node_id,i.version_no,i.name FROM policy_batches b
 JOIN policy_batch_items i ON b.id=i.batch_id WHERE b.id=? AND b.actor_id=? AND b.owner_id=? AND b.kind=?
 AND b.target_id=? AND b.root_name=? AND b.source_path=? AND i.position=?`, req.After, b.Actor, b.Owner, b.Kind, b.Target, b.Root, b.Path, batchSize).Scan(&after.Node, &after.Version, &after.Name)
		if err == sql.ErrNoRows {
			return nil, errInvalid("上一批次与扫描范围不符")
		}
		if err != nil {
			return nil, err
		}
	}
	switch b.Kind {
	case "move":
		if (len(req.Nodes) == 0 && req.Source == "") || len(req.Nodes) > batchSize || req.Source == b.Target {
			return nil, errInvalid("请选择源存储或文件，并更换目标存储")
		}
		err = s.previewMoves(ctx, &b, req.Nodes, req.Source, rules[0], after)
	case "import":
		if _, ae = s.validateParent(ctx, b.Owner, b.Parent); ae != nil {
			return nil, ae
		}
		err = s.previewImport(ctx, &b, rules[0], after.Name)
	default:
		return nil, errInvalid("请选择迁移或导入")
	}
	if err != nil {
		return nil, err
	}
	if len(b.Items) == 0 {
		return nil, errInvalid("没有符合条件的文件")
	}
	err = s.database.WithTx(ctx, func(tx *db.Tx) error {
		if _, e := b.authorize(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO policy_batches(id,actor_id,kind,target_id,owner_id,parent_id,root_name,source_path,reason,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, b.ID, b.Actor, b.Kind, b.Target, b.Owner, b.Parent, b.Root, b.Path, b.Reason, b.Created)
		if e != nil {
			return e
		}
		for i := range b.Items {
			it := &b.Items[i]
			it.Position = i + 1
			if it.Message != "" {
				it.Status = "conflict"
			} else {
				it.Status = "pending"
			}
			_, e = tx.Exec(ctx, `INSERT INTO policy_batch_items(batch_id,position,name,node_id,node_version,version_no,source_id,source_stamp,size_bytes,status,message) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, b.ID, it.Position, it.Name, it.Node, it.Revision, it.Version, it.Source, it.Stamp, it.Size, it.Status, it.Message)
			if e != nil {
				return e
			}
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Action: "policy.preview", ActorID: uid, TargetType: "policy_batch", TargetID: b.ID, Details: map[string]any{"owner_id": b.Owner, "target_id": b.Target, "reason": b.Reason, "items": len(b.Items)}})
	})
	return b, err
}

func (s *Service) runPolicyBatch(r *http.Request) (any, error) {
	uid, err := batchActor(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	b, err := s.loadBatch(ctx, uid, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if b.Status == "running" || b.Status == "queued" {
		return nil, errConflict("批次已在队列中")
	}
	runnable := false
	for _, it := range b.Items {
		if it.Status == "pending" || it.Status == "failed" {
			runnable = true
			break
		}
	}
	if !runnable {
		return nil, errConflict("没有待处理的文件")
	}
	if b.Status == "paused" {
		if err = db.Changed(s.database.Exec(ctx, `UPDATE jobs SET status='queued',stage='queued',attempt=0,error_code='',error_message='',updated_at=? WHERE id=? AND status='paused'`, nowString(), b.Job)); err != nil {
			return nil, err
		}
		b.Status = "queued"
		return b, nil
	}
	if s.jobs == nil {
		return nil, errStorageUnavailable("任务队列不可用")
	}
	job, err := s.jobs.Enqueue(ctx, uid, "policy_batch", map[string]any{"batch_id": b.ID, "actor_id": uid}, httpwrap.RequestID(ctx))
	if err != nil {
		return nil, err
	}
	if _, err = s.database.Exec(context.WithoutCancel(ctx), "UPDATE policy_batches SET job_id=? WHERE id=?", job, b.ID); err != nil {
		return nil, err
	}
	b.Job, b.Status = job, "queued"
	return b, nil
}

func (s *Service) executePolicyBatch(ctx context.Context, payload map[string]any) error {
	id, _ := payload["batch_id"].(string)
	uid, _ := payload["actor_id"].(string)
	b, err := s.loadBatch(ctx, uid, id)
	if err != nil {
		if s.pausePolicyBatch(ctx, b, err) {
			return err
		}
		return errors.New("批次不可用或权限已变更")
	}
	failed := false
	for _, it := range b.Items {
		if it.Status == "done" || it.Status == "conflict" {
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		admin, e := b.authorize(ctx, s.database)
		if e != nil {
			s.pausePolicyBatch(ctx, b, e)
			return e
		}
		if b.Kind == "move" {
			e = s.movePolicyObject(ctx, b, it, admin)
		} else {
			e = s.importPolicyObject(ctx, b, it)
		}
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if s.pausePolicyBatch(ctx, b, e) {
				return e
			}
			failed = true
			msg := "处理失败，请检查文件与目标存储"
			var ae *domain.APIError
			if errors.As(e, &ae) {
				msg = ae.Message
			}
			if _, err = s.database.Exec(ctx, "UPDATE policy_batch_items SET status='failed',message=? WHERE batch_id=? AND position=? AND status<>'done'", msg, id, it.Position); err != nil {
				return err
			}
		}
	}
	if failed {
		return errors.New("部分文件处理失败，请检查迁移清单")
	}
	return nil
}

func (s *Service) pausePolicyBatch(ctx context.Context, b policyBatch, err error) bool {
	var ae *domain.APIError
	if !errors.As(err, &ae) || ae.HTTPStatus != 403 {
		return false
	}
	return db.Changed(s.database.Exec(ctx, `UPDATE jobs SET status='paused',stage='paused',lease_until=NULL,error_code=?,error_message=?,updated_at=?
 WHERE id=(SELECT job_id FROM policy_batches WHERE id=?) AND status='running'`, ae.Code, ae.Message, nowString(), b.ID)) == nil
}

func (b *policyBatch) finishItem(ctx context.Context, tx *db.Tx, it policyItem, node string) error {
	if _, err := b.authorize(ctx, tx); err != nil {
		return err
	}
	if err := db.Changed(tx.Exec(ctx, "UPDATE policy_batch_items SET status='done',message='',node_id=? WHERE batch_id=? AND position=? AND status IN ('pending','failed')", node, b.ID, it.Position)); err != nil {
		return err
	}
	return db.InsertAudit(ctx, tx, domain.AuditEventDTO{Action: "policy." + b.Kind, ActorID: b.Actor, TargetType: "node", TargetID: node, Details: map[string]any{"batch_id": b.ID, "owner_id": b.Owner, "target_id": b.Target, "version_no": it.Version, "reason": b.Reason}})
}

package files

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type checkpoint struct {
	policy string
	object domain.ObjectMeta
}

type copyWork struct {
	*Service
	id, uid, op string
	attempt     int
	plan        copyPlan
	progress    copyProgress
	last        time.Time
	done        map[int]checkpoint
}

func (s *Service) planBatch(ctx context.Context, uid string, p copyPlan, shared bool, job *copyWork) (copyBatch, error) {
	b := copyBatch{shared: shared, autoBase: p.AutoBase, job: job, tree: make([]*copyNodeRow, 0, len(p.Source))}
	var routes *writeRoutes
	var folderPolicy string
	if b.shared {
		var ae *domain.APIError
		routes, ae = s.writeRoutes(ctx, uid, p.Parent)
		if ae != nil {
			return b, ae
		}
		folderPolicy = routes.folderPolicy()
	}
	folders := make(map[string]string)
	tried := make(map[string]bool)
	for i, e := range p.Source {
		if e.ID == p.Parent {
			return b, errInvalid("请选择源目录以外的位置")
		}
		n := &copyNodeRow{id: newID("node"), parent: p.Parent, kind: e.Kind, nodePolicy: e.NodePolicy}
		if i > 0 {
			n.parent = folders[e.ParentID]
			if n.parent == "" {
				return b, errInvalid("目录结构无效")
			}
		} else {
			e.Name = p.Name
		}
		n.name, n.normalized = normalizeName(e.Name)
		switch n.kind {
		case "folder":
			n.fileType, n.color, n.emoji = "folder", e.Color, e.Emoji
			if b.shared {
				n.nodePolicy = folderPolicy
			}
			folders[e.ID] = n.id
		case "file":
			if e.Policy == "" || e.Object.StorageKey == "" || e.Object.SizeBytes < 0 {
				return b, errStorageUnavailable("源文件存储对象不可用")
			}
			n.fileType, n.mediaKind, n.mime = normalizeFileType(e.FileType), e.MediaKind, e.Mime
			n.sourcePolicy, n.sourceKey, n.object, n.policy = e.Policy, e.Object.StorageKey, e.Object, e.Policy
			if b.shared {
				n.mime = sniffMimeByName(n.name, e.Mime)
				var saved checkpoint
				if job != nil {
					saved = job.done[i]
				}
				if saved.policy != "" {
					n.policy, n.nodePolicy = saved.policy, saved.policy
					valid := false
					for k := range routes.rules {
						rule := &routes.rules[k]
						if rule.ID == saved.policy {
							if ae := rule.Check(n.mime, n.object.SizeBytes); ae != nil {
								return b, ae
							}
							rule.Free -= n.object.SizeBytes
							valid = true
							break
						}
					}
					if !valid {
						return b, policyDenied()
					}
				} else {
					clear(tried)
					rule, _, ae := s.selectRoute(ctx, uid, routes, n.mime, n.object.SizeBytes, tried)
					if ae != nil {
						return b, ae
					}
					n.policy, n.nodePolicy = rule.ID, rule.ID
					rule.Free -= n.object.SizeBytes
				}
			}
			b.total += n.object.SizeBytes
		default:
			return b, errInvalid("不支持的项目类型")
		}
		b.tree = append(b.tree, n)
	}
	return b, nil
}

func (w *copyWork) validate(ctx context.Context, q db.Reader) error {
	var entries []SharedEntry
	var err error
	if w.plan.Grant != nil {
		if w.shareReader == nil {
			return errStorageUnavailable("分享服务不可用")
		}
		entries, err = w.shareReader(ctx, q, *w.plan.Grant)
	} else {
		entries, err = w.copyTree(ctx, q, w.uid, w.plan.Source[0].ID)
	}
	if err != nil {
		return err
	}
	if !slices.Equal(w.plan.Source, entries) {
		return versionConflict()
	}
	return nil
}

// RunCopyJob is called only for the attempt claimed by the runner.
func (s *Service) RunCopyJob(ctx context.Context, id string, attempt int) error {
	w := &copyWork{Service: s, id: id, attempt: attempt, done: make(map[int]checkpoint)}
	var raw, role, status string
	err := s.database.QueryRow(ctx, `SELECT j.user_id,u.role,u.status,p.operation_id,p.plan_json FROM jobs j
		JOIN copy_plans p ON p.job_id=j.id JOIN users u ON u.id=j.user_id
		WHERE j.id=? AND j.status='running' AND j.attempt=?`, id, attempt).Scan(&w.uid, &role, &status, &w.op, &raw)
	if err != nil || json.Unmarshal([]byte(raw), &w.plan) != nil || len(w.plan.Source) == 0 {
		return errNotFound()
	}
	if status != "active" {
		return statusErr(403, domain.CodePermissionDenied, "账户已停用", false)
	}
	ctx = domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: w.uid, Role: role})
	if err = s.database.ExpireBenefits(ctx, w.uid); err != nil {
		return err
	}
	w.progress = w.plan.totals()
	if err = w.validate(ctx, s.database); err != nil {
		return err
	}
	if ae := s.checkCopyParent(ctx, s.database, w.uid, w.plan.Parent, w.plan.Grant != nil); ae != nil {
		return ae
	}
	if ae := CheckDAVLock(ctx, s.database, w.uid, w.plan.Parent, false); ae != nil {
		return ae
	}
	if err = w.resume(ctx); err != nil {
		return err
	}
	b, err := s.planBatch(ctx, w.uid, w.plan, w.plan.Grant != nil, w)
	if err != nil {
		return err
	}
	if err = w.report(ctx, "copy"); err != nil {
		return err
	}
	if err = s.publishCopy(ctx, w.uid, b); err != nil {
		var ae *domain.APIError
		if errors.As(err, &ae) || ctx.Err() != nil {
			return err
		}
		return errStorageUnavailable("复制失败，请检查存储后重试")
	}
	s.jobs.(copyQueue).NotifyChange(ctx, id, false)
	return nil
}

func (w *copyWork) resume(ctx context.Context) error {
	if w.op == "" {
		w.op = newID("copy")
		err := w.database.WithTx(ctx, func(tx *db.Tx) error {
			if err := auth.ReserveQuotaTx(ctx, tx, w.uid, w.op, w.progress.Total); err != nil {
				return err
			}
			return db.Changed(tx.Exec(ctx, `UPDATE copy_plans SET operation_id=? WHERE job_id=? AND operation_id=''
				AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND status='running' AND attempt=?)`, w.op, w.id, w.id, w.attempt))
		})
		if err != nil {
			return err
		}
	}
	rows, err := w.database.Query(ctx, `SELECT position,policy_id,object_json FROM copy_stages
		WHERE job_id=? AND discarded=0 AND object_json<>''`, w.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var c checkpoint
		var raw string
		if err := rows.Scan(&i, &c.policy, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &c.object); err != nil {
			return err
		}
		w.done[i] = c
		w.progress.Completed++
		w.progress.Copied += c.object.SizeBytes
	}
	return rows.Err()
}

func (w *copyWork) report(ctx context.Context, stage string) error {
	raw, err := json.Marshal(w.progress)
	if err != nil {
		return err
	}
	pct := 1
	if w.progress.TotalFiles > 0 {
		pct += w.progress.Completed * 97 / w.progress.TotalFiles
	}
	if stage == "publish" {
		pct = 99
	}
	err = db.Changed(w.database.Exec(ctx, `UPDATE jobs SET progress=?,stage=?,result_json=?,updated_at=?
		WHERE id=? AND status='running' AND attempt=?`, pct, stage, string(raw), nowString(), w.id, w.attempt))
	if err == nil {
		w.last = time.Now()
		w.jobs.(copyQueue).NotifyChange(ctx, w.id, false)
	}
	return err
}

func (w *copyWork) write(ctx context.Context, pos int, n *copyNodeRow, src, dst domain.StorageDriver) error {
	err := db.Changed(w.database.Exec(ctx, `INSERT INTO copy_stages(job_id,attempt,position,policy_id,storage_key)
		SELECT id,attempt,?,?,? FROM jobs WHERE id=? AND status='running' AND attempt=?`, pos, n.policy, n.object.StorageKey, w.id, w.attempt))
	if err != nil {
		return err
	}
	if err = n.transfer(ctx, src, dst); err == nil {
		err = w.checkpoint(ctx, pos, n)
	}
	if err != nil {
		// A remote copy can finish after another worker swept its canceled
		// write. Re-register only unpublished keys, preserving durable progress.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, pending := w.database.Exec(cleanup, `INSERT INTO copy_stages(job_id,attempt,position,policy_id,storage_key,discarded)
			SELECT ?,?,?,?,?,1 WHERE NOT EXISTS(SELECT 1 FROM objects WHERE storage_key=?)
			ON CONFLICT(job_id,attempt,position) DO UPDATE SET discarded=1,storage_key=excluded.storage_key
			WHERE copy_stages.object_json=''`, w.id, w.attempt, pos, n.policy, n.object.StorageKey, n.object.StorageKey)
		return errors.Join(err, pending)
	}
	w.progress.Completed++
	w.progress.Copied += n.object.SizeBytes
	if w.progress.Completed == 1 || time.Since(w.last) >= 350*time.Millisecond {
		return w.report(ctx, "copy")
	}
	return nil
}

func (w *copyWork) checkpoint(ctx context.Context, pos int, n *copyNodeRow) error {
	raw, err := json.Marshal(n.object)
	if err != nil {
		return err
	}
	return db.Changed(w.database.Exec(ctx, `UPDATE copy_stages SET object_json=?,storage_key=?
		WHERE job_id=? AND attempt=? AND position=? AND discarded=0
		AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND status='running' AND attempt=?)`, string(raw), n.object.StorageKey, w.id, w.attempt, pos, w.id, w.attempt))
}

func (w *copyWork) finish(ctx context.Context, tx *db.Tx, root *copyNodeRow) error {
	if err := w.validate(ctx, tx); err != nil {
		return err
	}
	w.progress.Node, w.progress.Parent, w.progress.Name = root.id, root.parent, root.name
	raw, err := json.Marshal(w.progress)
	if err != nil {
		return err
	}
	if err = db.Changed(tx.Exec(ctx, `UPDATE jobs SET progress=100,stage='completed',status='succeeded',lease_until=NULL,
		result_json=?,updated_at=? WHERE id=? AND status='running' AND attempt=?`, string(raw), nowString(), w.id, w.attempt)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM copy_stages WHERE job_id=? AND object_json<>'' AND discarded=0", w.id); err != nil {
		return err
	}
	if err = db.Changed(tx.Exec(ctx, "DELETE FROM copy_plans WHERE job_id=? AND operation_id=?", w.id, w.op)); err != nil {
		return err
	}
	action := "file.copy"
	if w.plan.Grant != nil {
		action = "share.save"
	}
	return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: w.uid, ActorRole: domain.PrincipalFromContext(ctx).Role,
		Action: action, TargetType: "node", TargetID: root.id, Details: map[string]any{"job_id": w.id, "parent_id": root.parent, "node_count": len(w.plan.Source)}})
}

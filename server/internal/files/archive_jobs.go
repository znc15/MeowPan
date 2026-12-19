package files

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type archiveRequest struct {
	IDs    []string `json:"node_ids"`
	Parent string   `json:"parent_id"`
	Name   string   `json:"name"`
	Policy string   `json:"policy_id"`
}
type archiveWork struct {
	*Service
	archiveRequest
	uid, id, kind string
	attempt, last int
}

func (s *Service) queueArchive(r *http.Request) (any, error) {
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	var req archiveRequest
	if ae := httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	kind := path.Base(r.URL.Path)
	if s.jobs == nil {
		return nil, errStorageUnavailable("任务服务未启用")
	}
	if len(req.IDs) == 0 || len(req.IDs) > 1000 {
		return nil, errInvalid("请选择 1 至 1000 项")
	}
	req.Name, _ = normalizeName(req.Name)
	if kind == "compress" && req.Name != "" && !strings.EqualFold(path.Ext(req.Name), ".zip") {
		req.Name += ".zip"
	}
	if !safeName(req.Name) {
		return nil, errInvalid("名称无效")
	}
	parent, ae := s.validateParent(ctx, p.UserID, req.Parent)
	if ae != nil {
		return nil, ae
	}
	req.Parent = parent
	if exists, err := s.nameConflict(ctx, p.UserID, parent, req.Name, ""); err != nil {
		return nil, err
	} else if exists {
		return nil, errConflict("目标目录内已有同名项目")
	}
	parents := make(map[string]string, len(req.IDs))
	for _, id := range req.IDs {
		if _, ok := parents[id]; ok {
			return nil, errInvalid("请勿重复选择同一项目")
		}
		n, _, ae := s.loadOwnedNode(ctx, p.UserID, id, false)
		if ae != nil {
			return nil, ae
		}
		if kind == "extract" && (n.Kind != "file" || !strings.EqualFold(path.Ext(n.DisplayName), ".zip")) {
			return nil, errInvalid("请选择 ZIP 压缩包")
		}
		parents[id] = n.ParentID
	}
	// Search results can select both a directory and one of its descendants.
	// Preserve the directory structure regardless of the order of selection.
	if kind == "compress" && len(req.IDs) > 1 {
		roots := req.IDs[:0]
		ancestors := map[string]string{}
		for _, id := range req.IDs {
			parent := parents[id]
			for parent != "root" && parent != "" {
				if _, selected := parents[parent]; selected {
					break
				}
				next, known := ancestors[parent]
				if !known {
					if err := s.database.QueryRow(ctx, "SELECT parent_id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL", parent, p.UserID).Scan(&next); err != nil {
						return nil, errNotFound()
					}
					ancestors[parent] = next
				}
				parent = next
			}
			if parent == "root" || parent == "" {
				roots = append(roots, id)
			}
		}
		req.IDs = roots
	}
	// A server-generated request ID ties the queue row to this invocation, including retries.
	key := newID("archive")
	jobID, err := s.jobs.Enqueue(ctx, p.UserID, kind, map[string]any{"archive_id": key, "node_ids": req.IDs, "name": req.Name, "parent_id": parent, "policy_id": req.Policy}, key)
	if err != nil {
		return nil, err
	}
	s.recordAudit(ctx, r, p, "file.queue_"+kind, "job", jobID, map[string]any{"count": len(req.IDs)})
	return map[string]string{"job_id": jobID}, nil
}

func (s *Service) archiveJob(ctx context.Context, p map[string]any) error {
	j := &archiveWork{Service: s}
	var raw string
	if err := s.database.QueryRow(ctx, `SELECT id,user_id,kind,attempt,payload_json FROM jobs WHERE request_id=? AND kind IN ('compress','extract') AND status='running'`, p["archive_id"]).Scan(&j.id, &j.uid, &j.kind, &j.attempt, &raw); err != nil || json.Unmarshal([]byte(raw), &j.archiveRequest) != nil {
		return errors.New("归档任务读取失败")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if db.Changed(s.database.Exec(ctx, "UPDATE jobs SET lease_until=? WHERE id=? AND status='running' AND attempt=?", now.UTC().Add(time.Minute).Format(time.RFC3339Nano), j.id, j.attempt)) != nil {
					stop()
					return
				}
			}
		}
	}()
	if err := j.progress(ctx, "parse", 1); err != nil {
		return err
	}
	var err error
	if _, ae := s.validateParent(ctx, j.uid, j.Parent); ae != nil {
		err = ae
	} else if j.kind == "compress" {
		err = j.compress(ctx)
	} else {
		err = j.extract(ctx)
	}
	if err != nil {
		var ae *domain.APIError
		if !errors.As(err, &ae) {
			return errors.New("归档处理失败，请检查存储状态")
		}
		if ae.Retryable {
			return errors.New(ae.Message)
		}
		// A rejected input needs a manual retry after the user resolves the cause.
		if e := db.Changed(s.database.Exec(ctx, `UPDATE jobs SET status='failed',stage='failed',lease_until=NULL,error_code=?,error_message=?,updated_at=? WHERE id=? AND status='running' AND attempt=?`, ae.Code, ae.Message, nowString(), j.id, j.attempt)); e != nil {
			return errors.New(ae.Message)
		}
	}
	j.notify(ctx)
	return nil
}

func (j *archiveWork) notify(ctx context.Context) {
	if runner, ok := j.jobs.(fileAppRunner); ok {
		runner.NotifyChange(ctx, j.id, false)
	}
}

func (j *archiveWork) progress(ctx context.Context, stage string, value int) error {
	if value <= j.last {
		return ctx.Err()
	}
	j.last = value
	if err := db.Changed(j.database.Exec(ctx, "UPDATE jobs SET stage=?,progress=?,updated_at=? WHERE id=? AND status='running' AND attempt=?", stage, value, nowString(), j.id, j.attempt)); err != nil {
		return errors.New("任务已取消")
	}
	j.notify(ctx)
	return nil
}

// Finish publishes the output and relinquishes the worker lease in the same commit.
func (j *archiveWork) finish(ctx context.Context, tx *db.Tx, id string) error {
	raw, _ := json.Marshal(map[string]string{"node_id": id})
	return db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,status='succeeded',stage='completed',progress=100,lease_until=NULL,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(raw), nowString(), j.id, j.attempt))
}

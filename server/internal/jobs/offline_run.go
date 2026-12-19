package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type btRun struct {
	Run, ID string
	Peer    *btPeer
}

type OfflineExecution struct {
	ExecutorID   string `json:"executor_id"`
	ExecutorName string `json:"executor_name"`
	Engine       string `json:"engine"`
	Region       string `json:"region"`
	Mode         string `json:"mode"`
	Node         string `json:"node_id,omitempty"`
	Saved        int    `json:"saved_count,omitempty"`
}

func (b *btRun) result() OfflineExecution {
	n := b.Peer.n
	return OfflineExecution{ExecutorID: n.ID, ExecutorName: n.Name, Engine: n.Engine, Region: n.Region, Mode: n.mode()}
}

type nodeSnapshot struct {
	Node   taskNode
	Secret string
}

func (r *Runner) readRun(ctx context.Context, job string) (*btRun, error) {
	b := &btRun{}
	var sealed string
	e := r.db.QueryRow(ctx, "SELECT run_id,sealed_node,remote_id FROM offline_runs WHERE job_id=?", job).Scan(&b.Run, &sealed, &b.ID)
	if e != nil {
		return nil, e
	}
	v, e := r.offline.cfg.OpenSecret(sealed, b.Run)
	var snap nodeSnapshot
	if e != nil || json.Unmarshal([]byte(v), &snap) != nil {
		return nil, errors.New("任务节点凭据读取失败")
	}
	snap.Node.secret = snap.Secret
	b.Peer = newPeer(snap.Node)
	return b, nil
}

func (r *Runner) chooseNode(ctx context.Context, nodes []taskNode, preferred, mode string) (taskNode, error) {
	// Reassign only before submission, and never change the storage destination.
	nodes = slices.DeleteFunc(nodes, func(n taskNode) bool { return n.mode() != mode })
	if preferred != "" && !slices.ContainsFunc(nodes, func(n taskNode) bool { return n.ID == preferred }) {
		return taskNode{}, errors.New("所选节点已停用、保存位置或用户组权限已变更")
	}
	score := func(n taskNode) int {
		if n.ID == preferred {
			return 0
		}
		switch n.Health {
		case "online":
			return 1
		case "offline":
			return 3
		}
		return 2
	}
	slices.SortStableFunc(nodes, func(a, b taskNode) int { return score(a) - score(b) })
	var failure error = errors.New("节点未启用或用户组无使用权限")
	for _, n := range nodes {
		if e := r.unlockNode(ctx, &n); e != nil {
			failure = e
			continue
		}
		if n.Mount != "" {
			info, e := os.Stat(n.Mount)
			if e != nil || !info.IsDir() {
				failure = errors.New("worker 无法访问下载目录，请检查挂载路径")
				continue
			}
		}
		if n.ID != legacyAria || len(nodes) > 1 {
			if e := r.checkNodeUnlocked(ctx, n); e != nil {
				failure = e
				continue
			}
		}
		return n, nil
	}
	return taskNode{}, failure
}

func (r *Runner) startRun(ctx context.Context, j *jobRow, n taskNode) (*btRun, error) {
	b := &btRun{Run: "mp-" + uuid.NewString(), Peer: newPeer(n)}
	raw, _ := json.Marshal(nodeSnapshot{Node: n, Secret: n.secret})
	sealed, e := r.offline.cfg.Seal(string(raw), b.Run)
	if e != nil {
		return nil, e
	}
	result, _ := json.Marshal(b.result())
	e = r.db.WithTx(ctx, func(tx *db.Tx) error {
		if err := db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(result), domain.NowUTC(), j.ID, j.Attempt)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO offline_runs(job_id,run_id,node_id,sealed_node) VALUES(?,?,?,?)", j.ID, b.Run, n.ID, sealed); err != nil {
			return err
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: j.UserID, Action: "offline.dispatch", TargetType: "job", TargetID: j.ID, Details: map[string]any{"executor_id": n.ID, "mode": n.mode()}})
	})
	if e != nil {
		return nil, errors.New("下载节点分配失败")
	}
	return b, nil
}

func (r *Runner) bitTorrent(ctx context.Context, j *jobRow, p map[string]any, raw string, nodes []taskNode, limit int64) error {
	preferred, _ := p["node_id"].(string)
	mode, _ := p["mode"].(string)
	if mode == "" {
		mode = "node"
	}
	b, e := r.readRun(ctx, j.ID)
	fresh := errors.Is(e, sql.ErrNoRows)
	if fresh {
		n, err := r.chooseNode(ctx, nodes, preferred, mode)
		if err != nil {
			return err
		}
		b, e = r.startRun(ctx, j, n)
	} else if e == nil && !slices.ContainsFunc(nodes, func(n taskNode) bool { return n.ID == b.Peer.n.ID && n.mode() == mode }) {
		return errors.New("原节点已停用或用户组权限已变更")
	}
	if e != nil {
		return errors.New("任务节点记录不可用")
	}
	if !fresh && b.ID == "" {
		s, err := b.Peer.status(ctx, b.Run, "")
		if err == nil {
			b.ID = s.ID
		} else if errors.Is(err, errNoTask) {
			fresh = true
		} else {
			return err
		}
	}
	if fresh {
		if e = UpdateProgress(ctx, "fetch", 2); e != nil {
			return e
		}
		b.ID, e = b.Peer.add(ctx, b.Run, raw, p["source"] == "torrent")
		if e != nil {
			return e
		}
	}
	saveID := func() error {
		return db.Changed(r.db.Exec(ctx, "UPDATE offline_runs SET remote_id=?,suspended=0 WHERE run_id=? AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND status='running' AND attempt=?)", b.ID, b.Run, j.ID, j.Attempt))
	}
	if e = saveID(); e != nil {
		return errors.New("下载任务状态已变更")
	}
	last := -1
	for tries := 0; ; tries++ {
		s, err := b.Peer.status(ctx, b.Run, b.ID)
		if err != nil {
			// qBittorrent registers a newly added torrent asynchronously.
			if b.Peer.n.Engine != "qbittorrent" || !errors.Is(err, errNoTask) || tries >= 10 {
				return err
			}
		} else {
			if s.ID != b.ID {
				b.ID = s.ID
				if e = saveID(); e != nil {
					return errors.New("下载任务状态已变更")
				}
			}
			if s.Stopped {
				return errors.New("节点下载失败，请检查种子、磁盘或任务状态")
			}
			if s.Total > limit || s.Completed > limit {
				return errors.New("超过离线下载大小上限")
			}
			if s.Done {
				if mode == "node" {
					if b.Peer.n.Engine == "qbittorrent" && !s.Paused {
						return b.Peer.control(ctx, s.ID, "pause")
					}
					return nil
				}
				if e = UpdateProgress(ctx, "verify", 80); e != nil {
					return e
				}
				if b.Peer.n.Engine == "qbittorrent" {
					s.Files, e = b.Peer.qbFiles(ctx, s.ID)
					if e != nil {
						return e
					}
				}
				return r.importFiles(ctx, j, p, b, s.Files, limit)
			}
			if s.Paused {
				if e = b.Peer.control(ctx, s.ID, "resume"); e != nil {
					return e
				}
			}
			end := 79
			if mode == "node" {
				end = 99
			}
			progress := max(2, min(end, int(float64(end)*float64(s.Completed)/float64(max(1, s.Total)))))
			if progress != last {
				if e = UpdateProgress(ctx, "fetch", progress); e != nil {
					return errors.New("任务已停止")
				}
				last = progress
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Paused downloads retain their handles. Terminal tasks only relinquish files
// in their own generated directory, after the peer has stopped using them.
func (r *Runner) settleRun(ctx context.Context, job string) error {
	b, e := r.readRun(ctx, job)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	var status, updated string
	if e = r.db.QueryRow(ctx, "SELECT status,updated_at FROM jobs WHERE id=?", job).Scan(&status, &updated); e != nil {
		return e
	}
	if status == "running" || status == "queued" {
		return nil
	}
	peer := b.Peer
	if status != "succeeded" || peer.n.Mount != "" {
		s, err := peer.status(ctx, b.Run, b.ID)
		if errors.Is(err, errNoTask) && peer.n.Engine == "qbittorrent" && (b.ID == "" || b.ID == b.Run) {
			// A canceled add may still be entering the peer's queue.
			if when, ok := parseTimeStr(updated); ok && time.Since(when) < 10*time.Second {
				return nil
			}
		}
		if errors.Is(err, errOwnership) && peer.n.Engine == "qbittorrent" {
			// Duplicate torrents may already belong to a different save path.
			// Forget this dispatch without touching that torrent or its files.
			_, e = r.db.Exec(ctx, "DELETE FROM offline_runs WHERE run_id=?", b.Run)
			return e
		}
		if err != nil && !errors.Is(err, errNoTask) && !s.Done {
			return err
		}
		if status == "paused" {
			if err == nil && !s.Done && !s.Paused && !s.Stopped {
				if e = peer.control(ctx, s.ID, "pause"); e != nil {
					return e
				}
			}
			_, e = r.db.Exec(ctx, "UPDATE offline_runs SET suspended=1 WHERE run_id=?", b.Run)
			return e
		}
		if err == nil && (peer.n.Engine == "qbittorrent" || !s.Done && !s.Stopped) {
			if e = peer.control(ctx, s.ID, "remove"); e != nil {
				return e
			}
		}
		if peer.n.Mount != "" {
			root, err := os.OpenRoot(peer.n.Mount)
			if err != nil {
				return errors.New("无法打开节点挂载目录")
			}
			defer root.Close()
			if err = root.RemoveAll(b.Run); err != nil {
				return errors.New("清理离线临时目录失败")
			}
		}
	}
	return r.db.WithTx(ctx, func(tx *db.Tx) error {
		if status == "succeeded" {
			if _, err := tx.Exec(ctx, "DELETE FROM offline_seeds WHERE job_id=?", job); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM offline_saved WHERE job_id=?", job); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM offline_runs WHERE run_id=?", b.Run)
		return err
	})
}

func (r *Runner) reconcileOffline(ctx context.Context) {
	rows, e := r.db.Query(ctx, `SELECT j.id FROM jobs j JOIN offline_runs b ON b.job_id=j.id
 WHERE j.status IN ('failed','succeeded','canceled') OR (j.status='paused' AND b.suspended=0)`)
	if e != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := r.settleRun(ctx, id); err != nil {
			r.logger.Warn("offline cleanup pending", "job", id)
		}
	}
}

func (r *Runner) maintainOffline(ctx context.Context) {
	sweep := time.NewTicker(10 * time.Second)
	beat := time.NewTicker(time.Minute)
	defer beat.Stop()
	defer sweep.Stop()
	r.reconcileOffline(ctx)
	r.heartbeat(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C:
			r.reconcileOffline(ctx)
		case <-beat.C:
			r.heartbeat(ctx)
		}
	}
}

package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type btRun struct {
	Run, ID string
	Peer    *btPeer
}

const maxOfflineFileProgress = 100

type OfflineFileProgress struct {
	Name      string `json:"name"`
	Size      string `json:"size"`
	Completed string `json:"completed"`
	Status    string `json:"status"` // pending | downloading | downloaded | importing | saved
}

type OfflineExecution struct {
	ExecutorID       string                `json:"executor_id"`
	ExecutorName     string                `json:"executor_name"`
	Engine           string                `json:"engine"`
	Region           string                `json:"region"`
	Mode             string                `json:"mode"`
	Node             string                `json:"node_id,omitempty"`
	Saved            int                   `json:"saved_count,omitempty"`
	PreferredName    string                `json:"preferred_name,omitempty"`
	Reassigned       bool                  `json:"reassigned,omitempty"`
	Downloaded       string                `json:"downloaded_bytes,omitempty"`
	Total            string                `json:"total_bytes,omitempty"`
	Phase            string                `json:"phase,omitempty"`
	DownloadSpeedBps string                `json:"download_speed_bps,omitempty"`
	UploadSpeedBps   string                `json:"upload_speed_bps,omitempty"`
	Connections      int                   `json:"connections,omitempty"`
	NumSeeders       int                   `json:"num_seeders,omitempty"`
	RemoteError      string                `json:"remote_error,omitempty"`
	TotalFiles       int                   `json:"total_files,omitempty"`
	CurrentFile      string                `json:"current_file,omitempty"`
	ImportedBytes    string                `json:"imported_bytes,omitempty"`
	ImportSpeedBps   string                `json:"import_speed_bps,omitempty"`
	Files            []OfflineFileProgress `json:"files,omitempty"`
	FilesTruncated   bool                  `json:"files_truncated,omitempty"`
}

func (b *btRun) result(p map[string]any) OfflineExecution {
	n := b.Peer.n
	id, _ := p["node_id"].(string)
	name, _ := p["preferred_name"].(string)
	return OfflineExecution{ExecutorID: n.ID, ExecutorName: n.Name, Engine: n.Engine, Region: n.Region,
		Mode: n.mode(), PreferredName: name, Reassigned: id != "" && id != n.ID}
}

func (b *btRun) dispatchResult(j *jobRow, p map[string]any) OfflineExecution {
	result := b.result(p)
	// The worker may have already committed some files before a retry.
	var previous OfflineExecution
	if j.Attempt > 1 && json.Unmarshal([]byte(j.ResultJSON), &previous) == nil && previous.Saved > 0 {
		result.Node, result.Saved = previous.Node, previous.Saved
	}
	return result
}

func (e *OfflineExecution) bytes(done, total int64) {
	e.Downloaded = strconv.FormatInt(done, 10)
	e.Total = ""
	if total >= 0 {
		e.Total = strconv.FormatInt(total, 10)
	}
}

func (e *OfflineExecution) applyRemoteStatus(s remoteStatus) {
	e.DownloadSpeedBps = strconv.FormatInt(max(int64(0), s.DownloadSpeed), 10)
	e.UploadSpeedBps = strconv.FormatInt(max(int64(0), s.UploadSpeed), 10)
	e.Connections = max(0, s.Connections)
	e.NumSeeders = max(0, s.NumSeeders)
	if strings.TrimSpace(s.ErrorMessage) != "" {
		e.RemoteError = SanitizeJobErrorMessage(s.ErrorMessage)
	} else {
		e.RemoteError = ""
	}
	switch {
	case s.Done:
		e.Phase = "verifying"
	case s.Total <= 0 && len(s.Files) == 0:
		e.Phase = "metadata"
	case len(s.Files) == 1 && strings.HasPrefix(s.Files[0].Name, "[METADATA]"):
		e.Phase = "metadata"
	default:
		e.Phase = "downloading"
	}
	e.TotalFiles = len(s.Files)
	e.FilesTruncated = len(s.Files) > maxOfflineFileProgress
	if len(s.Files) > 0 {
		limit := min(len(s.Files), maxOfflineFileProgress)
		files := make([]OfflineFileProgress, 0, limit)
		for _, f := range s.Files[:limit] {
			st := "pending"
			if s.Done || (f.Size > 0 && f.Completed >= f.Size) {
				st = "downloaded"
			} else if f.Completed > 0 || s.DownloadSpeed > 0 {
				st = "downloading"
			}
			files = append(files, OfflineFileProgress{
				Name:      f.Name,
				Size:      strconv.FormatInt(max(int64(0), f.Size), 10),
				Completed: strconv.FormatInt(max(int64(0), f.Completed), 10),
				Status:    st,
			})
		}
		e.Files = files
	} else {
		e.Files = nil
	}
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
	// Within the same health tier, prefer the least busy eligible downloader.
	var active map[string]int
	if len(nodes) > 1 && preferred == "" {
		rows, err := r.db.Query(ctx, `SELECT b.node_id,COUNT(*) FROM offline_runs b
			JOIN jobs j ON j.id=b.job_id WHERE j.status='running' GROUP BY b.node_id`)
		if err != nil {
			return taskNode{}, errors.New("无法读取下载节点负载")
		}
		active = make(map[string]int)
		for rows.Next() {
			var id string
			var count int
			if err := rows.Scan(&id, &count); err != nil {
				rows.Close()
				return taskNode{}, err
			}
			active[id] = count
		}
		rows.Close()
		if rows.Err() != nil {
			return taskNode{}, rows.Err()
		}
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
	slices.SortStableFunc(nodes, func(a, b taskNode) int {
		if d := score(a) - score(b); d != 0 {
			return d
		}
		return active[a.ID] - active[b.ID]
	})
	var failure error = errors.New("节点未启用或用户组无使用权限")
	for _, n := range nodes {
		if ctx.Err() != nil {
			return taskNode{}, ctx.Err()
		}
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

func (r *Runner) startRun(ctx context.Context, j *jobRow, n taskNode, payload map[string]any) (*btRun, error) {
	b := &btRun{Run: "mp-" + uuid.NewString(), Peer: newPeer(n)}
	raw, _ := json.Marshal(nodeSnapshot{Node: n, Secret: n.secret})
	sealed, e := r.offline.cfg.Seal(string(raw), b.Run)
	if e != nil {
		return nil, e
	}
	result, _ := json.Marshal(b.dispatchResult(j, payload))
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
		b, e = r.startRun(ctx, j, n, p)
	} else if e == nil && !slices.ContainsFunc(nodes, func(n taskNode) bool { return n.ID == b.Peer.n.ID && n.mode() == mode }) {
		return errors.New("原节点已停用或用户组权限已变更")
	}
	if e != nil {
		return errors.New("任务节点记录不可用")
	}
	execution := b.dispatchResult(j, p)
	if !fresh {
		s, err := b.Peer.status(ctx, b.Run, b.ID)
		if errors.Is(err, errNoTask) || (err == nil && s.Stopped) {
			if b.Peer.n.Engine == "aria2" {
				gids := make([]string, 0, 3+len(s.MetaGIDs))
				gids = append(gids, s.ID, b.ID, ariaID(b.Run))
				gids = append(gids, s.MetaGIDs...)
				_ = b.Peer.removeAriaAll(ctx, gids...)
			}
			if b.Peer.n.Mount != "" {
				if root, rerr := os.OpenRoot(b.Peer.n.Mount); rerr == nil {
					_ = root.RemoveAll(b.Run)
					_ = root.Close()
				}
			}
			if _, derr := r.db.Exec(ctx, "DELETE FROM offline_runs WHERE run_id=?", b.Run); derr != nil {
				return errors.New("清理旧下载记录失败")
			}
			n, cerr := r.chooseNode(ctx, nodes, preferred, mode)
			if cerr != nil {
				return cerr
			}
			b, e = r.startRun(ctx, j, n, p)
			if e != nil {
				return e
			}
			execution = b.dispatchResult(j, p)
			fresh = true
		} else if err != nil {
			return err
		} else if b.ID == "" {
			b.ID = s.ID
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
	var lastUpdate time.Time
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
				if b.Peer.n.Engine == "aria2" && len(s.MetaGIDs) > 0 {
					_ = b.Peer.removeAriaAll(ctx, s.MetaGIDs...)
				}
			}
			execution.applyRemoteStatus(s)
			if s.Stopped {
				_ = updateProgress(ctx, "fetch", max(2, last), &execution)
				if execution.RemoteError != "" {
					return fmt.Errorf("节点下载失败: %s", execution.RemoteError)
				}
				return errors.New("节点下载失败，请检查种子、磁盘或任务状态")
			}
			if s.Total > limit || s.Completed > limit {
				return errors.New("超过离线下载大小上限")
			}
			total := s.Total
			if total <= 0 && !s.Done {
				// The peer may still be fetching the torrent manifest.
				total = -1
			}
			execution.bytes(s.Completed, total)
			if s.Done {
				if mode == "node" {
					execution.Phase = "completed"
					execution.DownloadSpeedBps = "0"
					execution.UploadSpeedBps = "0"
					if e = updateProgress(ctx, "fetch", 99, &execution); e != nil {
						return e
					}
					if b.Peer.n.Engine == "qbittorrent" && !s.Paused {
						return b.Peer.control(ctx, s.ID, "pause")
					}
					return nil
				}
				execution.Phase = "verifying"
				if e = updateProgress(ctx, "verify", 80, &execution); e != nil {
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
			progress := 2
			if s.Total > 0 {
				progress = max(2, min(end, int(float64(end)*float64(s.Completed)/float64(s.Total))))
			}
			if progress != last || time.Since(lastUpdate) >= 1500*time.Millisecond {
				if e = updateProgress(ctx, "fetch", progress, &execution); e != nil {
					return errors.New("任务已停止")
				}
				last, lastUpdate = progress, time.Now()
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
		if peer.n.Engine == "aria2" {
			gids := make([]string, 0, 3+len(s.MetaGIDs))
			gids = append(gids, s.ID, b.ID, ariaID(b.Run))
			gids = append(gids, s.MetaGIDs...)
			if e = peer.removeAriaAll(ctx, gids...); e != nil {
				return e
			}
		} else if err == nil {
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
			if err = root.RemoveAll(b.Run); err != nil && !errors.Is(err, os.ErrNotExist) {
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

// SettleOfflineJob runs best-effort peer and temporary directory cleanup for a terminal offline download job.
func (r *Runner) SettleOfflineJob(ctx context.Context, id string) {
	if r == nil || r.db == nil || r.offline == nil {
		return
	}
	var kind, status string
	if err := r.db.QueryRow(ctx, "SELECT kind,status FROM jobs WHERE id=?", id).Scan(&kind, &status); err != nil {
		return
	}
	if kind != "offline_download" || status == domain.JobQueued || status == domain.JobRunning || status == domain.JobPaused {
		return
	}
	if err := r.settleRun(ctx, id); err != nil {
		r.logger.Warn("offline cleanup before delete failed", "job", id, "err", err)
	}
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
			r.logger.Warn("offline cleanup pending", "job", id, "err", err)
		}
	}
}

func runPeriodic(ctx context.Context, interval time.Duration, run func(context.Context)) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			run(ctx)
			timer.Reset(interval)
		}
	}
}

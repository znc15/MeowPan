package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"golang.org/x/text/unicode/norm"
)

func (r *Runner) importFiles(ctx context.Context, j *jobRow, p map[string]any, b *btRun, list []remoteFile, limit int64) error {
	if len(list) == 0 || len(list) > 4096 {
		return errors.New("下载文件列表为空或超过 4096 项")
	}
	mount, e := os.OpenRoot(b.Peer.n.Mount)
	if e != nil {
		return errors.New("下载目录挂载不可用")
	}
	defer mount.Close()
	dir, e := mount.Lstat(b.Run)
	if e != nil || !dir.IsDir() {
		return errors.New("找不到任务目录，请检查节点下载路径与挂载路径")
	}
	root, e := mount.OpenRoot(b.Run)
	if e != nil {
		return errors.New("无法打开任务目录")
	}
	defer root.Close()
	var total int64
	seen := map[string]bool{}
	for i, f := range list {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, ":\r\n\x00") || seen[name] {
			return errOwnership
		}
		seen[name] = true
		list[i].Name = name
		if f.Size < 0 || f.Size > limit-total {
			return errors.New("超过离线下载大小上限")
		}
		total += f.Size
		info, err := root.Lstat(filepath.FromSlash(name))
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return errors.New("节点文件缺失或大小不符，请检查共享目录")
		}
	}
	policy := p["policy_id"].(string)
	parent := p["parent_id"].(string)
	if parent == "" {
		parent = "root"
	}
	var free int64
	var def string
	if e = r.db.QueryRow(ctx, "SELECT u.quota_limit_bytes-u.quota_used_bytes-u.quota_reserved_bytes,g.default_policy_id FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=?", j.UserID).Scan(&free, &def); e != nil {
		return errors.New("无法读取可用空间")
	}
	// Only directory metadata needs a concrete policy. An empty file policy
	// lets StoreStream resolve the nearest folder preference and group rules.
	folderPolicy := policy
	if folderPolicy == "" {
		folderPolicy = def
	}
	saved := map[string]string{}
	rows, e := r.db.Query(ctx, "SELECT relative_path,node_id FROM offline_saved WHERE job_id=?", j.ID)
	if e != nil {
		return errors.New("无法读取转存进度")
	}
	for rows.Next() {
		var name, id string
		if e = rows.Scan(&name, &id); e != nil {
			break
		}
		saved[name] = id
	}
	rows.Close()
	if e != nil || rows.Err() != nil {
		return errors.New("无法读取转存进度")
	}
	// The peer's manifest may arrive in a different order on retry.
	res := b.result(p)
	res.bytes(total, total)
	required := total
	for _, f := range list {
		if id := saved[f.Name]; id != "" {
			required -= f.Size
			res.Saved++
			if res.Node == "" {
				res.Node = id
			}
		}
	}
	if required > free {
		return errors.New("可用空间不足")
	}
	var offset int64
	last := 80
	folders := map[string]string{".": parent}
	for _, f := range list {
		sizeBefore := offset
		offset += f.Size
		if saved[f.Name] != "" {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dest := parent
		prefix := "."
		if folder := path.Dir(f.Name); folder != "." {
			for _, segment := range strings.Split(folder, "/") {
				prefix = path.Join(prefix, segment)
				if folders[prefix] == "" {
					id, err := r.offlineFolder(ctx, j, dest, folderPolicy, segment)
					if err != nil {
						return err
					}
					folders[prefix] = id
				}
				dest = folders[prefix]
			}
		}
		file, err := root.Open(filepath.FromSlash(f.Name))
		if err != nil {
			return errors.New("无法读取节点文件")
		}
		in := files.StreamWrite{User: j.UserID, Parent: dest, Policy: policy, Name: path.Base(f.Name), Size: f.Size, Max: limit, Source: "offline"}
		in.Progress = func(stage string, n int64) error {
			pct := 81 + int(18*float64(sizeBefore+n)/float64(max(1, total)))
			if pct <= last {
				return nil
			}
			last = pct
			return UpdateProgress(ctx, "store", pct)
		}
		in.Finish = func(tx *db.Tx, node string) error {
			if _, err := tx.Exec(ctx, "INSERT INTO offline_saved(job_id,relative_path,node_id) VALUES(?,?,?)", j.ID, f.Name, node); err != nil {
				return err
			}
			if res.Node == "" {
				res.Node = node
			}
			res.Saved++
			result, _ := json.Marshal(res)
			if res.Saved == len(list) {
				return db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,status='succeeded',stage='completed',progress=100,lease_until=NULL,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(result), domain.NowUTC(), j.ID, j.Attempt))
			}
			return db.Changed(tx.Exec(ctx, "UPDATE jobs SET result_json=?,updated_at=? WHERE id=? AND status='running' AND attempt=?", string(result), domain.NowUTC(), j.ID, j.Attempt))
		}
		_, err = r.offline.store.StoreStream(ctx, in, file)
		file.Close()
		if err != nil {
			var ae *domain.APIError
			if errors.As(err, &ae) {
				return errors.New(ae.Message)
			}
			return errors.New("节点文件转存失败")
		}
		r.broadcastJob(ctx, j.ID)
	}
	return nil
}

func (r *Runner) offlineFolder(ctx context.Context, j *jobRow, parent, policy, name string) (string, error) {
	name = norm.NFC.String(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return "", errors.New("种子内目录名称无效")
	}
	var id string
	e := r.db.WithTx(ctx, func(tx *db.Tx) error {
		if ae := files.CheckDAVLock(ctx, tx, j.UserID, parent, false); ae != nil {
			return ae
		}
		var check int
		if e := tx.QueryRow(ctx, "SELECT 1 FROM jobs WHERE id=? AND status='running' AND attempt=?", j.ID, j.Attempt).Scan(&check); e != nil {
			return e
		}
		if parent != "root" {
			if e := tx.QueryRow(ctx, "SELECT 1 FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL", parent, j.UserID).Scan(&check); e != nil {
				return e
			}
		}
		e := tx.QueryRow(ctx, "SELECT id FROM nodes WHERE owner_id=? AND parent_id=? AND normalized_name=? AND kind='folder' AND deleted_at IS NULL", j.UserID, parent, name).Scan(&id)
		if e != sql.ErrNoRows {
			return e
		}
		id = "node-" + uuid.NewString()
		now := domain.NowUTC()
		if _, e = tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,etag,created_at,updated_at)
   VALUES(?,?,?,?,?,?,'folder','folder',?,?,?,?)`, id, j.UserID, j.UserID, parent, name, name, policy, id, now, now); e != nil {
			return e
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: j.UserID, Action: "folder.create", TargetType: "node", TargetID: id})
	})
	if e != nil {
		return "", errors.New("创建转存目录失败，请检查目标目录和同名文件")
	}
	return id, nil
}

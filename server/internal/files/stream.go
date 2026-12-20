package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// StreamWrite spools once for drivers needing a known size. Finish joins the same
// transaction as the object, node, version and quota (e.g. the offline job fence).
type StreamWrite struct {
	User, Parent, Policy, Name, Mime, Source string
	Existing                                 *domain.NodeDTO
	Size, Max                                int64
	Progress                                 func(string, int64) error
	Finish                                   func(*db.Tx, string) error
	restore                                  *versionObject
}

func (s *Service) StoreStream(ctx context.Context, in StreamWrite, body io.Reader) (string, error) {
	uid := in.User
	parent, ae := s.validateParent(ctx, uid, in.Parent)
	if ae != nil {
		return "", ae
	}
	name, norm := normalizeName(in.Name)
	if !safeName(name) {
		return "", errInvalid("文件名无效")
	}
	mime := sniffMimeByName(name, in.Mime)
	reuse := in.restore != nil && in.restore.policy == in.Policy
	physicalSize := in.Size
	if reuse {
		physicalSize = 0
	}
	policy, d, info, ae := s.resolveWritePolicy(ctx, uid, parent, in.Policy, mime, physicalSize)
	if ae != nil {
		return "", ae
	}
	var credit, available, groupMax int64
	var keep int
	target := parent
	id, version := newID("node"), 1
	if n := in.Existing; n != nil {
		if n.Kind != "file" {
			return "", errInvalid("请选择文件")
		}
		if n.Locked {
			return "", fileLocked()
		}
		target = n.ID
		if err := s.database.QueryRow(ctx, `SELECT history_limit FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL AND version=?`, n.ID, uid, n.Version).Scan(&keep); err != nil {
			if err == sql.ErrNoRows {
				return "", versionConflict()
			}
			return "", err
		}
		// Only bytes pruned by this commit can offset the reservation.
		if err := s.database.QueryRow(ctx, "SELECT COALESCE(SUM(size_bytes),0) FROM node_versions WHERE "+expiredVersions, n.ID, n.ID, keep).Scan(&credit); err != nil {
			return "", err
		}
		id = n.ID
		version = n.Version + 1
	}
	if ae := CheckDAVLock(ctx, s.database, uid, target, false); ae != nil {
		return "", ae
	}
	e := s.database.QueryRow(ctx, "SELECT u.quota_limit_bytes-u.quota_used_bytes-u.quota_reserved_bytes,g.max_file_size_bytes FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=? AND u.status='active'", uid).Scan(&available, &groupMax)
	if e != nil {
		return "", e
	}
	limit := s.policyMaxFileSize(info)
	if reuse {
		// The driver limit includes remaining physical capacity, which this reference does not consume.
		limit = in.Size
	}
	for _, n := range []int64{in.Max, groupMax} {
		if n > 0 && n < limit {
			limit = n
		}
	}
	if in.Size > limit {
		return "", errInvalid("超过单文件大小上限")
	}
	limit = min(limit, available+credit)
	if limit < 0 || in.Size > limit {
		return "", errQuota("可用空间不足")
	}
	op := newID("stream")
	reserve := in.Size
	if reserve < 0 {
		reserve = limit
	}
	if ae = s.authSvc.ReserveQuota(ctx, uid, op, max(0, reserve-credit)); ae != nil {
		return "", ae
	}
	committed := false
	defer func() {
		if !committed {
			s.authSvc.ReleaseQuota(context.WithoutCancel(ctx), uid, op)
		}
	}()
	obj := newID("obj")
	key := "m/" + uid + "/" + obj
	var sha string
	var size int64
	var meta *domain.ObjectMeta
	note := in.Source
	if v := in.restore; v != nil {
		note = "restore:" + strconv.Itoa(v.number)
		source := d
		length := v.size
		if reuse {
			length = min(1, length)
		} else {
			source, ae = domain.DriverForIO(ctx, s.storageReg, v.policy)
			if ae != nil {
				return "", ae
			}
		}
		rc, total, err := source.OpenRange(ctx, v.key, 0, length)
		if err != nil || rc == nil {
			return "", errStorageUnavailable("历史版本不可用")
		}
		defer rc.Close()
		if total >= 0 && total != v.size {
			return "", errStorageUnavailable("历史版本大小不一致")
		}
		if reuse {
			obj, size, sha = v.id, v.size, v.sha
			mime = v.mime
		} else {
			body = rc
		}
	}
	if !reuse {
		size, sha, meta, e = putStream(ctx, d, in, body, key, mime, limit)
		if e != nil {
			if ae, ok := e.(*domain.APIError); ok && ae.Code == domain.CodeStorageUnavailable {
				s.invalidateProbe(ctx, policy)
			}
			return "", e
		}
		defer func() {
			if !committed {
				_ = d.DeleteObject(context.WithoutCancel(ctx), key)
			}
		}()
		if meta.SizeBytes != size {
			s.invalidateProbe(ctx, policy)
			return "", errStorageUnavailable("写入大小不一致")
		}
		physicalSize = size
	}
	ft, mk := classifyFileType(name, mime)
	now := nowString()
	etag := computeETag(id, version, now, name)
	e = s.database.WithTx(ctx, func(tx *db.Tx) error {
		var free int64
		if err := tx.QueryRow(ctx, s.forUpdate("SELECT quota_limit_bytes-quota_used_bytes-quota_reserved_bytes FROM users WHERE id=? AND status='active'"), uid).Scan(&free); err != nil {
			return err
		}
		if size-credit > free+max(0, reserve-credit) {
			return errQuota("配额已变化，可用空间不足")
		}
		if ae := CheckDAVLock(ctx, tx, uid, target, false); ae != nil {
			return ae
		}
		if ae := s.checkWritePolicyTx(ctx, tx, uid, policy, mime, physicalSize, ""); ae != nil {
			return ae
		}
		if parent != "root" {
			var check string
			if err := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL"), parent, uid).Scan(&check); err != nil {
				return err
			}
		}
		if !reuse {
			if _, err := tx.Exec(ctx, "INSERT INTO objects(id,policy_id,storage_key,size_bytes,sha256,etag,mime_type,created_at) VALUES(?,?,?,?,?,?,?,?)", obj, policy, key, size, sha, meta.ETag, mime, now); err != nil {
				return err
			}
		}
		if in.Existing == nil {
			_, err := tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,media_kind,object_id,policy_id,size_bytes,sha256,etag,mime_type,created_at,updated_at) VALUES(?,?,?,?,?,?,'file',?,?,?,?,?,?,?,?,?,?)`, id, uid, uid, parent, name, norm, ft, mk, obj, policy, size, sha, etag, mime, now, now)
			if err != nil {
				return errConflict("同名文件已存在")
			}
		} else {
			res, err := tx.Exec(ctx, `UPDATE nodes SET version=?,object_id=?,policy_id=?,size_bytes=?,sha256=?,etag=?,mime_type=?,file_type=?,media_kind=?,updated_at=?
 WHERE owner_id=? AND id=? AND deleted_at IS NULL AND version=? AND locked=0 AND history_limit=? AND policy_id=?`, version, obj, policy, size, sha, etag, mime, ft, mk, now, uid, id, version-1, keep, in.Existing.PolicyID)
			if err != nil {
				return err
			}
			if count, _ := res.RowsAffected(); count == 0 {
				return versionConflict()
			}
			if reuse {
				var present bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM node_versions WHERE node_id=? AND version_no=? AND object_id=?)", id, in.restore.number, obj).Scan(&present); err != nil {
					return err
				}
				if !present {
					return versionConflict()
				}
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,sha256,etag,author_id,note,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", newID("ver"), id, version, obj, size, sha, etag, uid, note, now); err != nil {
			return err
		}
		if in.Existing != nil {
			released, err := pruneVersions(ctx, tx, id, keep+1, now)
			if err != nil {
				return err
			}
			if released != credit {
				return versionConflict()
			}
		}
		if ok, err := s.commitQuotaInTx(ctx, tx, uid, op, size-credit, now); err != nil {
			return err
		} else if !ok {
			return errQuota("配额预留失效")
		}
		if in.Finish != nil {
			if err := in.Finish(tx, id); err != nil {
				return err
			}
		}
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: uid, Action: "file." + in.Source, TargetType: "node", TargetID: id,
			Details: map[string]any{"display_name": name, "parent_id": parent, "version": version}})
	})
	committed = e == nil
	return id, e
}

func putStream(ctx context.Context, d domain.StorageDriver, in StreamWrite, body io.Reader, key, mime string, limit int64) (int64, string, *domain.ObjectMeta, error) {
	f, e := os.CreateTemp("", "meowpan-stream-*")
	if e != nil {
		return 0, "", nil, e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	var size int64
	buf := make([]byte, 128<<10)
	for {
		if e = ctx.Err(); e != nil {
			return 0, "", nil, e
		}
		n, er := body.Read(buf)
		if n > 0 {
			size += int64(n)
			if size > limit || in.Size >= 0 && size > in.Size {
				return 0, "", nil, errInvalid("文件超出大小限制")
			}
			if _, e = f.Write(buf[:n]); e != nil {
				return 0, "", nil, e
			}
			h.Write(buf[:n])
			if in.Progress != nil {
				if e = in.Progress("fetch", size); e != nil {
					return 0, "", nil, e
				}
			}
		}
		if er == io.EOF {
			break
		}
		if er != nil {
			return 0, "", nil, errInvalid("源文件读取失败")
		}
	}
	if in.Progress != nil {
		if e = in.Progress("verify", size); e != nil {
			return 0, "", nil, e
		}
	}
	if in.Size >= 0 && size != in.Size {
		return 0, "", nil, errInvalid("文件大小校验失败")
	}
	sha := fmt.Sprintf("%x", h.Sum(nil))
	if _, e = f.Seek(0, 0); e != nil {
		return 0, "", nil, e
	}

	if in.Progress != nil {
		if e = in.Progress("store", size); e != nil {
			return 0, "", nil, e
		}
	}

	meta, e := d.PutObject(ctx, key, mime, f, size)
	if e != nil || meta == nil {
		return 0, "", nil, errStorageUnavailable("写入存储失败")
	}
	return size, sha, meta, nil
}

func safeName(n string) bool {
	return n != "" && len(n) <= 255 && n != "." && n != ".." && !strings.ContainsAny(n, "/\\:\x00\r\n")
}

func (s *Service) saveContent(r *http.Request) (any, error) {
	ctx := r.Context()
	uid := domain.PrincipalFromContext(ctx).UserID
	n, _, ae := s.loadOwnedNode(ctx, uid, r.PathValue("id"), false)
	if ae != nil {
		return nil, ae
	}
	if match := strings.Trim(r.Header.Get("If-Match"), `"`); match != "" && match != n.ETag && match != strconv.Itoa(n.Version) {
		return nil, domain.NewAPIError(412, domain.CodeVersionConflict, "版本已变化", false)
	}
	ext := strings.ToLower(path.Ext(n.DisplayName))
	text := n.FileType == "code" || strings.HasPrefix(n.MimeType, "text/") || n.MimeType == "application/json"
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".log", ".json", ".ini", ".rst", ".conf":
		text = true
	}
	if !text {
		return nil, errInvalid("仅支持文本文件")
	}
	var req struct {
		Content *string `json:"content"`
	}
	if ae = httpwrap.DecodeJSON(r, &req); ae != nil {
		return nil, ae
	}
	if req.Content == nil {
		return nil, errInvalid("缺少文本内容")
	}
	_, e := s.StoreStream(ctx, StreamWrite{User: uid, Parent: n.ParentID, Name: n.DisplayName, Policy: n.PolicyID, Existing: n, Mime: n.MimeType, Size: int64(len(*req.Content)), Source: "edit"}, strings.NewReader(*req.Content))
	if e != nil {
		return nil, e
	}
	updated, _, ae := s.loadOwnedNode(ctx, uid, n.ID, false)
	if ae != nil {
		return nil, ae
	}
	return updated, nil
}

package files

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

const (
	archiveCount       = 2000
	archiveMax   int64 = 512 << 20
	archiveDepth       = 32
)

type zipSource struct {
	ctx           context.Context
	obj           *appObject
	start, budget int64
	data          []byte
}

// Cache adjacent sections so preview reads only the directory at the tail and
// extraction does not issue an object-store request for every deflate block.
func (s *zipSource) ReadAt(b []byte, offset int64) (int, error) {
	n := 0
	for len(b) > 0 {
		if err := s.ctx.Err(); err != nil {
			return n, err
		}
		if offset < 0 || offset >= s.obj.size {
			return n, io.EOF
		}
		if offset < s.start || offset >= s.start+int64(len(s.data)) {
			length := min(1<<20, s.obj.size-offset)
			if length > s.budget {
				return n, errInvalid("压缩目录超出大小限制")
			}
			s.budget -= length
			data, err := s.obj.read(s.ctx, offset, length)
			if err != nil {
				return n, err
			}
			s.start, s.data = offset, data
		}
		count := copy(b, s.data[offset-s.start:])
		n += count
		offset += int64(count)
		b = b[count:]
	}
	return n, nil
}

func (o *appObject) zipReader(ctx context.Context) (*zip.Reader, error) {
	if o.size > archiveMax {
		return nil, errInvalid("压缩包超过 512 MiB")
	}
	src := &zipSource{ctx: ctx, obj: o, budget: 8 << 20}
	z, err := zip.NewReader(src, o.size)
	if err != nil {
		var ae *domain.APIError
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, errInvalid("ZIP 压缩包损坏或格式不受支持")
	}
	if len(z.File) > archiveCount {
		return nil, errInvalid("压缩包项目超过 2000 项")
	}
	src.budget = archiveMax * 2
	src.data = nil
	return z, nil
}

type archiveItem struct {
	Path       string `json:"path"`
	Folder     bool   `json:"folder"`
	Size       int64  `json:"size_bytes,string"`
	source     *zip.File
	id, parent string
	meta       *domain.ObjectMeta
}
type archiveTree struct {
	Entries    []*archiveItem `json:"entries"`
	Total      int64          `json:"total_bytes,string"`
	byPath     map[string]*archiveItem
	root       string
	compressed int64
}

func newArchiveTree() *archiveTree {
	return &archiveTree{root: newID("node"), Entries: []*archiveItem{}, byPath: map[string]*archiveItem{}}
}

func (t *archiveTree) add(name string, folder bool, f *zip.File) error {
	parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
	if len(parts) > archiveDepth || len(name) > 1024 || !utf8.ValidString(name) {
		return errInvalid("压缩包路径过长或编码无效")
	}
	parent, full := t.root, ""
	for i, part := range parts {
		display, _ := normalizeName(part)
		if !safeName(display) {
			return errInvalid("压缩包包含无效路径")
		}
		if full != "" {
			full += "/"
		}
		full += display
		dir := folder || i < len(parts)-1
		if prev := t.byPath[full]; prev != nil {
			if !dir || !prev.Folder {
				return errConflict("压缩包内存在重名项目：" + full)
			}
			parent = prev.id
			continue
		}
		if len(t.Entries) >= archiveCount {
			return errInvalid("解压项目超过 2000 项")
		}
		e := &archiveItem{Path: full, Folder: dir, id: newID("node"), parent: parent}
		if !dir {
			if f.UncompressedSize64 > uint64(archiveMax-t.Total) {
				return errInvalid("解压总量超过 512 MiB")
			}
			e.Size = int64(f.UncompressedSize64)
			e.source = f
			t.Total += e.Size
		}
		t.Entries = append(t.Entries, e)
		t.byPath[full] = e
		parent = e.id
	}
	return nil
}

func (t *archiveTree) load(ctx context.Context, o *appObject, prefix string) error {
	if o.size > archiveMax-t.compressed {
		return errInvalid("压缩包总量超过 512 MiB")
	}
	t.compressed += o.size
	z, err := o.zipReader(ctx)
	if err != nil {
		return err
	}
	if prefix != "" {
		if err = t.add(prefix, true, nil); err != nil {
			return err
		}
		prefix += "/"
	}
	for _, f := range z.File {
		if f.Flags&1 != 0 || f.Method != zip.Store && f.Method != zip.Deflate {
			return errInvalid("压缩方式或加密格式不受支持")
		}
		if !f.Mode().IsRegular() && !f.Mode().IsDir() {
			return errInvalid("压缩包包含链接或特殊文件")
		}
		if err = t.add(prefix+f.Name, f.Mode().IsDir(), f); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) listArchive(r *http.Request) (any, error) {
	ctx := r.Context()
	o, ae := s.appObject(ctx, domain.PrincipalFromContext(ctx).UserID, r.PathValue("id"))
	if ae != nil {
		return nil, ae
	}
	t := newArchiveTree()
	if err := t.load(ctx, o, ""); err != nil {
		return nil, err
	}
	return t, nil
}

func (j *archiveWork) compress(ctx context.Context) error {
	st, err := db.Settings(ctx, j.database, j.cfg)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "meowpan-zip-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := zip.NewWriter(f)
	seen := map[string]bool{}
	names := map[string]bool{}
	var total int64
	var walk func(string, string, int) error
	walk = func(id, prefix string, depth int) error {
		if seen[id] {
			return nil
		}
		if depth > archiveDepth || len(seen) >= archiveCount {
			return errInvalid("压缩项目超过 2000 项或目录过深")
		}
		seen[id] = true
		n, _, ae := j.loadOwnedNode(ctx, j.uid, id, false)
		if ae != nil {
			return ae
		}
		name := prefix + n.DisplayName
		if len(name) > 1023 || !safeName(n.DisplayName) {
			return errInvalid("压缩路径无效：" + n.DisplayName)
		}
		if names[name] {
			return errConflict("存在重复路径：" + name)
		}
		names[name] = true
		if n.Kind == "folder" {
			name += "/"
			if _, err := z.Create(name); err != nil {
				return err
			}
			children, err := db.Project(ctx, j.database, "SELECT id FROM nodes WHERE parent_id=? AND owner_id=? AND deleted_at IS NULL ORDER BY display_name LIMIT 2001", id, j.uid)
			if err != nil {
				return err
			}
			for _, row := range children {
				if err := walk(row["id"].(string), name, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		o, ae := j.appObject(ctx, j.uid, id)
		if ae != nil {
			return ae
		}
		if o.size > archiveMax-total {
			return errInvalid("压缩源文件超过 512 MiB")
		}
		total += o.size
		out, err := z.Create(name)
		if err != nil {
			return err
		}
		if o.size == 0 {
			return nil
		}
		src, err := o.open(ctx, 0, o.size)
		if err != nil {
			return err
		}
		defer src.Close()
		if _, err = io.CopyN(out, src, o.size); err != nil {
			return errStorageUnavailable("压缩读取失败：" + name)
		}
		return ctx.Err()
	}
	for i, id := range j.IDs {
		if err = j.progress(ctx, "compress", 5+75*i/len(j.IDs)); err != nil {
			return err
		}
		if err = walk(id, "", 1); err != nil {
			return err
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	if err = j.progress(ctx, "store", 85); err != nil {
		return err
	}
	_, err = j.StoreStream(ctx, StreamWrite{User: j.uid, Name: j.Name, Parent: j.Parent, Policy: j.Policy, Source: "compress", Mime: "application/zip", Max: min(archiveMax, st.MaxUploadBytes), Size: size, Finish: func(tx *db.Tx, id string) error { return j.finish(ctx, tx, id) }}, f)
	return err
}

func (j *archiveWork) extract(ctx context.Context) error {
	t := newArchiveTree()
	for i, id := range j.IDs {
		if err := j.progress(ctx, "verify", 2+15*i/len(j.IDs)); err != nil {
			return err
		}
		o, ae := j.appObject(ctx, j.uid, id)
		if ae != nil {
			return ae
		}
		prefix := ""
		if len(j.IDs) > 1 {
			prefix = o.node.DisplayName
		}
		if err := t.load(ctx, o, prefix); err != nil {
			return err
		}
	}
	if ae := CheckDAVLock(ctx, j.database, j.uid, j.Parent, false); ae != nil {
		return ae
	}
	var sample string
	var largest int64
	for _, e := range t.Entries {
		if !e.Folder && e.Size >= largest {
			sample, largest = sniffMimeByName(e.Path, ""), e.Size
		}
	}
	policy, d, _, ae := j.resolveWritePolicy(ctx, j.uid, j.Parent, j.Policy, sample, largest)
	if ae != nil {
		return ae
	}
	rules, ae := j.writeRules(ctx, j.database, j.uid, policy, "", false)
	if ae != nil {
		return ae
	}
	if t.Total > rules[0].Free {
		return errQuota("存储策略可用容量不足")
	}
	for _, e := range t.Entries {
		if !e.Folder {
			if ae := rules[0].Check(sniffMimeByName(e.Path, ""), e.Size); ae != nil {
				ae.Message += "：" + e.Path
				return ae
			}
		}
	}
	var err error
	op := newID("extract")
	if ae := j.authSvc.ReserveQuota(ctx, j.uid, op, t.Total); ae != nil {
		return ae
	}
	committed := false
	var staged []string
	defer func() {
		if !committed {
			cleanup := context.WithoutCancel(ctx)
			j.authSvc.ReleaseQuota(cleanup, j.uid, op)
			for _, key := range staged {
				_ = d.DeleteObject(cleanup, key)
			}
		}
	}()
	for i, e := range t.Entries {
		if err = j.progress(ctx, "extract", 18+75*i/len(t.Entries)); err != nil {
			return err
		}
		if e.Folder {
			continue
		}
		src, err := e.source.Open()
		if err != nil {
			return errInvalid("无法解压：" + e.Path)
		}
		key := "m/" + j.uid + "/" + newID("obj")
		staged = append(staged, key)
		meta, writeErr := d.PutObject(ctx, key, sniffMimeByName(e.Path, ""), io.LimitReader(src, e.Size+1), e.Size)
		// Some drivers stop at the declared length. Read through EOF for zip's integrity check.
		var tail [1]byte
		_, endErr := src.Read(tail[:])
		src.Close()
		if errors.Is(writeErr, zip.ErrChecksum) || errors.Is(writeErr, zip.ErrFormat) || endErr != io.EOF && writeErr == nil {
			return errInvalid("压缩内容损坏：" + e.Path)
		}
		if writeErr != nil || meta == nil || meta.SizeBytes != e.Size {
			j.invalidateProbe(ctx, policy)
			return errStorageUnavailable("解压写入失败：" + e.Path)
		}
		e.meta = meta
		e.meta.StorageKey = key
	}
	if err = j.progress(ctx, "store", 95); err != nil {
		return err
	}
	err = j.publishTree(ctx, t, policy, op, sample, largest)
	committed = err == nil
	return err
}

// Stage immutable blobs first. Publish the entire directory with its versions,
// usage and job result, so a failed extraction never exposes a partial subtree.
func (j *archiveWork) publishTree(ctx context.Context, t *archiveTree, policy, op, sample string, largest int64) error {
	return j.database.WithTx(ctx, func(tx *db.Tx) error {
		var free int64
		if err := tx.QueryRow(ctx, j.forUpdate("SELECT quota_limit_bytes-quota_used_bytes-quota_reserved_bytes FROM users WHERE id=? AND status='active'"), j.uid).Scan(&free); err != nil {
			return err
		}
		if free < 0 {
			return errQuota("可用空间不足")
		}
		if ae := CheckDAVLock(ctx, tx, j.uid, j.Parent, false); ae != nil {
			return ae
		}
		if ae := j.checkWritePolicyTx(ctx, tx, j.uid, policy, sample, largest, ""); ae != nil {
			return ae
		}
		// The policy row stays locked. Check the total and all remaining MIME
		// types against one snapshot rather than rescanning usage per child.
		rules, ae := j.writeRules(ctx, tx, j.uid, policy, "", false)
		if ae != nil {
			return ae
		}
		if t.Total > rules[0].Free {
			return errQuota("存储策略可用容量不足")
		}
		if j.Parent != "root" {
			var check string
			if err := tx.QueryRow(ctx, j.forUpdate("SELECT id FROM nodes WHERE id=? AND owner_id=? AND deleted_at IS NULL AND kind='folder'"), j.Parent, j.uid).Scan(&check); err != nil {
				return errInvalid("目标目录已变化")
			}
		}
		now := nowString()
		root := &archiveItem{id: t.root, parent: j.Parent, Path: j.Name, Folder: true}
		for _, e := range append([]*archiveItem{root}, t.Entries...) {
			name, norm := normalizeName(path.Base(e.Path))
			etag := computeETag(e.id, 1, now, name)
			var obj any
			kind, ft, mk, mime, sha := "folder", "folder", "", "", ""
			if !e.Folder {
				obj = path.Base(e.meta.StorageKey)
				kind, mime, sha = "file", sniffMimeByName(name, ""), e.meta.SHA256
				ft, mk = classifyFileType(name, mime)
				if ae := rules[0].Check(mime, e.Size); ae != nil {
					return ae
				}
				if _, err := tx.Exec(ctx, `INSERT INTO objects(id,policy_id,storage_key,size_bytes,sha256,etag,mime_type,created_at) VALUES(?,?,?,?,?,?,?,?)`, obj, policy, e.meta.StorageKey, e.Size, sha, e.meta.ETag, mime, now); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,media_kind,object_id,policy_id,size_bytes,sha256,etag,mime_type,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.id, j.uid, j.uid, e.parent, name, norm, kind, ft, mk, obj, policy, e.Size, sha, etag, mime, now, now); err != nil {
				return errConflict("无法创建项目，请检查是否重名：" + e.Path)
			}
			if !e.Folder {
				if _, err := tx.Exec(ctx, `INSERT INTO node_versions(id,node_id,version_no,object_id,size_bytes,sha256,etag,author_id,note,created_at) VALUES(?,?,1,?,?,?,?,?,'extract',?)`, newID("ver"), e.id, obj, e.Size, sha, etag, j.uid, now); err != nil {
					return err
				}
			}
		}
		if ok, err := j.commitQuotaInTx(ctx, tx, j.uid, op, t.Total, now); err != nil {
			return err
		} else if !ok {
			return errQuota("配额预留失效")
		}
		if err := db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: j.uid, Action: "file.extract", TargetType: "node", TargetID: t.root}); err != nil {
			return err
		}
		return j.finish(ctx, tx, t.root)
	})
}

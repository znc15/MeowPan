package files

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/storage"
)

func importRoots() map[string]string {
	roots := map[string]string{}
	for _, dir := range filepath.SplitList(os.Getenv("MEOWPAN_IMPORT_ROOTS")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if filepath.Dir(dir) == dir {
			continue
		}
		roots[filepath.Base(dir)] = dir
	}
	return roots
}

func (b *policyBatch) openImportRoot() (*os.Root, error) {
	dir, ok := importRoots()[b.Root]
	if !ok || b.Path != "" && (!fs.ValidPath(b.Path) || strings.ContainsAny(b.Path, "\\:")) {
		return nil, errInvalid("请选择允许导入的挂载目录")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errStorageUnavailable("挂载目录不可用")
	}
	if b.Path == "" || b.Path == "." {
		return root, nil
	}
	defer root.Close()
	sub, e := root.OpenRoot(filepath.FromSlash(b.Path))
	if e != nil {
		return nil, errInvalid("导入子目录不可用")
	}
	return sub, nil
}

// A read-only preview follows existing folders. A missing component means
// a new subtree; only execution creates the needed folders.
func (s *Service) importParent(ctx context.Context, b *policyBatch, rel string, create bool) (string, error) {
	parent := b.Parent
	dir := path.Dir(rel)
	if dir == "." {
		return parent, nil
	}
	for _, part := range strings.Split(dir, "/") {
		display, norm := normalizeName(part)
		if !safeName(display) {
			return "", errInvalid("子目录名称无效")
		}
		var id, kind string
		var locked bool
		err := s.database.QueryRow(ctx, `SELECT id,kind,locked FROM nodes WHERE owner_id=? AND parent_id=? AND normalized_name=? AND deleted_at IS NULL`, b.Owner, parent, norm).Scan(&id, &kind, &locked)
		if err == sql.ErrNoRows {
			if !create {
				return "", nil
			}
			id = newID("node")
			now := nowString()
			err = s.database.WithTx(ctx, func(tx *db.Tx) error {
				if _, e := b.authorize(ctx, tx); e != nil {
					return e
				}
				if _, ae := s.folderPolicyID(ctx, tx, b.Owner, b.Target); ae != nil {
					return ae
				}
				if ae := CheckDAVLock(ctx, tx, b.Owner, parent, false); ae != nil {
					return ae
				}
				if parent != "root" {
					var check string
					if e := tx.QueryRow(ctx, s.forUpdate("SELECT id FROM nodes WHERE id=? AND owner_id=? AND kind='folder' AND deleted_at IS NULL AND locked=0"), parent, b.Owner).Scan(&check); e != nil {
						return e
					}
				}
				_, e := tx.Exec(ctx, `INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,etag,created_at,updated_at)
    VALUES(?,?,?,?,?,?,'folder','folder',?,?,?,?)`, id, b.Owner, b.Owner, parent, display, norm, b.Target, computeETag(id, 1, now, display), now, now)
				return e
			})
		} else if err == nil && (kind != "folder" || locked) {
			return "", errConflict("子目录与文件重名或已锁定")
		}
		if err != nil {
			return "", err
		}
		parent = id
	}
	return parent, nil
}

func (s *Service) previewImport(ctx context.Context, b *policyBatch, target storage.WriteRule, after string) error {
	root, err := b.openImportRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	var available int64
	if err = s.database.QueryRow(ctx, "SELECT quota_limit_bytes-quota_used_bytes-quota_reserved_bytes FROM users WHERE id=? AND status='active'", b.Owner).Scan(&available); err != nil {
		return err
	}
	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, e error) error {
		if e != nil {
			return errStorageUnavailable("读取挂载目录失败")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if after != "" {
			if rel == after {
				after = ""
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return errStorageUnavailable("读取源文件信息失败")
		}
		it := policyItem{Name: rel, Size: info.Size(), Stamp: strconv.FormatInt(info.ModTime().UnixNano(), 10)}
		name, norm := normalizeName(path.Base(rel))
		parent, e := s.importParent(ctx, b, rel, false)
		if e != nil {
			it.Message = "子目录无效、重名或已锁定"
		} else if !safeName(name) {
			it.Message = "文件名无效"
		} else if parent != "" {
			exists, e := s.nameConflict(ctx, b.Owner, parent, norm, "")
			if e != nil {
				return e
			}
			if exists {
				it.Message = "已有同名项目"
			}
		}
		if it.Message == "" {
			if ae := target.Check(sniffMimeByName(name, ""), it.Size); ae != nil {
				it.Message = ae.Message
			} else if it.Size > available {
				it.Message = "用户配额不足"
			} else {
				target.Free -= it.Size
				available -= it.Size
			}
		}
		b.Items = append(b.Items, it)
		if len(b.Items) >= batchSize {
			return fs.SkipAll
		}
		return nil
	})
}

func (s *Service) importPolicyObject(ctx context.Context, b policyBatch, it policyItem) error {
	root, e := b.openImportRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(it.Name))
	if err != nil {
		return errInvalid("源文件不可用")
	}
	defer f.Close()
	verify := func() error {
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != it.Size || strconv.FormatInt(info.ModTime().UnixNano(), 10) != it.Stamp {
			return errConflict("源文件已变化，请重新扫描")
		}
		return nil
	}
	if e = verify(); e != nil {
		return e
	}
	if _, ae := s.validateParent(ctx, b.Owner, b.Parent); ae != nil {
		return ae
	}
	parent, e := s.importParent(ctx, &b, it.Name, true)
	if e != nil {
		return e
	}
	_, e = s.StoreStream(ctx, StreamWrite{User: b.Owner, Parent: parent, Name: path.Base(it.Name), Size: it.Size, Policy: b.Target, Source: "import", Finish: func(tx *db.Tx, node string) error {
		if err := verify(); err != nil {
			return err
		}
		return b.finishItem(ctx, tx, it, node)
	}}, f)
	return e
}

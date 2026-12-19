package files

import (
	"context"
	"errors"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// SharedEntry describes a single authorized revision in a parent-first snapshot.
// Policy identifies the source object, never the recipient's destination.
type SharedEntry struct {
	ID, ParentID, Name, Kind, FileType, MediaKind, Policy, Mime string
	Object                                                      domain.ObjectMeta
	Version                                                     int
}

// Folders inherit preferences dynamically; no source folder override is copied.
func (r *writeRoutes) folderPolicy() string {
	if len(r.preferred) > 0 {
		return r.preferred[0].ID
	}
	for _, rule := range r.rules {
		if rule.ID == rule.Default {
			return rule.ID
		}
	}
	return r.rules[0].ID
}

// SaveShared publishes one independent tree. The caller rechecks the share and
// its snapshot and records the save in finish, inside the publishing transaction.
func (s *Service) SaveShared(ctx context.Context, uid, parent string, entries []SharedEntry, finish func(*db.Tx, string) error) (*domain.NodeDTO, error) {
	if len(entries) == 0 || entries[0].ParentID != "" {
		return nil, errInvalid("分享内容无效")
	}
	if parent = strings.TrimSpace(parent); parent == "" {
		parent = "root"
	}
	if ae := s.checkCopyParent(ctx, s.database, uid, parent, true); ae != nil {
		return nil, ae
	}
	if ae := CheckDAVLock(ctx, s.database, uid, parent, false); ae != nil {
		return nil, ae
	}
	routes, ae := s.writeRoutes(ctx, uid, parent)
	if ae != nil {
		return nil, ae
	}
	folderPolicy := routes.folderPolicy()
	b := copyBatch{tree: make([]*copyNodeRow, 0, len(entries)), shared: true}
	folders := make(map[string]string)
	tried := make(map[string]bool)
	for i, entry := range entries {
		if entry.ID == parent {
			return nil, errInvalid("请选择分享目录以外的位置")
		}
		n := &copyNodeRow{id: newID("node"), kind: entry.Kind, parent: parent}
		if i > 0 {
			n.parent = folders[entry.ParentID]
			if n.parent == "" {
				return nil, errInvalid("分享目录结构无效")
			}
		}
		n.name, n.normalized = normalizeName(entry.Name)
		switch n.kind {
		case "folder":
			n.fileType, n.nodePolicy = "folder", folderPolicy
			folders[entry.ID] = n.id
		case "file":
			if entry.Policy == "" || entry.Object.StorageKey == "" || entry.Object.SizeBytes < 0 {
				return nil, errStorageUnavailable("源文件存储对象不可用")
			}
			n.fileType, n.mediaKind = normalizeFileType(entry.FileType), entry.MediaKind
			n.mime = sniffMimeByName(n.name, entry.Mime)
			n.sourcePolicy, n.sourceKey, n.object = entry.Policy, entry.Object.StorageKey, entry.Object
			clear(tried)
			rule, _, ae := s.selectRoute(ctx, uid, routes, n.mime, n.object.SizeBytes, tried)
			if ae != nil {
				return nil, ae
			}
			n.policy, n.nodePolicy = rule.ID, rule.ID
			rule.Free -= n.object.SizeBytes
			b.total += n.object.SizeBytes
		default:
			return nil, errInvalid("分享内容无效")
		}
		b.tree = append(b.tree, n)
	}
	b.autoBase = b.tree[0].name
	var root *domain.NodeDTO
	b.finish = func(tx *db.Tx, id string) error {
		if finish != nil {
			if err := finish(tx, id); err != nil {
				return err
			}
		}
		var err error
		root, _, err = scanNode(tx.QueryRow(ctx, `SELECT `+nodeSelectColumns+` FROM nodes n WHERE n.id=? AND n.owner_id=?`, id, uid))
		return err
	}
	if err := s.publishCopy(ctx, uid, b); err != nil {
		var apiErr *domain.APIError
		if errors.As(err, &apiErr) {
			return nil, err
		}
		return nil, errors.Join(statusErr(500, domain.CodeInternalError, "保存分享失败", true), err)
	}
	return root, nil
}

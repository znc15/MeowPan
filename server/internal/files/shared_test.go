package files

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

func sharedFile(t *testing.T, h *filesHarness, id, parent string) SharedEntry {
	t.Helper()
	e := SharedEntry{ID: id, ParentID: parent, Kind: "file"}
	err := h.db.QueryRow(t.Context(), `SELECT n.display_name,n.file_type,n.media_kind,n.version,
		o.policy_id,o.mime_type,o.storage_key,o.size_bytes,o.etag,o.sha256
		FROM nodes n JOIN objects o ON o.id=n.object_id WHERE n.id=?`, id).Scan(
		&e.Name, &e.FileType, &e.MediaKind, &e.Version, &e.Policy, &e.Mime,
		&e.Object.StorageKey, &e.Object.SizeBytes, &e.Object.ETag, &e.Object.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

type sharedRegistry struct {
	*storage.Registry
	lookups map[string]int
	probes  int
}

func (r *sharedRegistry) DriverForIO(ctx context.Context, id string) (domain.StorageDriver, *domain.APIError) {
	r.lookups[id]++
	return r.Registry.DriverForIO(ctx, id)
}

func (r *sharedRegistry) ProbePolicy(ctx context.Context, id string) (*domain.ProbeResult, *domain.APIError) {
	r.probes++
	return r.Registry.ProbeWritePolicy(ctx, id)
}

func TestSaveSharedCollection(t *testing.T) {
	h, exec := policyFixture(t)
	ctx := t.Context()
	h.service.authSvc = auth.NewService(h.db, h.cfg)
	exec("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','cold')")
	ancestor := h.createFolder("usr-a", "root", "archive")
	target := h.createFolder("usr-a", ancestor.ID, "inbox")
	h.createFolder("usr-a", target.ID, "docs")
	versionStatus(t, h.do("PUT", "/api/v1/files/"+ancestor.ID+"/policy", "usr-a", `{"policy_id":"cold"}`), 200)

	src := h.createMarkdown("usr-b", "root", "report", "old")
	versionStatus(t, h.do("PUT", "/api/v1/files/"+src.ID+"/content", "usr-b", `{"content":"latest"}`), 200)
	exec(`UPDATE nodes SET starred=1,locked=1,tags_json='["private"]',custom_meta_json='{"note":"private"}' WHERE id=?`, src.ID)
	blank := h.createMarkdown("usr-b", "root", "blank", "")
	audio, err := h.service.StoreStream(ctx, StreamWrite{User: "usr-b", Parent: "root", Policy: "cold", Name: "t.mp3", Mime: "audio/mpeg", Size: 3, Source: "test"}, strings.NewReader("abc"))
	if err != nil {
		t.Fatal(err)
	}
	entries := []SharedEntry{
		{ID: "collection", Name: "docs", Kind: "folder"},
		{ID: "notes", ParentID: "collection", Name: "notes", Kind: "folder"},
		{ID: "empty", ParentID: "collection", Name: "empty", Kind: "folder"},
		sharedFile(t, h, audio, "collection"),
		sharedFile(t, h, src.ID, "notes"),
		sharedFile(t, h, blank.ID, "collection"),
	}
	reg := &sharedRegistry{Registry: h.service.storageReg.(*storage.Registry), lookups: make(map[string]int)}
	s := NewService(h.db, h.cfg, h.service.authSvc, reg, nil)
	var saved string
	root, err := s.SaveShared(ctx, "usr-a", target.ID, entries, func(tx *db.Tx, id string) error {
		saved = id
		return db.InsertAudit(ctx, tx, domain.AuditEventDTO{ActorID: "usr-a", Action: "share.save", TargetType: "node", TargetID: id})
	})
	if err != nil || root == nil || root.ID != saved || root.ID == entries[0].ID || root.ParentID != target.ID ||
		root.DisplayName != "docs (副本)" || root.Kind != "folder" || root.PolicyID != "cold" {
		t.Fatalf("root=%+v saved=%q err=%v", root, saved, err)
	}
	if reg.lookups["cold"] != 1 || reg.lookups["pol-local"] != 1 || reg.probes != 1 {
		t.Fatalf("lookups=%v probes=%d", reg.lookups, reg.probes)
	}
	var count int
	err = h.db.QueryRow(ctx, `SELECT COUNT(*) FROM nodes n JOIN objects o ON o.id=n.object_id
		JOIN node_versions v ON v.node_id=n.id AND v.object_id=o.id
		WHERE n.owner_id='usr-a' AND n.space_id='usr-a' AND n.version=1 AND v.version_no=1 AND v.author_id='usr-a'
		AND n.policy_id='cold' AND o.policy_id='cold' AND o.ref_count=1 AND o.storage_key LIKE 'c/usr-a/%'
		AND n.starred=0 AND n.locked=0 AND n.tags_json='[]' AND n.custom_meta_json='{}'`).Scan(&count)
	if err != nil || count != 3 {
		t.Fatalf("independent files=%d err=%v", count, err)
	}
	checkVersionQuota(t, h, 9)
	base := "archive/inbox/docs (副本)/"
	if _, err := s.davFind(ctx, "usr-a", base+"empty", true); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"notes/report.md": "latest", "t.mp3": "abc", "blank.md": ""} {
		id, err := s.davFind(ctx, "usr-a", base+path, false)
		if err != nil {
			t.Fatal(err)
		}
		got := versionStatus(t, h.do("GET", "/api/v1/files/"+id+"/download", "usr-a", ""), 200)
		if string(got.Body) != want {
			t.Fatalf("%s: %q", path, got.Body)
		}
	}
}

func TestSaveSharedSingleAndEmpty(t *testing.T) {
	h := versionHarness(t)
	ctx := t.Context()
	src := h.createMarkdown("usr-b", "root", "empty", "")
	file := sharedFile(t, h, src.ID, "")
	for _, want := range []string{"empty.md", "empty (副本).md"} {
		n, err := h.service.SaveShared(ctx, "usr-a", "root", []SharedEntry{file}, nil)
		if err != nil || n == nil || n.DisplayName != want || n.ID == src.ID || n.SizeBytes != "0" || n.PolicyID != "pol-local" {
			t.Fatalf("file=%+v err=%v", n, err)
		}
	}
	n, err := h.service.SaveShared(ctx, "usr-a", "root", []SharedEntry{{ID: "empty-dir", Kind: "folder", Name: "empty"}}, nil)
	if err != nil || n == nil || n.Kind != "folder" || n.DisplayName != "empty" {
		t.Fatalf("folder=%+v err=%v", n, err)
	}
	checkCopyObjects(t, h, 2)
	checkVersionQuota(t, h, 0)
}

func TestSaveSharedSplitPoliciesRollback(t *testing.T) {
	h, exec := policyFixture(t)
	ctx := t.Context()
	h.service.authSvc = auth.NewService(h.db, h.cfg)
	a := h.createMarkdown("usr-b", "root", "a", "one")
	b := h.createMarkdown("usr-b", "root", "b", "two")
	dest := h.createFolder("usr-a", "root", "dest")
	exec("INSERT INTO group_policies(group_id,policy_id,weight) VALUES('grp-user','cold',0),('grp-user','pol-local',1)")
	exec("INSERT INTO folder_policies(node_id,policy_id) VALUES(?,'cold')", dest.ID)
	exec("UPDATE storage_policies SET quota_total_bytes=3 WHERE id='cold'")
	entries := []SharedEntry{{ID: "docs", Name: "docs", Kind: "folder"}, sharedFile(t, h, a.ID, "docs"), sharedFile(t, h, b.ID, "docs")}
	fail := errors.New("audit write failed")
	_, err := h.service.SaveShared(ctx, "usr-a", dest.ID, entries, func(tx *db.Tx, id string) error {
		var policies int
		if e := tx.QueryRow(ctx, "SELECT COUNT(DISTINCT policy_id) FROM nodes WHERE parent_id=?", id).Scan(&policies); e != nil || policies != 2 {
			return errors.New("expected preferred and weighted destinations")
		}
		return fail
	})
	var ae *domain.APIError
	if !errors.Is(err, fail) || !errors.As(err, &ae) || ae.Code != domain.CodeInternalError {
		t.Fatal(err)
	}
	checkVersionQuota(t, h, 0)
	checkCopyObjects(t, h, 0)
	var cold string
	if err := h.db.QueryRow(ctx, "SELECT endpoint FROM storage_policies WHERE id='cold'").Scan(&cold); err != nil {
		t.Fatal(err)
	}
	if keys, err := filepath.Glob(filepath.Join(cold, "objects", "c", "usr-a", "*")); err != nil || len(keys) != 0 {
		t.Fatalf("remaining files=%v err=%v", keys, err)
	}
}

func TestSaveSharedPreflight(t *testing.T) {
	h := versionHarness(t)
	ctx := t.Context()
	a := h.createMarkdown("usr-b", "root", "a", "abc")
	b := h.createMarkdown("usr-b", "root", "b", "four")
	target := h.createFolder("usr-a", "root", "target")
	entries := []SharedEntry{{ID: "docs", Name: "docs", Kind: "folder"}, sharedFile(t, h, a.ID, "docs"), sharedFile(t, h, b.ID, "docs")}
	calls := 0
	h.reg.driver = copyHookDriver{h.driver, func(*domain.ObjectMeta) error { calls++; return nil }}
	reject := func(parent string, tree []SharedEntry, status int, code string) {
		t.Helper()
		n, err := h.service.SaveShared(ctx, "usr-a", parent, tree, nil)
		var ae *domain.APIError
		if n != nil || !errors.As(err, &ae) || ae.HTTPStatus != status || ae.Code != code || calls != 0 {
			t.Fatalf("node=%+v err=%v want=%s calls=%d", n, err, code, calls)
		}
	}
	reject(a.ID, entries, 400, domain.CodeInvalidArgument)
	reject(target.ID, []SharedEntry{entries[0], {ID: target.ID, Name: "target", ParentID: "docs", Kind: "folder"}}, 400, domain.CodeInvalidArgument)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=6 WHERE id='usr-a'")
	reject("root", entries, 409, domain.CodeQuotaExceeded)
	versionExec(t, h, "UPDATE users SET quota_limit_bytes=7 WHERE id='usr-a'")
	versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=13 WHERE id='pol-local'")
	reject("root", entries, 409, domain.CodeQuotaExceeded)
	versionExec(t, h, `UPDATE storage_policies SET quota_total_bytes=14,allowed_mime_types='["image/*"]' WHERE id='pol-local'`)
	reject("root", entries, 400, domain.CodeInvalidArgument)
	versionExec(t, h, "UPDATE storage_policies SET allowed_mime_types='[]' WHERE id='pol-local'")
	versionExec(t, h, "UPDATE groups SET max_file_size_bytes=3 WHERE id='grp-user'")
	reject("root", entries, 400, domain.CodeInvalidArgument)
	versionExec(t, h, "UPDATE groups SET max_file_size_bytes=4 WHERE id='grp-user'")
	versionExec(t, h, "UPDATE nodes SET locked=1 WHERE id=?", target.ID)
	reject(target.ID, entries, 423, domain.CodePermissionDenied)
	versionExec(t, h, "UPDATE nodes SET locked=0 WHERE id=?", target.ID)
	davClient(t, h, "editor")("LOCK", "target/", exclusiveLock, 200)
	reject(target.ID, entries, 423, domain.CodePermissionDenied)
	checkVersionQuota(t, h, 0)
	checkCopyObjects(t, h, 0)
}

func TestSaveSharedRollback(t *testing.T) {
	h := versionHarness(t)
	ctx := t.Context()
	a := h.createMarkdown("usr-b", "root", "a", "abc")
	b := h.createMarkdown("usr-b", "root", "b", "four")
	entries := []SharedEntry{{ID: "docs", Name: "docs", Kind: "folder"}, sharedFile(t, h, a.ID, "docs"), sharedFile(t, h, b.ID, "docs")}
	for _, mode := range []string{"finish", "write", "cancel", "capacity"} {
		t.Run(mode, func(t *testing.T) {
			run, cancel := context.WithCancel(ctx)
			defer cancel()
			calls := 0
			h.reg.driver = copyHookDriver{storage.NewLocalDriver(h.tempDir), func(*domain.ObjectMeta) error {
				calls++
				var reserved int
				if err := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM quota_reservations WHERE operation_id LIKE 'copy-%' AND user_id='usr-a' AND bytes=7 AND status='reserved'`).Scan(&reserved); err != nil || reserved != 1 {
					t.Fatalf("active reservations=%d err=%v", reserved, err)
				}
				if calls == 2 {
					switch mode {
					case "cancel":
						cancel()
					case "write":
						return io.ErrShortWrite
					case "capacity":
						versionExec(t, h, "UPDATE storage_policies SET quota_total_bytes=13 WHERE id='pol-local'")
					}
				}
				return nil
			}}
			rejected := versionConflict()
			n, err := h.service.SaveShared(run, "usr-a", "root", entries, func(tx *db.Tx, id string) error {
				var children int
				if e := tx.QueryRow(run, `SELECT COUNT(*) FROM nodes WHERE parent_id=? AND owner_id='usr-a'`, id).Scan(&children); e != nil || children != 2 {
					return errors.New("incomplete tree at finish")
				}
				if e := db.InsertAudit(run, tx, domain.AuditEventDTO{ActorID: "usr-a", Action: "share.save", TargetID: id}); e != nil {
					return e
				}
				return rejected
			})
			var ae *domain.APIError
			if n != nil || !errors.As(err, &ae) || calls != 2 || (mode == "finish" && err != rejected) ||
				(mode == "write" && ae.Code != domain.CodeStorageUnavailable) || (mode == "capacity" && ae.Code != domain.CodeQuotaExceeded) ||
				(mode == "cancel" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("node=%+v calls=%d err=%v", n, calls, err)
			}
			checkVersionQuota(t, h, 0)
			checkCopyObjects(t, h, 0)
			var left int
			err = h.db.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM nodes WHERE owner_id='usr-a')+
				(SELECT COUNT(*) FROM audit_logs WHERE action='share.save')+
				(SELECT COUNT(*) FROM quota_reservations WHERE user_id='usr-a' AND status<>'released')`).Scan(&left)
			if err != nil || left != 0 {
				t.Fatalf("remaining rows=%d err=%v", left, err)
			}
		})
	}
}

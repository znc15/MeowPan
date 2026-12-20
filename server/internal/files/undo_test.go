package files

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type patchNodeWithOp struct {
	domain.NodeDTO
	OperationID string `json:"operation_id"`
}

type undoResult struct {
	Count int `json:"count"`
}

func (h *filesHarness) patchNode(user, id, body string, headers ...map[string]string) patchNodeWithOp {
	h.t.Helper()
	resp := h.do(http.MethodPatch, "/api/v1/files/"+id, user, body, headers...)
	if resp.Status != http.StatusOK {
		h.t.Fatalf("patch %s status %d: %s", id, resp.Status, resp.Body)
	}
	return decodeData[patchNodeWithOp](h.t, resp)
}

func (h *filesHarness) undoOp(user, opID string, headers ...map[string]string) testResponse {
	h.t.Helper()
	return h.do(http.MethodPost, "/api/v1/file-operations/"+opID+"/undo", user, "", headers...)
}

func (h *filesHarness) mustUndo(user, opID string) int {
	h.t.Helper()
	resp := h.undoOp(user, opID)
	if resp.Status != http.StatusOK {
		h.t.Fatalf("undo %s status %d: %s", opID, resp.Status, resp.Body)
	}
	return decodeData[undoResult](h.t, resp).Count
}

func (h *filesHarness) undoAuditCount(opID string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM audit_logs WHERE file_operation_id = ? AND action = 'file.undo'`, opID,
	).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestUndoPatchAndBatchSuccess(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	// 1. Single PATCH rename, move, move+rename, star.
	doc := h.createMarkdown("usr-a", "root", "alpha", "hello world")
	dir1 := h.createFolder("usr-a", "root", "dir1")
	dir2 := h.createFolder("usr-a", "root", "dir2")
	dest := h.createFolder("usr-a", "root", "dest")

	renamed := h.patchNode("usr-a", doc.ID, `{"display_name":"beta.md"}`)
	if renamed.OperationID == "" || renamed.DisplayName != "beta.md" {
		t.Fatalf("expected operation_id on rename: %+v", renamed)
	}
	if got := h.mustUndo("usr-a", renamed.OperationID); got != 1 {
		t.Fatalf("undo rename count=%d want 1", got)
	}
	afterRename := h.batchState(doc.ID)
	if afterRename.DisplayName != "alpha.md" || afterRename.ParentID != "root" ||
		afterRename.Version != renamed.Version+1 || afterRename.ETag == renamed.ETag ||
		afterRename.SHA256 != doc.SHA256 {
		t.Fatalf("rename not restored cleanly: %+v", afterRename)
	}

	// Verify file.undo audit record details and /file-operations listing.
	var targetType, targetID, detailsRaw string
	if err := h.db.QueryRow(ctx, `SELECT target_type, target_id, details_json FROM audit_logs
		WHERE file_operation_id = ? AND action = 'file.undo'`, renamed.OperationID).
		Scan(&targetType, &targetID, &detailsRaw); err != nil {
		t.Fatalf("query file.undo audit: %v", err)
	}
	if targetType != "node" || targetID != doc.ID {
		t.Fatalf("unexpected audit target: %s %s", targetType, targetID)
	}
	var details operationChange
	if err := json.Unmarshal([]byte(detailsRaw), &details); err != nil {
		t.Fatalf("unmarshal file.undo details: %v", err)
	}
	if details.DisplayName != "alpha.md" || details.ParentID != "root" ||
		details.BeforeName != "beta.md" || details.Version != afterRename.Version ||
		details.OperationCount != 1 {
		t.Fatalf("unexpected file.undo details: %+v", details)
	}

	listResp := h.do(http.MethodGet, "/api/v1/file-operations?limit=10", "usr-a", "")
	if listResp.Status != http.StatusOK {
		t.Fatalf("list file operations: %d %s", listResp.Status, listResp.Body)
	}
	ops := decodeData[[]fileOperation](t, listResp)
	var sawOrig, sawUndo bool
	for _, op := range ops {
		if op.OperationID == renamed.OperationID && op.Action == "rename" {
			sawOrig = true
			if !op.Undone || op.CanUndo {
				t.Fatalf("original op should be marked undone: %+v", op)
			}
		}
		if op.OperationID == renamed.OperationID && op.Action == "undo" {
			sawUndo = true
			if op.CanUndo {
				t.Fatalf("undo op must not be undoable: %+v", op)
			}
		}
	}
	if !sawOrig || !sawUndo {
		t.Fatalf("expected original and undo operations in feed: %+v", ops)
	}

	// Single PATCH move + rename together.
	moved := h.patchNode("usr-a", doc.ID, fmt.Sprintf(`{"parent_id":%q,"display_name":"moved.md"}`, dir1.ID))
	if moved.OperationID == "" {
		t.Fatal("expected operation_id on move+rename")
	}
	if got := h.mustUndo("usr-a", moved.OperationID); got != 1 {
		t.Fatalf("undo move+rename count=%d", got)
	}
	afterMove := h.batchState(doc.ID)
	if afterMove.ParentID != "root" || afterMove.DisplayName != "alpha.md" || afterMove.Version != moved.Version+1 {
		t.Fatalf("move+rename not restored: %+v", afterMove)
	}

	// Single PATCH star.
	starred := h.patchNode("usr-a", doc.ID, `{"starred":true}`)
	if starred.OperationID == "" || !starred.Starred {
		t.Fatalf("expected operation_id on star: %+v", starred)
	}
	if got := h.mustUndo("usr-a", starred.OperationID); got != 1 {
		t.Fatalf("undo star count=%d", got)
	}
	afterStar := h.batchState(doc.ID)
	if afterStar.Starred || afterStar.Version != starred.Version+1 || afterStar.ETag == starred.ETag {
		t.Fatalf("star not undone: %+v", afterStar)
	}

	// 2. Batch star: 2 changed + 1 already-starred no-op.
	s1 := h.createMarkdown("usr-a", "root", "s1", "1")
	s2 := h.createMarkdown("usr-a", "root", "s2", "2")
	s3 := h.createMarkdown("usr-a", "root", "s3", "3")
	s3Starred := h.patchNode("usr-a", s3.ID, `{"starred":true}`)
	yes := true
	starBatch := h.runBatch(fileBatch{
		Operation: "star",
		Starred:   &yes,
		Items:     []fileBatchInput{batchInput(s1, ""), batchInput(s2, ""), batchInput(s3Starred.NodeDTO, "")},
	})
	if !starBatch.Applied || starBatch.OperationID == "" {
		t.Fatalf("batch star failed: %+v", starBatch)
	}
	if got := h.mustUndo("usr-a", starBatch.OperationID); got != 2 {
		t.Fatalf("undo batch star count=%d want 2", got)
	}
	if h.batchState(s1.ID).Starred || h.batchState(s2.ID).Starred {
		t.Fatal("batch star items were not unstarred")
	}
	if s3Now := h.batchState(s3.ID); !s3Now.Starred || s3Now.ETag != s3Starred.ETag {
		t.Fatalf("no-op star item was modified: %+v", s3Now)
	}

	// 3. Batch rename swap (A <-> B) and shift (C -> D -> E).
	a := h.createMarkdown("usr-a", "root", "swapA", "A")
	b := h.createMarkdown("usr-a", "root", "swapB", "B")
	c := h.createMarkdown("usr-a", "root", "shift1", "1")
	d := h.createMarkdown("usr-a", "root", "shift2", "2")
	swapBatch := h.runBatch(fileBatch{
		Operation: "rename",
		Items: []fileBatchInput{
			batchInput(a, b.DisplayName),
			batchInput(b, a.DisplayName),
			batchInput(c, d.DisplayName),
			batchInput(d, "shift3.md"),
		},
	})
	if !swapBatch.Applied || swapBatch.OperationID == "" {
		t.Fatalf("swap batch failed: %+v", swapBatch)
	}
	if got := h.mustUndo("usr-a", swapBatch.OperationID); got != 4 {
		t.Fatalf("undo swap count=%d want 4", got)
	}
	if h.batchState(a.ID).DisplayName != "swapA.md" || h.batchState(b.ID).DisplayName != "swapB.md" ||
		h.batchState(c.ID).DisplayName != "shift1.md" || h.batchState(d.ID).DisplayName != "shift2.md" {
		t.Fatalf("swap/shift names not restored: %q %q %q %q",
			h.batchState(a.ID).DisplayName, h.batchState(b.ID).DisplayName,
			h.batchState(c.ID).DisplayName, h.batchState(d.ID).DisplayName)
	}
	if h.batchState(a.ID).SHA256 != a.SHA256 || h.batchState(b.ID).SHA256 != b.SHA256 {
		t.Fatal("swap undo lost file identity")
	}

	// 4. Batch move from different original parents with auto-rename collision in destination.
	existing := h.createMarkdown("usr-a", dest.ID, "report", "existing")
	m1 := h.createMarkdown("usr-a", dir1.ID, "report", "from-dir1")
	m2 := h.createMarkdown("usr-a", dir2.ID, "report", "from-dir2")
	moveBatch := h.runBatch(fileBatch{
		Operation:  "move",
		Target:     dest.ID,
		AutoRename: true,
		Items:      []fileBatchInput{batchInput(m1, ""), batchInput(m2, "")},
	})
	if !moveBatch.Applied || moveBatch.OperationID == "" {
		t.Fatalf("auto-rename move failed: %+v", moveBatch)
	}
	if h.batchState(m1.ID).DisplayName == "report.md" || h.batchState(m2.ID).DisplayName == "report.md" {
		t.Fatalf("expected auto-renamed names in dest: %q %q", h.batchState(m1.ID).DisplayName, h.batchState(m2.ID).DisplayName)
	}
	if got := h.mustUndo("usr-a", moveBatch.OperationID); got != 2 {
		t.Fatalf("undo multi-parent move count=%d want 2", got)
	}
	m1Back, m2Back := h.batchState(m1.ID), h.batchState(m2.ID)
	if m1Back.ParentID != dir1.ID || m1Back.DisplayName != "report.md" ||
		m2Back.ParentID != dir2.ID || m2Back.DisplayName != "report.md" {
		t.Fatalf("multi-parent auto-rename move not restored: %+v %+v", m1Back, m2Back)
	}
	if h.batchState(existing.ID).ETag != existing.ETag {
		t.Fatal("existing destination file modified")
	}
}

func TestUndoIdempotentAndNoUndoOfUndo(t *testing.T) {
	h := newFilesHarness(t)
	a := h.createMarkdown("usr-a", "root", "first", "one")
	b := h.createMarkdown("usr-a", "root", "second", "two")

	batch := h.runBatch(fileBatch{
		Operation: "rename",
		Items:     []fileBatchInput{batchInput(a, "first-new.md"), batchInput(b, "second-new.md")},
	})
	if got := h.mustUndo("usr-a", batch.OperationID); got != 2 {
		t.Fatalf("first undo count=%d", got)
	}
	aAfter := h.batchState(a.ID)
	bAfter := h.batchState(b.ID)
	if h.undoAuditCount(batch.OperationID) != 2 {
		t.Fatalf("expected 2 file.undo audit rows, got %d", h.undoAuditCount(batch.OperationID))
	}

	// Second undo is idempotent: returns count=2 without bumping version or duplicating audit rows.
	if got := h.mustUndo("usr-a", batch.OperationID); got != 2 {
		t.Fatalf("repeat undo count=%d want 2", got)
	}
	if h.batchState(a.ID).ETag != aAfter.ETag || h.batchState(b.ID).ETag != bAfter.ETag {
		t.Fatal("repeat undo mutated nodes or bumped version")
	}
	if h.undoAuditCount(batch.OperationID) != 2 {
		t.Fatalf("repeat undo wrote duplicate audit rows: %d", h.undoAuditCount(batch.OperationID))
	}

	// Even after subsequent edits, replaying an already-undone operation stays idempotent and touches nothing.
	later := h.patchNode("usr-a", a.ID, `{"display_name":"later.md"}`)
	if got := h.mustUndo("usr-a", batch.OperationID); got != 2 {
		t.Fatalf("late replay undo count=%d want 2", got)
	}
	if now := h.batchState(a.ID); now.DisplayName != "later.md" || now.ETag != later.ETag {
		t.Fatalf("late replay modified node: %+v", now)
	}
	if h.undoAuditCount(batch.OperationID) != 2 {
		t.Fatalf("late replay wrote duplicate audit rows: %d", h.undoAuditCount(batch.OperationID))
	}
}

func TestUndoAuthIsolationAndValidation(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	f1 := h.createMarkdown("usr-a", "root", "iso1", "1")
	f2 := h.createMarkdown("usr-a", "root", "iso2", "2")
	renamed := h.patchNode("usr-a", f1.ID, `{"display_name":"iso1-new.md"}`)

	// Unauthenticated and missing CSRF.
	if r := h.undoOp("", renamed.OperationID); r.Status != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d", r.Status)
	}
	if r := h.undoOp("usr-a", renamed.OperationID, map[string]string{"X-Test-CSRF": ""}); r.Status != http.StatusForbidden {
		t.Fatalf("missing CSRF status=%d", r.Status)
	}

	// Non-empty TokenScope must be rejected (403).
	scopedReq := httptest.NewRequest(http.MethodPost, "/api/v1/file-operations/"+renamed.OperationID+"/undo", nil)
	scopedReq.SetPathValue("id", renamed.OperationID)
	scopedReq = scopedReq.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{
		UserID:     "usr-a",
		Role:       domain.RoleUser,
		TokenScope: "write",
	}))
	if _, err := h.service.undoFileOperation(scopedReq); err == nil {
		t.Fatal("scoped token allowed to undo")
	} else if ae, ok := err.(*domain.APIError); !ok || ae.HTTPStatus != http.StatusForbidden || ae.Code != domain.CodePermissionDenied {
		t.Fatalf("unexpected scoped token error: %v", err)
	}

	// Empty path value rejected (400).
	emptyReq := httptest.NewRequest(http.MethodPost, "/api/v1/file-operations//undo", nil)
	emptyReq = emptyReq.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{
		UserID: "usr-a",
		Role:   domain.RoleUser,
	}))
	if _, err := h.service.undoFileOperation(emptyReq); err == nil {
		t.Fatal("empty op id accepted")
	} else if ae, ok := err.(*domain.APIError); !ok || ae.HTTPStatus != http.StatusBadRequest || ae.Code != domain.CodeInvalidArgument {
		t.Fatalf("unexpected empty id error: %v", err)
	}

	// Nonexistent operation ID -> 404.
	if r := h.undoOp("usr-a", "op-does-not-exist"); r.Status != http.StatusNotFound || decodeError(t, r).Code != domain.CodeResourceNotFound {
		t.Fatalf("missing op: status=%d body=%s", r.Status, r.Body)
	}

	// Cross-user isolation: usr-b cannot undo usr-a's operation.
	if r := h.undoOp("usr-b", renamed.OperationID); r.Status != http.StatusNotFound || decodeError(t, r).Code != domain.CodeResourceNotFound {
		t.Fatalf("cross-user undo: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(f1.ID).DisplayName != "iso1-new.md" {
		t.Fatal("cross-user undo mutated usr-a node")
	}

	// Archived operation -> 404.
	if _, err := h.db.Exec(ctx, `UPDATE audit_logs SET archive_id = 'arc-1' WHERE file_operation_id = ?`, renamed.OperationID); err != nil {
		t.Fatal(err)
	}
	if r := h.undoOp("usr-a", renamed.OperationID); r.Status != http.StatusNotFound {
		t.Fatalf("archived op status=%d body=%s", r.Status, r.Body)
	}
	if _, err := h.db.Exec(ctx, `UPDATE audit_logs SET archive_id = NULL WHERE file_operation_id = ?`, renamed.OperationID); err != nil {
		t.Fatal(err)
	}
	if got := h.mustUndo("usr-a", renamed.OperationID); got != 1 {
		t.Fatalf("unarchived undo failed: %d", got)
	}

	// Incomplete group: 2-item batch where 1 audit record is archived -> whole batch untouched.
	f1Now := h.batchState(f1.ID)
	batch := h.runBatch(fileBatch{
		Operation: "rename",
		Items:     []fileBatchInput{batchInput(f1Now, "p1.md"), batchInput(f2, "p2.md")},
	})
	if _, err := h.db.Exec(ctx, `UPDATE audit_logs SET archive_id = 'arc-partial' WHERE file_operation_id = ? AND target_id = ?`, batch.OperationID, f2.ID); err != nil {
		t.Fatal(err)
	}
	if r := h.undoOp("usr-a", batch.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("incomplete group: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(f1.ID).DisplayName != "p1.md" || h.batchState(f2.ID).DisplayName != "p2.md" || h.undoAuditCount(batch.OperationID) != 0 {
		t.Fatal("incomplete group partially mutated")
	}

	// Disallowed action, non-star file.update, error_code != '', operation_count > 100.
	p1Now := h.batchState(f1.ID)
	badCases := []struct {
		name  string
		event domain.AuditEventDTO
	}{
		{
			name: "disallowed action",
			event: domain.AuditEventDTO{
				FileOperationID: "op-bad-action", ActorID: "usr-a", ActorRole: domain.RoleUser,
				TargetType: "node", TargetID: p1Now.ID, Action: "file.trash",
				Details: operationDetails("p1.md", "root", false, "p1.md", "root", false, p1Now.Version, 1),
			},
		},
		{
			name: "non-star file.update",
			event: domain.AuditEventDTO{
				FileOperationID: "op-bad-update", ActorID: "usr-a", ActorRole: domain.RoleUser,
				TargetType: "node", TargetID: p1Now.ID, Action: "file.update",
				Details: operationDetails("p1.md", "root", false, "p1.md", "root", false, p1Now.Version, 1),
			},
		},
		{
			name: "non-empty error_code",
			event: domain.AuditEventDTO{
				FileOperationID: "op-bad-err", ActorID: "usr-a", ActorRole: domain.RoleUser,
				TargetType: "node", TargetID: p1Now.ID, Action: "file.rename", ErrorCode: domain.CodeNameConflict,
				Details: operationDetails("old.md", "root", false, "p1.md", "root", false, p1Now.Version, 1),
			},
		},
		{
			name: "operation_count over limit",
			event: domain.AuditEventDTO{
				FileOperationID: "op-bad-count", ActorID: "usr-a", ActorRole: domain.RoleUser,
				TargetType: "node", TargetID: p1Now.ID, Action: "file.rename",
				Details: operationDetails("old.md", "root", false, "p1.md", "root", false, p1Now.Version, 101),
			},
		},
		{
			name: "root target id",
			event: domain.AuditEventDTO{
				FileOperationID: "op-bad-root", ActorID: "usr-a", ActorRole: domain.RoleUser,
				TargetType: "node", TargetID: "root", Action: "file.rename",
				Details: operationDetails("old.md", "root", false, "new.md", "root", false, 2, 1),
			},
		},
	}
	for _, tc := range badCases {
		if err := db.InsertAudit(ctx, h.db, tc.event); err != nil {
			t.Fatalf("%s insert: %v", tc.name, err)
		}
		r := h.undoOp("usr-a", tc.event.FileOperationID)
		if r.Status != http.StatusBadRequest || decodeError(t, r).Code != domain.CodeInvalidArgument {
			t.Fatalf("%s: status=%d body=%s", tc.name, r.Status, r.Body)
		}
	}
	if h.batchState(f1.ID).ETag != p1Now.ETag {
		t.Fatal("disallowed undo mutated node")
	}
}

func TestUndoStaleDeletedConflictsAndLocks(t *testing.T) {
	h := newFilesHarness(t)
	ctx := context.Background()

	// 1. Stale version chain: op1 superseded by op2.
	doc := h.createMarkdown("usr-a", "root", "v1", "body")
	op1 := h.patchNode("usr-a", doc.ID, `{"display_name":"v2.md"}`)
	op2 := h.patchNode("usr-a", doc.ID, `{"display_name":"v3.md"}`)
	if r := h.undoOp("usr-a", op1.OperationID); r.Status != http.StatusPreconditionFailed || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("stale op1: status=%d body=%s", r.Status, r.Body)
	}
	if got := h.mustUndo("usr-a", op2.OperationID); got != 1 {
		t.Fatalf("undo op2 count=%d", got)
	}
	// After undoing op2, version advanced again so op1 remains stale.
	if r := h.undoOp("usr-a", op1.OperationID); r.Status != http.StatusPreconditionFailed || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("op1 after op2 undo: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(doc.ID).DisplayName != "v2.md" {
		t.Fatalf("unexpected doc name: %q", h.batchState(doc.ID).DisplayName)
	}

	// 2. Batch atomicity when one member changed after batch.
	a := h.createMarkdown("usr-a", "root", "atomA", "a")
	b := h.createMarkdown("usr-a", "root", "atomB", "b")
	atomBatch := h.runBatch(fileBatch{
		Operation: "rename",
		Items:     []fileBatchInput{batchInput(a, "atomA2.md"), batchInput(b, "atomB2.md")},
	})
	aBefore := h.batchState(a.ID)
	h.patchNode("usr-a", b.ID, `{"starred":true}`)
	if r := h.undoOp("usr-a", atomBatch.OperationID); r.Status != http.StatusPreconditionFailed || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("stale batch member: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(a.ID).ETag != aBefore.ETag || h.undoAuditCount(atomBatch.OperationID) != 0 {
		t.Fatal("stale batch partially reverted untouched sibling")
	}

	// 3. Batch atomicity when one member was trashed.
	c := h.createMarkdown("usr-a", "root", "delA", "c")
	d := h.createMarkdown("usr-a", "root", "delB", "d")
	delBatch := h.runBatch(fileBatch{
		Operation: "rename",
		Items:     []fileBatchInput{batchInput(c, "delA2.md"), batchInput(d, "delB2.md")},
	})
	cBefore := h.batchState(c.ID)
	if r := h.do(http.MethodDelete, "/api/v1/files/"+d.ID, "usr-a", ""); r.Status != http.StatusNoContent {
		t.Fatalf("trash failed: %d", r.Status)
	}
	if r := h.undoOp("usr-a", delBatch.OperationID); r.Status != http.StatusPreconditionFailed || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("deleted batch member: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(c.ID).ETag != cBefore.ETag || h.undoAuditCount(delBatch.OperationID) != 0 {
		t.Fatal("deleted batch partially reverted sibling")
	}

	// 4. Batch atomicity on destination name conflict in one of two original folders.
	src1 := h.createFolder("usr-a", "root", "src1")
	src2 := h.createFolder("usr-a", "root", "src2")
	dst := h.createFolder("usr-a", "root", "dst")
	f1 := h.createMarkdown("usr-a", src1.ID, "same", "1")
	f2 := h.createMarkdown("usr-a", src2.ID, "same", "2")
	mvBatch := h.runBatch(fileBatch{
		Operation:  "move",
		Target:     dst.ID,
		AutoRename: true,
		Items:      []fileBatchInput{batchInput(f1, ""), batchInput(f2, "")},
	})
	f1Moved, f2Moved := h.batchState(f1.ID), h.batchState(f2.ID)
	blocker := h.createMarkdown("usr-a", src2.ID, "same", "blocker")
	if r := h.undoOp("usr-a", mvBatch.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeNameConflict {
		t.Fatalf("name conflict: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(f1.ID).ETag != f1Moved.ETag || h.batchState(f2.ID).ETag != f2Moved.ETag || h.undoAuditCount(mvBatch.OperationID) != 0 {
		t.Fatal("name conflict partially moved batch")
	}
	// Remove blocker, then test original parent missing/trashed.
	if r := h.do(http.MethodDelete, "/api/v1/files/"+blocker.ID, "usr-a", ""); r.Status != http.StatusNoContent {
		t.Fatalf("delete blocker: %d", r.Status)
	}
	if r := h.do(http.MethodDelete, "/api/v1/files/"+src1.ID, "usr-a", ""); r.Status != http.StatusNoContent {
		t.Fatalf("delete src1: %d", r.Status)
	}
	if r := h.undoOp("usr-a", mvBatch.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("missing original parent: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(f1.ID).ParentID != dst.ID || h.batchState(f2.ID).ParentID != dst.ID {
		t.Fatal("missing parent partially moved batch")
	}

	// 5. WOPI subtree lock and DAV parent lock block undo atomically.
	parentDir := h.createFolder("usr-a", "root", "lock-parent")
	subDir := h.createFolder("usr-a", parentDir.ID, "lock-sub")
	inner := h.createMarkdown("usr-a", subDir.ID, "inner", "hello")
	dirMoved := h.patchNode("usr-a", subDir.ID, `{"parent_id":"root"}`)

	// WOPI lock on child inside moved folder blocks undoing the folder move.
	if _, err := h.db.Exec(ctx, `INSERT INTO wopi_locks(node_id,lock_value,version,expires_ms) VALUES (?,?,?,?)`,
		inner.ID, "wopi-1", inner.Version, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if r := h.undoOp("usr-a", dirMoved.OperationID); r.Status != http.StatusLocked {
		t.Fatalf("wopi subtree lock: status=%d body=%s", r.Status, r.Body)
	}
	if _, err := h.db.Exec(ctx, `DELETE FROM wopi_locks WHERE node_id = ?`, inner.ID); err != nil {
		t.Fatal(err)
	}

	// DAV lock on original parent blocks undoing the move back into it.
	if _, err := h.db.Exec(ctx, `INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
		VALUES('dav-1','usr-a','dav','dav','','/',0,'')`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at) VALUES (?,?,?,?,?,?)`,
		"usr-a", parentDir.ID, "dav-1", "urn:uuid:lock-1", "0", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if r := h.undoOp("usr-a", dirMoved.OperationID); r.Status != http.StatusLocked {
		t.Fatalf("dav parent lock: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(subDir.ID).ParentID != "root" {
		t.Fatal("locked undo mutated folder")
	}
	if _, err := h.db.Exec(ctx, `DELETE FROM dav_locks WHERE node_id = ?`, parentDir.ID); err != nil {
		t.Fatal(err)
	}

	// Once locks clear, undo succeeds.
	if got := h.mustUndo("usr-a", dirMoved.OperationID); got != 1 {
		t.Fatalf("undo after unlock count=%d", got)
	}
	if h.batchState(subDir.ID).ParentID != parentDir.ID {
		t.Fatal("folder not moved back after unlock")
	}

	// Batch atomicity under WOPI lock: lock on one item blocks whole batch rename undo.
	l1 := h.createMarkdown("usr-a", "root", "lk1", "1")
	l2 := h.createMarkdown("usr-a", "root", "lk2", "2")
	lkBatch := h.runBatch(fileBatch{
		Operation: "rename",
		Items:     []fileBatchInput{batchInput(l1, "lk1-new.md"), batchInput(l2, "lk2-new.md")},
	})
	l1Moved, l2Moved := h.batchState(l1.ID), h.batchState(l2.ID)
	if _, err := h.db.Exec(ctx, `INSERT INTO wopi_locks(node_id,lock_value,version,expires_ms) VALUES (?,?,?,?)`,
		l2Moved.ID, "wopi-2", l2Moved.Version, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if r := h.undoOp("usr-a", lkBatch.OperationID); r.Status != http.StatusLocked {
		t.Fatalf("batch lock: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(l1.ID).ETag != l1Moved.ETag || h.batchState(l2.ID).ETag != l2Moved.ETag || h.undoAuditCount(lkBatch.OperationID) != 0 {
		t.Fatal("locked batch partially reverted")
	}
	if _, err := h.db.Exec(ctx, `DELETE FROM wopi_locks WHERE node_id = ?`, l2Moved.ID); err != nil {
		t.Fatal(err)
	}
	if got := h.mustUndo("usr-a", lkBatch.OperationID); got != 2 {
		t.Fatalf("batch undo after unlock count=%d", got)
	}
}

func TestUndoMoveCycles(t *testing.T) {
	h := newFilesHarness(t)

	// 1. Direct cycle: parent -> child, move child to root (op1), move parent into child (op2), undo op1 must fail.
	parent := h.createFolder("usr-a", "root", "cyc-parent")
	child := h.createFolder("usr-a", parent.ID, "cyc-child")
	op1 := h.patchNode("usr-a", child.ID, `{"parent_id":"root"}`)
	h.patchNode("usr-a", parent.ID, fmt.Sprintf(`{"parent_id":%q}`, child.ID))
	if r := h.undoOp("usr-a", op1.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("direct cycle undo: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(child.ID).ParentID != "root" || h.batchState(parent.ID).ParentID != child.ID {
		t.Fatal("direct cycle corrupted tree")
	}

	// 2. Indirect multi-level cycle: top -> mid -> leaf; move leaf to root; move top into leaf; undo must fail.
	top := h.createFolder("usr-a", "root", "cyc-top")
	mid := h.createFolder("usr-a", top.ID, "cyc-mid")
	leaf := h.createFolder("usr-a", mid.ID, "cyc-leaf")
	leafOp := h.patchNode("usr-a", leaf.ID, `{"parent_id":"root"}`)
	h.patchNode("usr-a", top.ID, fmt.Sprintf(`{"parent_id":%q}`, leaf.ID))
	if r := h.undoOp("usr-a", leafOp.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("indirect cycle undo: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(leaf.ID).ParentID != "root" {
		t.Fatal("indirect cycle mutated leaf")
	}

	// 3. Mutual multi-folder cycle: P1 -> A, P2 -> B; batch move [A, B] to dest; move P1 into B, P2 into A; undo must fail.
	p1 := h.createFolder("usr-a", "root", "mut-p1")
	p2 := h.createFolder("usr-a", "root", "mut-p2")
	a := h.createFolder("usr-a", p1.ID, "mut-a")
	b := h.createFolder("usr-a", p2.ID, "mut-b")
	dest := h.createFolder("usr-a", "root", "mut-dest")
	mutBatch := h.runBatch(fileBatch{
		Operation: "move",
		Target:    dest.ID,
		Items:     []fileBatchInput{batchInput(a, ""), batchInput(b, "")},
	})
	h.patchNode("usr-a", p1.ID, fmt.Sprintf(`{"parent_id":%q}`, b.ID))
	h.patchNode("usr-a", p2.ID, fmt.Sprintf(`{"parent_id":%q}`, a.ID))
	if r := h.undoOp("usr-a", mutBatch.OperationID); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeVersionConflict {
		t.Fatalf("mutual cycle undo: status=%d body=%s", r.Status, r.Body)
	}
	if h.batchState(a.ID).ParentID != dest.ID || h.batchState(b.ID).ParentID != dest.ID || h.undoAuditCount(mutBatch.OperationID) != 0 {
		t.Fatal("mutual cycle partially mutated batch")
	}

	// 4. Valid simultaneous parent + child batch move undo: root -> outer -> inner -> batch move both to dest -> undo succeeds.
	outer := h.createFolder("usr-a", "root", "nest-outer")
	inner := h.createFolder("usr-a", outer.ID, "nest-inner")
	nestDest := h.createFolder("usr-a", "root", "nest-dest")
	nestBatch := h.runBatch(fileBatch{
		Operation: "move",
		Target:    nestDest.ID,
		Items:     []fileBatchInput{batchInput(outer, ""), batchInput(inner, "")},
	})
	if got := h.mustUndo("usr-a", nestBatch.OperationID); got != 2 {
		t.Fatalf("nested parent+child undo count=%d want 2", got)
	}
	if h.batchState(outer.ID).ParentID != "root" || h.batchState(inner.ID).ParentID != outer.ID {
		t.Fatalf("nested parent+child not restored: outer=%s inner=%s",
			h.batchState(outer.ID).ParentID, h.batchState(inner.ID).ParentID)
	}
}

func TestUndoFullBatch100Items(t *testing.T) {
	h := newFilesHarness(t)
	items := make([]fileBatchInput, 0, 100)
	ids := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		f := h.createFolder("usr-a", "root", fmt.Sprintf("item-%03d", i))
		ids = append(ids, f.ID)
		items = append(items, batchInput(f, fmt.Sprintf("item-%03d", (i+1)%100)))
	}
	batch := h.runBatch(fileBatch{Operation: "rename", Items: items})
	if !batch.Applied || batch.OperationID == "" {
		t.Fatalf("100-item cyclic rename failed: %+v", batch)
	}
	if got := h.mustUndo("usr-a", batch.OperationID); got != 100 {
		t.Fatalf("100-item undo count=%d want 100", got)
	}
	if h.batchState(ids[0]).DisplayName != "item-000" || h.batchState(ids[99]).DisplayName != "item-099" {
		t.Fatalf("100-item names not restored: %q %q", h.batchState(ids[0]).DisplayName, h.batchState(ids[99]).DisplayName)
	}
	if h.undoAuditCount(batch.OperationID) != 100 {
		t.Fatalf("100-item undo audit count=%d", h.undoAuditCount(batch.OperationID))
	}
}

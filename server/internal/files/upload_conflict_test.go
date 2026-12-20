package files

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
)

type hookStorageDriver struct {
	*diskStorage
	onCompleteMultipart func()
}

func (d *hookStorageDriver) CompleteMultipart(ctx context.Context, storageKey, driverUploadID string, parts []domain.CompletedPart) (*domain.ObjectMeta, error) {
	meta, err := d.diskStorage.CompleteMultipart(ctx, storageKey, driverUploadID, parts)
	if err == nil && d.onCompleteMultipart != nil {
		fn := d.onCompleteMultipart
		d.onCompleteMultipart = nil
		fn()
	}
	return meta, err
}

type uploadConflictHelper struct {
	t *testing.T
	h *filesHarness
}

func (u uploadConflictHelper) create(user, parent, name, mime string, size int, allowConflict bool, policyID string) testResponse {
	u.t.Helper()
	body := map[string]any{
		"parent_id":        parent,
		"display_name":     name,
		"total_size_bytes": strconv.Itoa(size),
		"mime_type":        mime,
	}
	if allowConflict {
		body["allow_conflict"] = true
	}
	if policyID != "" {
		body["policy_id"] = policyID
	}
	raw, _ := json.Marshal(body)
	return u.h.do(http.MethodPost, "/api/v1/uploads", user, string(raw))
}

func (u uploadConflictHelper) startAndPut(user, parent, name, mime, content string, allowConflict bool, policyID string) string {
	u.t.Helper()
	resp := u.create(user, parent, name, mime, len(content), allowConflict, policyID)
	if resp.Status != http.StatusCreated {
		u.t.Fatalf("create upload %s: status=%d body=%s", name, resp.Status, resp.Body)
	}
	id := decodeData[map[string]any](u.t, resp)["upload_id"].(string)
	if len(content) > 0 {
		partResp := u.h.do(http.MethodPut, "/api/v1/uploads/"+id+"/parts/1", user, content)
		if partResp.Status != http.StatusOK {
			u.t.Fatalf("put part %s: status=%d body=%s", name, partResp.Status, partResp.Body)
		}
	}
	return id
}

func (u uploadConflictHelper) complete(user, uploadID, body string, headers ...map[string]string) testResponse {
	u.t.Helper()
	return u.h.do(http.MethodPost, "/api/v1/uploads/"+uploadID+"/complete", user, body, headers...)
}

func assertConflictParams(t *testing.T, resp testResponse, wantID string, wantVersion int, wantCanReplace bool, wantHistoryLimit int) {
	t.Helper()
	if resp.Status != http.StatusConflict {
		t.Fatalf("status=%d want=409 body=%s", resp.Status, resp.Body)
	}
	ae := decodeError(t, resp)
	if ae.Code != domain.CodeNameConflict {
		t.Fatalf("code=%q want=%q body=%s", ae.Code, domain.CodeNameConflict, resp.Body)
	}
	if ae.Params == nil {
		t.Fatalf("missing error.params: %s", resp.Body)
	}
	if got, ok := ae.Params["target_id"].(string); !ok || got != wantID {
		t.Fatalf("target_id=%v want=%q", ae.Params["target_id"], wantID)
	}
	if got, ok := ae.Params["target_version"].(float64); !ok || int(got) != wantVersion {
		t.Fatalf("target_version=%v want=%d", ae.Params["target_version"], wantVersion)
	}
	if got, ok := ae.Params["can_replace"].(bool); !ok || got != wantCanReplace {
		t.Fatalf("can_replace=%v want=%v", ae.Params["can_replace"], wantCanReplace)
	}
	if got, ok := ae.Params["history_limit"].(float64); !ok || int(got) != wantHistoryLimit {
		t.Fatalf("history_limit=%v want=%d", ae.Params["history_limit"], wantHistoryLimit)
	}
}

func TestUploadConflictDefaultAndParams(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// Seed an initial file "Cafe\u0301.txt" -> normalized NFC "Caf\u00e9.txt".
	id0 := up.startAndPut("usr-a", "root", "Cafe\u0301.txt", "text/plain", "orig", false, "")
	first := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", id0, ""), 201))
	checkUploadQuota(t, h, 4, 0)

	// Default create on same user & dir (including NFC equivalent) returns 409 + params without reserving quota.
	resp := up.create("usr-a", "root", "Caf\u00e9.txt", "text/plain", 5, false, "")
	assertConflictParams(t, resp, first.ID, 1, true, 10)
	checkUploadQuota(t, h, 4, 0)

	// Update history_limit -> version bumps to 2 and conflict params reflect updated version & history_limit.
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+first.ID+"/version-policy", "usr-a", `{"history_limit":3}`, map[string]string{"If-Match": "1"}), 200)
	resp = up.create("usr-a", "root", first.DisplayName, "text/plain", 5, false, "")
	assertConflictParams(t, resp, first.ID, 2, true, 3)

	// Same name in another user, another directory, or trashed does not conflict.
	otherUserID := up.startAndPut("usr-b", "root", first.DisplayName, "text/plain", "b", false, "")
	versionStatus(t, up.complete("usr-b", otherUserID, ""), 201)

	sub := h.createFolder("usr-a", "root", "sub")
	subFileID := up.startAndPut("usr-a", sub.ID, first.DisplayName, "text/plain", "sub", false, "")
	versionStatus(t, up.complete("usr-a", subFileID, ""), 201)
	checkUploadQuota(t, h, 7, 0)

	trashedID := up.startAndPut("usr-a", "root", "gone.txt", "text/plain", "xx", false, "")
	trashed := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", trashedID, ""), 201))
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/files/"+trashed.ID, "usr-a", ""), 204)
	freshID := up.startAndPut("usr-a", "root", "gone.txt", "text/plain", "yy", false, "")
	versionStatus(t, up.complete("usr-a", freshID, ""), 201)
	checkUploadQuota(t, h, 11, 0)

	// allow_conflict=true allows creating a staging session but never implies overwrite.
	stagedID := up.startAndPut("usr-a", "root", first.DisplayName, "text/plain", "hello", true, "")
	checkUploadQuota(t, h, 11, 5)

	// Default complete (no body or {}) returns 409 + params and keeps session open, parts intact, quota reserved.
	assertConflictParams(t, up.complete("usr-a", stagedID, ""), first.ID, 2, true, 3)
	assertConflictParams(t, up.complete("usr-a", stagedID, `{}`), first.ID, 2, true, 3)

	// Invalid complete JSON bodies fail with 400 before consuming parts.
	for _, bad := range []string{
		`{"conflict":"overwrite"}`,
		`{"conflict":"keep_both","target_id":"x"}`,
		`{"conflict":"keep_both","target_version":1}`,
		`{"target_id":"x"}`,
		`{"conflict":"replace"}`,
		`{"conflict":"replace","target_id":"` + first.ID + `"}`,
		`{"conflict":"replace","target_id":"` + first.ID + `","target_version":0}`,
		`{"conflict":"replace","target_id":"` + first.ID + `","target_version":"2"}`,
		`{"conflict":"keep_both","extra":true}`,
		`not-json`,
		`null`,
		`[]`,
		`{"conflict":"keep_both"}{"extra":1}`,
	} {
		r := up.complete("usr-a", stagedID, bad)
		if r.Status != http.StatusBadRequest {
			t.Fatalf("bad body %s: status=%d want=400 body=%s", bad, r.Status, r.Body)
		}
	}

	// Verify session is still open with confirmed parts and reservation intact.
	state := decodeData[map[string]any](t, versionStatus(t, h.do(http.MethodGet, "/api/v1/uploads/"+stagedID, "usr-a", ""), 200))
	if state["status"] != "open" || state["confirmed_bytes"] != "5" || len(state["parts"].([]any)) != 1 {
		t.Fatalf("session state damaged after 409/400: %v", state)
	}
	checkUploadQuota(t, h, 11, 5)

	// Same open session can now complete with replace without re-uploading parts.
	replaced := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", stagedID, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, first.ID)), 201))
	if replaced.ID != first.ID || replaced.Version != 3 {
		t.Fatalf("replaced=%+v", replaced)
	}
	checkUploadQuota(t, h, 16, 0)

	// Late conflict: no conflict at create, another file created before complete -> 409 preserves parts for retry.
	lateID := up.startAndPut("usr-a", "root", "late.txt", "text/plain", "new-body", false, "")
	blockerID := up.startAndPut("usr-a", "root", "late.txt", "text/plain", "old", true, "")
	blocker := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", blockerID, ""), 201))
	assertConflictParams(t, up.complete("usr-a", lateID, ""), blocker.ID, 1, true, 10)
	kept := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", lateID, `{"conflict":"keep_both"}`), 201))
	if kept.DisplayName != "late (副本).txt" {
		t.Fatalf("late keep_both name=%q", kept.DisplayName)
	}
	var openCount int
	if err := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM upload_sessions WHERE user_id='usr-a' AND status='open'`).Scan(&openCount); err != nil || openCount != 0 {
		t.Fatalf("openCount=%d err=%v", openCount, err)
	}
}

func TestUploadConflictKeepBothAndConcurrency(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// Original name available -> keep_both uses original name directly.
	idFree := up.startAndPut("usr-a", "root", "free.txt", "text/plain", "a", false, "")
	freeNode := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", idFree, `{"conflict":"keep_both"}`), 201))
	if freeNode.DisplayName != "free.txt" {
		t.Fatalf("expected original name, got %q", freeNode.DisplayName)
	}

	// Conflicting name -> uses nextCopyName preserving extension and incrementing suffix.
	id1 := up.startAndPut("usr-a", "root", "free.txt", "text/plain", "b", true, "")
	copy1 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", id1, `{"conflict":"keep_both"}`, map[string]string{"X-Upload-Batch": "kb_batch"}), 201))
	if copy1.ID == freeNode.ID || copy1.DisplayName != "free (副本).txt" || copy1.Version != 1 {
		t.Fatalf("copy1=%+v", copy1)
	}
	id2 := up.startAndPut("usr-a", "root", "free.txt", "text/plain", "c", true, "")
	copy2 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", id2, `{"conflict":"keep_both"}`), 201))
	if copy2.DisplayName != "free (副本 2).txt" {
		t.Fatalf("copy2=%+v", copy2)
	}

	// Original file content stays untouched.
	if dl := h.do(http.MethodGet, "/api/v1/files/"+freeNode.ID+"/download", "usr-a", ""); string(dl.Body) != "a" {
		t.Fatalf("original modified: %q", dl.Body)
	}
	if dl := h.do(http.MethodGet, "/api/v1/files/"+copy1.ID+"/download", "usr-a", ""); string(dl.Body) != "b" {
		t.Fatalf("copy1 content=%q", dl.Body)
	}

	// Outbox & notify_events record actual copy node ID, actual copy display name, upload_version=1, and batch key.
	var payloadRaw string
	if err := h.db.QueryRow(ctx, `SELECT payload_json FROM outbox_events WHERE aggregate_id=? AND event_type='file.uploaded'`, copy1.ID).Scan(&payloadRaw); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["node_id"] != copy1.ID || payload["display_name"] != "free (副本).txt" || payload["upload_id"] != id1 || int(payload["upload_version"].(float64)) != 1 {
		t.Fatalf("unexpected keep_both outbox payload: %s", payloadRaw)
	}
	var batchID, detail string
	if err := h.db.QueryRow(ctx, `SELECT COALESCE(upload_batch_id,''), detail FROM notify_events WHERE user_id='usr-a' AND event_key=?`, "upload:"+copy1.ID).Scan(&batchID, &detail); err != nil {
		t.Fatal(err)
	}
	if batchID != "kb_batch" || detail != "free (副本).txt" {
		t.Fatalf("notify batch=%q detail=%q", batchID, detail)
	}

	// No-extension and compound-extension files follow nextCopyName.
	for _, tc := range []struct{ orig, want string }{
		{"README", "README (副本)"},
		{"archive.tar.gz", "archive.tar (副本).gz"},
	} {
		a := up.startAndPut("usr-a", "root", tc.orig, "application/octet-stream", "1", false, "")
		versionStatus(t, up.complete("usr-a", a, ""), 201)
		b := up.startAndPut("usr-a", "root", tc.orig, "application/octet-stream", "2", true, "")
		got := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", b, `{"conflict":"keep_both"}`), 201))
		if got.DisplayName != tc.want {
			t.Fatalf("%s -> %q, want %q", tc.orig, got.DisplayName, tc.want)
		}
	}

	// Concurrent collision inside commit tx: hook inserts "race (副本).txt" right after driver consumes parts.
	raceOrigID := up.startAndPut("usr-a", "root", "race.txt", "text/plain", "0", false, "")
	versionStatus(t, up.complete("usr-a", raceOrigID, ""), 201)
	hook := &hookStorageDriver{diskStorage: h.driver}
	h.reg.driver = hook
	raceUpID := up.startAndPut("usr-a", "root", "race.txt", "text/plain", "winner", true, "")
	hook.onCompleteMultipart = func() {
		now := nowString()
		_, err := h.db.Exec(ctx, `
			INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
				version, policy_id, size_bytes, created_at, updated_at)
			VALUES ('node-race-copy', 'usr-a', 'usr-a', 'root', 'race (副本).txt', 'race (副本).txt', 'file', 'doc', '', 1, 'pol-local', 0, ?, ?)
		`, now, now)
		if err != nil {
			t.Errorf("inject concurrent copy: %v", err)
		}
	}
	raceNode := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", raceUpID, `{"conflict":"keep_both"}`), 201))
	if raceNode.DisplayName != "race (副本 2).txt" {
		t.Fatalf("concurrent keep_both=%q want='race (副本 2).txt'", raceNode.DisplayName)
	}

	// Replay completed keep_both upload with body or without body always returns same node.
	replay1 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", raceUpID, `{"conflict":"keep_both"}`), 200))
	replay2 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", raceUpID, ""), 200))
	if replay1.ID != raceNode.ID || replay2.ID != raceNode.ID {
		t.Fatalf("keep_both replay mismatch: %s / %s vs %s", replay1.ID, replay2.ID, raceNode.ID)
	}
}

func TestUploadConflictReplaceMetadataOutboxAndReplay(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// Add a second storage policy to verify cross-policy replacement.
	versionExec(t, h, `INSERT INTO storage_policies(id,name,label,driver,quota_total_bytes,max_file_size_bytes,created_at,updated_at)
		VALUES ('pol-alt','alt','备用','local',1048576,1048576,'','')`)
	versionExec(t, h, `INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','pol-alt')`)

	// Create v1 with batch_1.
	up1 := up.startAndPut("usr-a", "root", "spec.txt", "text/plain", "v1-content", false, "pol-local")
	node1 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up1, "", map[string]string{"X-Upload-Batch": "batch_1"}), 201))
	var ver1ID string
	if err := h.db.QueryRow(ctx, `SELECT id FROM node_versions WHERE node_id=? AND version_no=1`, node1.ID).Scan(&ver1ID); err != nil {
		t.Fatal(err)
	}

	// Attach tags, custom_meta, starred (bumps version 1 -> 2), and an active share link.
	patched := decodeData[domain.NodeDTO](t, versionStatus(t, h.do(http.MethodPatch, "/api/v1/files/"+node1.ID, "usr-a",
		`{"tags":["work","keep"],"custom_meta":{"owner":"team"},"starred":true}`, map[string]string{"If-Match": "1"}), 200))
	if patched.Version != 2 {
		t.Fatalf("patched version=%d", patched.Version)
	}
	now := nowString()
	versionExec(t, h, `INSERT INTO shares (id, owner_id, node_id, token_hash, created_at, updated_at)
		VALUES ('shr-1', 'usr-a', ?, 'tok-hash-1', ?, ?)`, node1.ID, now, now)

	// Upload two-part replacement on pol-alt with new MIME type and batch_2.
	resp := up.create("usr-a", "root", "spec.txt", "video/mp4", 11, true, "pol-alt")
	if resp.Status != http.StatusCreated {
		t.Fatalf("create replace: %d %s", resp.Status, resp.Body)
	}
	up2 := decodeData[map[string]any](t, resp)["upload_id"].(string)
	versionStatus(t, h.do(http.MethodPut, "/api/v1/uploads/"+up2+"/parts/1", "usr-a", `{"v":`), 200)
	versionStatus(t, h.do(http.MethodPut, "/api/v1/uploads/"+up2+"/parts/2", "usr-a", `"two"}`), 200)

	node2 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up2,
		fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, node1.ID),
		map[string]string{"X-Upload-Batch": "batch_2"}), 201))

	if node2.ID != node1.ID || node2.Version != 3 || node2.ETag == patched.ETag {
		t.Fatalf("node2 identity/version/etag: %+v", node2)
	}
	if node2.PolicyID != "pol-alt" || node2.MimeType != "video/mp4" || node2.FileType != "video" || node2.MediaKind != "video" || node2.SizeBytes != "11" {
		t.Fatalf("node2 attributes not updated: %+v", node2)
	}
	if !node2.Starred || len(node2.Tags) != 2 || node2.Tags[0] != "work" || node2.CustomMeta["owner"] != "team" || node2.CreatedAt != node1.CreatedAt {
		t.Fatalf("node2 metadata lost: %+v", node2)
	}
	var shareNodeID string
	if err := h.db.QueryRow(ctx, `SELECT node_id FROM shares WHERE id='shr-1' AND revoked_at IS NULL`).Scan(&shareNodeID); err != nil || shareNodeID != node1.ID {
		t.Fatalf("share lost: node=%q err=%v", shareNodeID, err)
	}
	if dl := h.do(http.MethodGet, "/api/v1/files/"+node1.ID+"/download", "usr-a", ""); string(dl.Body) != `{"v":"two"}` {
		t.Fatalf("download v3=%q", dl.Body)
	}
	if oldDl := h.do(http.MethodGet, "/api/v1/files/"+node1.ID+"/versions/"+ver1ID+"/download", "usr-a", ""); string(oldDl.Body) != "v1-content" {
		t.Fatalf("download v1 history=%q", oldDl.Body)
	}

	// Verify outbox payload & version-scoped notify_events batches.
	var payloadRaw string
	if err := h.db.QueryRow(ctx, `SELECT payload_json FROM outbox_events WHERE aggregate_id=? AND event_type='file.uploaded' ORDER BY rowid DESC LIMIT 1`, node1.ID).Scan(&payloadRaw); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["node_id"] != node1.ID || payload["display_name"] != "spec.txt" || payload["upload_id"] != up2 || int(payload["upload_version"].(float64)) != 3 {
		t.Fatalf("replace outbox payload=%s", payloadRaw)
	}
	for key, wantBatch := range map[string]string{
		"upload:" + node1.ID:         "batch_1",
		"upload:" + node1.ID + ":v3": "batch_2",
	} {
		var gotBatch string
		if err := h.db.QueryRow(ctx, `SELECT COALESCE(upload_batch_id,'') FROM notify_events WHERE user_id='usr-a' AND event_key=?`, key).Scan(&gotBatch); err != nil || gotBatch != wantBatch {
			t.Fatalf("notify event_key=%s batch=%q want=%q err=%v", key, gotBatch, wantBatch, err)
		}
	}

	// Replace with 0-byte upload, then replace 0-byte with non-empty upload.
	upZero := up.startAndPut("usr-a", "root", "spec.txt", "text/plain", "", true, "pol-local")
	nodeZero := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", upZero,
		fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":3}`, node1.ID)), 201))
	if nodeZero.ID != node1.ID || nodeZero.Version != 4 || nodeZero.SizeBytes != "0" {
		t.Fatalf("0-byte replace: %+v", nodeZero)
	}
	if dl := h.do(http.MethodGet, "/api/v1/files/"+node1.ID+"/download", "usr-a", ""); len(dl.Body) != 0 {
		t.Fatalf("expected empty content, got %q", dl.Body)
	}
	upNonZero := up.startAndPut("usr-a", "root", "spec.txt", "text/plain", "z", true, "pol-local")
	nodeFinal := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", upNonZero,
		fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":4}`, node1.ID)), 201))
	if nodeFinal.Version != 5 || nodeFinal.SizeBytes != "1" {
		t.Fatalf("final replace: %+v", nodeFinal)
	}

	// Replaying completed replace upload (up2) even after later versions still returns 200 with same node and no duplicate outbox/versions.
	var outboxBefore, versionsBefore int
	_ = h.db.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events WHERE aggregate_id=?`, node1.ID).Scan(&outboxBefore)
	_ = h.db.QueryRow(ctx, `SELECT COUNT(*) FROM node_versions WHERE node_id=?`, node1.ID).Scan(&versionsBefore)

	rep1 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up2,
		fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, node1.ID)), 200))
	rep2 := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up2, ""), 200))
	if rep1.ID != node1.ID || rep2.ID != node1.ID {
		t.Fatalf("replace replay returned wrong node: %s / %s", rep1.ID, rep2.ID)
	}
	var outboxAfter, versionsAfter int
	_ = h.db.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events WHERE aggregate_id=?`, node1.ID).Scan(&outboxAfter)
	_ = h.db.QueryRow(ctx, `SELECT COUNT(*) FROM node_versions WHERE node_id=?`, node1.ID).Scan(&versionsAfter)
	if outboxAfter != outboxBefore || versionsAfter != versionsBefore {
		t.Fatalf("replay mutated state: outbox %d->%d versions %d->%d", outboxBefore, outboxAfter, versionsBefore, versionsAfter)
	}
	checkUploadQuota(t, h, 22, 0)
}

func TestUploadConflictReplaceValidationAndPostDriverRace(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// Create target in root and another file in sub-folder and another user.
	origUp := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "v1", false, "")
	target := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", origUp, ""), 201))

	sub := h.createFolder("usr-a", "root", "other-dir")
	otherDirUp := up.startAndPut("usr-a", sub.ID, "target.txt", "text/plain", "other-dir", false, "")
	otherDirNode := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", otherDirUp, ""), 201))

	otherUserUp := up.startAndPut("usr-b", "root", "target.txt", "text/plain", "other-user", false, "")
	otherUserNode := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-b", otherUserUp, ""), 201))

	// Cross-user / cross-dir target_id when root has target.txt -> 409 with usr-a's root target, never touches other nodes.
	staged := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "new", true, "")
	assertConflictParams(t, up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, otherDirNode.ID)), target.ID, 1, true, 10)
	assertConflictParams(t, up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, otherUserNode.ID)), target.ID, 1, true, 10)

	// Stale version before complete -> 409 with latest version, session & parts preserved.
	versionStatus(t, h.do(http.MethodPatch, "/api/v1/files/"+target.ID, "usr-a", `{"starred":true}`, map[string]string{"If-Match": "1"}), 200)
	assertConflictParams(t, up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, target.ID)), target.ID, 2, true, 10)

	// Target swapped (deleted + new file created with same name) -> 409 with new target_id.
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/files/"+target.ID, "usr-a", ""), 204)
	// Missing target while nothing occupies name -> 412 VERSION_CONFLICT, session & parts preserved.
	missingResp := up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, target.ID))
	if missingResp.Status != http.StatusPreconditionFailed || decodeError(t, missingResp).Code != domain.CodeVersionConflict {
		t.Fatalf("missing target: status=%d body=%s", missingResp.Status, missingResp.Body)
	}
	// Cross-user target_id when usr-a's directory has no conflict -> 412 VERSION_CONFLICT.
	crossMissing := up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, otherUserNode.ID))
	if crossMissing.Status != http.StatusPreconditionFailed || decodeError(t, crossMissing).Code != domain.CodeVersionConflict {
		t.Fatalf("cross-user missing: status=%d body=%s", crossMissing.Status, crossMissing.Body)
	}

	// Create replacement file at same name (swapped target).
	swapUp := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "swapped", false, "")
	swapped := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", swapUp, ""), 201))
	assertConflictParams(t, up.complete("usr-a", staged, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, target.ID)), swapped.ID, 1, true, 10)

	// Confirm otherDirNode and otherUserNode were never touched.
	if dl := h.do(http.MethodGet, "/api/v1/files/"+otherDirNode.ID+"/download", "usr-a", ""); string(dl.Body) != "other-dir" {
		t.Fatalf("otherDir modified: %q", dl.Body)
	}
	if dl := h.do(http.MethodGet, "/api/v1/files/"+otherUserNode.ID+"/download", "usr-b", ""); string(dl.Body) != "other-user" {
		t.Fatalf("otherUser modified: %q", dl.Body)
	}
	// Cancel staged session cleanly.
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/uploads/"+staged, "usr-a", ""), 204)

	// Post-driver races inside WithTx: verify conflict/version errors AND cleanup (session canceled, quota released, object deleted).
	hook := &hookStorageDriver{diskStorage: h.driver}
	h.reg.driver = hook

	// Race 1: target version bumps after driver.CompleteMultipart.
	race1 := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "race1", true, "")
	var key1 string
	_ = h.db.QueryRow(ctx, `SELECT storage_key FROM upload_sessions WHERE id=?`, race1).Scan(&key1)
	hook.onCompleteMultipart = func() {
		versionExec(t, h, `UPDATE nodes SET version=version+1 WHERE id=?`, swapped.ID)
	}
	assertConflictParams(t, up.complete("usr-a", race1, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, swapped.ID)), swapped.ID, 2, true, 10)
	assertPostDriverCleaned(t, h, race1, key1)

	// Race 2: target swapped with another node after driver.CompleteMultipart -> 409 with new target_id + cleanup.
	raceSwap := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "swap!", true, "")
	var keySwap string
	_ = h.db.QueryRow(ctx, `SELECT storage_key FROM upload_sessions WHERE id=?`, raceSwap).Scan(&keySwap)
	hook.onCompleteMultipart = func() {
		now := nowString()
		versionExec(t, h, `UPDATE nodes SET deleted_at=? WHERE id=?`, now, swapped.ID)
		versionExec(t, h, `INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, policy_id, size_bytes, history_limit, created_at, updated_at)
			VALUES ('node-swapped', 'usr-a', 'usr-a', 'root', 'target.txt', 'target.txt', 'file', 'doc', '', 1, 'pol-local', 0, 5, ?, ?)`, now, now)
	}
	assertConflictParams(t, up.complete("usr-a", raceSwap, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, swapped.ID)), "node-swapped", 1, true, 5)
	assertPostDriverCleaned(t, h, raceSwap, keySwap)

	// Race 3: target disappears after driver.CompleteMultipart -> 412 VERSION_CONFLICT + cleanup.
	race2 := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "race2", true, "")
	var key2 string
	_ = h.db.QueryRow(ctx, `SELECT storage_key FROM upload_sessions WHERE id=?`, race2).Scan(&key2)
	hook.onCompleteMultipart = func() {
		versionExec(t, h, `UPDATE nodes SET deleted_at=? WHERE id='node-swapped'`, nowString())
	}
	r2 := up.complete("usr-a", race2, `{"conflict":"replace","target_id":"node-swapped","target_version":1}`)
	if r2.Status != http.StatusPreconditionFailed || decodeError(t, r2).Code != domain.CodeVersionConflict {
		t.Fatalf("race2: status=%d body=%s", r2.Status, r2.Body)
	}
	assertPostDriverCleaned(t, h, race2, key2)

	// Race 4: default mode concurrent insert after driver.CompleteMultipart -> 409 with latest params + cleanup.
	race3 := up.startAndPut("usr-a", "root", "target.txt", "text/plain", "race3", false, "")
	var key3 string
	_ = h.db.QueryRow(ctx, `SELECT storage_key FROM upload_sessions WHERE id=?`, race3).Scan(&key3)
	hook.onCompleteMultipart = func() {
		now := nowString()
		versionExec(t, h, `INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind,
			version, policy_id, size_bytes, history_limit, created_at, updated_at)
			VALUES ('node-raced', 'usr-a', 'usr-a', 'root', 'target.txt', 'target.txt', 'file', 'doc', '', 1, 'pol-local', 0, 7, ?, ?)`, now, now)
	}
	assertConflictParams(t, up.complete("usr-a", race3, ""), "node-raced", 1, true, 7)
	assertPostDriverCleaned(t, h, race3, key3)
}

func assertPostDriverCleaned(t *testing.T, h *filesHarness, uploadID, storageKey string) {
	t.Helper()
	ctx := t.Context()
	var status string
	var partCount int
	var reserved int64
	if err := h.db.QueryRow(ctx, `SELECT status FROM upload_sessions WHERE id=?`, uploadID).Scan(&status); err != nil || status != "canceled" {
		t.Fatalf("session %s status=%q want='canceled' err=%v", uploadID, status, err)
	}
	if err := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM upload_parts WHERE upload_id=?`, uploadID).Scan(&partCount); err != nil || partCount != 0 {
		t.Fatalf("parts=%d err=%v", partCount, err)
	}
	if err := h.db.QueryRow(ctx, `SELECT quota_reserved_bytes FROM users WHERE id='usr-a'`).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("reserved=%d err=%v", reserved, err)
	}
	if _, err := os.Stat(h.driver.path(storageKey)); !os.IsNotExist(err) {
		t.Fatalf("assembled object %s was not deleted: err=%v", storageKey, err)
	}
}

func TestUploadConflictLocksAndFolders(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// 1. Directory conflict: can_replace=false, replace rejected 400 with parts preserved, keep_both succeeds.
	dir := h.createFolder("usr-a", "root", "docs")
	assertConflictParams(t, up.create("usr-a", "root", "docs", "text/plain", 3, false, ""), dir.ID, dir.Version, false, 10)
	dirUp := up.startAndPut("usr-a", "root", "docs", "text/plain", "abc", true, "")
	if r := up.complete("usr-a", dirUp, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":%d}`, dir.ID, dir.Version)); r.Status != http.StatusBadRequest {
		t.Fatalf("replace folder: status=%d body=%s", r.Status, r.Body)
	}
	dirCopy := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", dirUp, `{"conflict":"keep_both"}`), 201))
	if dirCopy.DisplayName != "docs (副本)" {
		t.Fatalf("folder keep_both=%q", dirCopy.DisplayName)
	}

	// 2. Locked file (nodes.locked=1): can_replace=false, replace rejected 423 with parts preserved, keep_both succeeds.
	lockFileUp := up.startAndPut("usr-a", "root", "locked.txt", "text/plain", "v1", false, "")
	lockFile := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", lockFileUp, ""), 201))
	lockFile = decodeData[domain.NodeDTO](t, versionStatus(t, h.do(http.MethodPatch, "/api/v1/files/"+lockFile.ID, "usr-a", `{"locked":true}`, map[string]string{"If-Match": "1"}), 200))
	assertConflictParams(t, up.create("usr-a", "root", "locked.txt", "text/plain", 3, false, ""), lockFile.ID, lockFile.Version, false, 10)
	tryLocked := up.startAndPut("usr-a", "root", "locked.txt", "text/plain", "new", true, "")
	if r := up.complete("usr-a", tryLocked, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":%d}`, lockFile.ID, lockFile.Version)); r.Status != http.StatusLocked {
		t.Fatalf("replace locked file: status=%d body=%s", r.Status, r.Body)
	}
	keptLocked := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", tryLocked, `{"conflict":"keep_both"}`), 201))
	if keptLocked.DisplayName != "locked (副本).txt" {
		t.Fatalf("locked keep_both=%q", keptLocked.DisplayName)
	}

	// 3. WebDAV lock on target file: can_replace=false, replace rejected 423 with parts preserved, keep_both succeeds.
	versionExec(t, h, `INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
		VALUES('dav-1','usr-a','dav','dav','','/',0,'')`)
	davFileUp := up.startAndPut("usr-a", "root", "dav.txt", "text/plain", "v1", false, "")
	davFile := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", davFileUp, ""), 201))
	versionExec(t, h, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
		VALUES('usr-a',?,'dav-1','tok-file','0',?)`, davFile.ID, time.Now().Unix()+300)
	assertConflictParams(t, up.create("usr-a", "root", "dav.txt", "text/plain", 3, false, ""), davFile.ID, 1, false, 10)
	tryDav := up.startAndPut("usr-a", "root", "dav.txt", "text/plain", "v2!", true, "")
	if r := up.complete("usr-a", tryDav, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, davFile.ID)); r.Status != http.StatusLocked {
		t.Fatalf("replace dav-locked file: status=%d body=%s", r.Status, r.Body)
	}
	// After removing DAV lock, the preserved session completes replace cleanly.
	versionExec(t, h, `DELETE FROM dav_locks WHERE node_id=?`, davFile.ID)
	replacedDav := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", tryDav, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, davFile.ID)), 201))
	if replacedDav.ID != davFile.ID || replacedDav.Version != 2 {
		t.Fatalf("replacedDav=%+v", replacedDav)
	}

	// 3b. Office/WOPI lock on target file also blocks replace with 423 and sets can_replace=false.
	versionExec(t, h, `INSERT INTO wopi_locks(node_id,lock_value,version,expires_ms) VALUES(?,'wopi-tok',2,?)`, davFile.ID, time.Now().Add(time.Minute).UnixMilli())
	assertConflictParams(t, up.create("usr-a", "root", "dav.txt", "text/plain", 2, false, ""), davFile.ID, 2, false, 10)
	tryWopi := up.startAndPut("usr-a", "root", "dav.txt", "text/plain", "v3", true, "")
	if r := up.complete("usr-a", tryWopi, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, davFile.ID)); r.Status != http.StatusLocked {
		t.Fatalf("replace wopi-locked file: status=%d body=%s", r.Status, r.Body)
	}
	versionExec(t, h, `DELETE FROM wopi_locks WHERE node_id=?`, davFile.ID)
	versionStatus(t, h.do(http.MethodDelete, "/api/v1/uploads/"+tryWopi, "usr-a", ""), 204)

	// 4. WebDAV lock on parent directory blocks create (even with allow_conflict=true) and complete (keep_both & replace).
	lockedDir := h.createFolder("usr-a", "root", "locked-dir")
	inDirUp := up.startAndPut("usr-a", lockedDir.ID, "item.txt", "text/plain", "v1", false, "")
	inDirFile := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", inDirUp, ""), 201))
	pendingInDir := up.startAndPut("usr-a", lockedDir.ID, "item.txt", "text/plain", "v2", true, "")
	versionExec(t, h, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
		VALUES('usr-a',?,'dav-1','tok-dir','0',?)`, lockedDir.ID, time.Now().Unix()+300)
	if r := up.create("usr-a", lockedDir.ID, "item.txt", "text/plain", 2, true, ""); r.Status != http.StatusLocked {
		t.Fatalf("create in dav-locked dir: status=%d body=%s", r.Status, r.Body)
	}
	if r := up.complete("usr-a", pendingInDir, `{"conflict":"keep_both"}`); r.Status != http.StatusLocked {
		t.Fatalf("keep_both in dav-locked dir: status=%d body=%s", r.Status, r.Body)
	}
	if r := up.complete("usr-a", pendingInDir, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, inDirFile.ID)); r.Status != http.StatusLocked {
		t.Fatalf("replace in dav-locked dir: status=%d body=%s", r.Status, r.Body)
	}
	versionExec(t, h, `DELETE FROM dav_locks WHERE node_id=?`, lockedDir.ID)
	versionStatus(t, up.complete("usr-a", pendingInDir, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, inDirFile.ID)), 201)

	// 5. Post-driver DAV lock race inside WithTx returns 423 and cleans up.
	hook := &hookStorageDriver{diskStorage: h.driver}
	h.reg.driver = hook
	raceDav := up.startAndPut("usr-a", lockedDir.ID, "item.txt", "text/plain", "v3", true, "")
	var raceKey string
	_ = h.db.QueryRow(ctx, `SELECT storage_key FROM upload_sessions WHERE id=?`, raceDav).Scan(&raceKey)
	hook.onCompleteMultipart = func() {
		versionExec(t, h, `INSERT INTO dav_locks(user_id,node_id,account_id,token,depth,expires_at)
			VALUES('usr-a',?,'dav-1','tok-race','0',?)`, inDirFile.ID, time.Now().Unix()+300)
	}
	if r := up.complete("usr-a", raceDav, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, inDirFile.ID)); r.Status != http.StatusLocked {
		t.Fatalf("post-driver dav lock race: status=%d body=%s", r.Status, r.Body)
	}
	assertPostDriverCleaned(t, h, raceDav, raceKey)
}

func TestUploadConflictHistoryAndQuota(t *testing.T) {
	h := uploadHarness(t)
	up := uploadConflictHelper{t: t, h: h}
	ctx := t.Context()

	// v1: 6 bytes.
	up1 := up.startAndPut("usr-a", "root", "quota.bin", "application/octet-stream", "123456", false, "")
	node := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up1, ""), 201))
	var v1ID, v1Obj string
	if err := h.db.QueryRow(ctx, `SELECT id, object_id FROM node_versions WHERE node_id=? AND version_no=1`, node.ID).Scan(&v1ID, &v1Obj); err != nil {
		t.Fatal(err)
	}
	checkUploadQuota(t, h, 6, 0)

	// Default history_limit=10 -> v2 (4 bytes) retains both versions; used = 6 + 4 = 10.
	up2 := up.startAndPut("usr-a", "root", "quota.bin", "application/octet-stream", "abcd", true, "")
	node = decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up2, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":1}`, node.ID)), 201))
	var v2ID string
	if err := h.db.QueryRow(ctx, `SELECT id FROM node_versions WHERE node_id=? AND version_no=2`, node.ID).Scan(&v2ID); err != nil {
		t.Fatal(err)
	}
	checkUploadQuota(t, h, 10, 0)
	if dl := h.do(http.MethodGet, "/api/v1/files/"+node.ID+"/versions/"+v1ID+"/download", "usr-a", ""); string(dl.Body) != "123456" {
		t.Fatalf("v1 history=%q", dl.Body)
	}

	// Set history_limit=1 (bumps version 2 -> 3, retains v1 & v2).
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+node.ID+"/version-policy", "usr-a", `{"history_limit":1}`, map[string]string{"If-Match": "2"}), 200)

	// Quota feasibility: create MUST reserve full new content size (3 bytes) even when pruning v1 (6 bytes) will lower net usage.
	versionExec(t, h, `UPDATE users SET quota_limit_bytes=12 WHERE id='usr-a'`)
	if r := up.create("usr-a", "root", "quota.bin", "application/octet-stream", 3, true, ""); r.Status != http.StatusConflict || decodeError(t, r).Code != domain.CodeQuotaExceeded {
		t.Fatalf("expected QUOTA_EXCEEDED on full reservation: status=%d body=%s", r.Status, r.Body)
	}
	checkUploadQuota(t, h, 10, 0)

	// With limit=13 (10 + 3), create reserves full 3 bytes; replace prunes v1 (6 bytes) and commits net -3 -> used = 7, reserved = 0.
	versionExec(t, h, `UPDATE users SET quota_limit_bytes=13 WHERE id='usr-a'`)
	up3 := up.startAndPut("usr-a", "root", "quota.bin", "application/octet-stream", "xyz", true, "")
	checkUploadQuota(t, h, 10, 3)
	node = decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up3, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":3}`, node.ID)), 201))
	if node.Version != 4 {
		t.Fatalf("version=%d want=4", node.Version)
	}
	checkUploadQuota(t, h, 7, 0)

	// v1 was pruned (ref_count=0, purge_after set), v2 remains downloadable.
	var v1Refs int
	var v1Purge string
	if err := h.db.QueryRow(ctx, `SELECT ref_count, COALESCE(purge_after,'') FROM objects WHERE id=?`, v1Obj).Scan(&v1Refs, &v1Purge); err != nil || v1Refs != 0 || v1Purge == "" {
		t.Fatalf("v1 object refs=%d purge=%q err=%v", v1Refs, v1Purge, err)
	}
	if r := h.do(http.MethodGet, "/api/v1/files/"+node.ID+"/versions/"+v1ID+"/download", "usr-a", ""); r.Status != http.StatusNotFound {
		t.Fatalf("pruned v1 still downloadable: %d", r.Status)
	}
	if dl := h.do(http.MethodGet, "/api/v1/files/"+node.ID+"/versions/"+v2ID+"/download", "usr-a", ""); string(dl.Body) != "abcd" {
		t.Fatalf("v2 history=%q", dl.Body)
	}

	// Set history_limit=0 (bumps version 4 -> 5, immediately prunes v2 -> used=3).
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+node.ID+"/version-policy", "usr-a", `{"history_limit":0}`, map[string]string{"If-Match": "4"}), 200)
	checkUploadQuota(t, h, 3, 0)

	// Preserve future purge_after on current object; replace 3 bytes with 1 byte -> used = 1, reserved = 0.
	var v4Obj string
	_ = h.db.QueryRow(ctx, `SELECT object_id FROM nodes WHERE id=?`, node.ID).Scan(&v4Obj)
	versionExec(t, h, `UPDATE objects SET purge_after='2099-01-01T00:00:00Z' WHERE id=?`, v4Obj)
	up4 := up.startAndPut("usr-a", "root", "quota.bin", "application/octet-stream", "!", true, "")
	checkUploadQuota(t, h, 3, 1)
	node = decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up4, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":5}`, node.ID)), 201))
	checkUploadQuota(t, h, 1, 0)
	var v4Refs int
	var v4Purge string
	if err := h.db.QueryRow(ctx, `SELECT ref_count, COALESCE(purge_after,'') FROM objects WHERE id=?`, v4Obj).Scan(&v4Refs, &v4Purge); err != nil || v4Refs != 0 || v4Purge != "2099-01-01T00:00:00Z" {
		t.Fatalf("v4 object refs=%d purge=%q err=%v", v4Refs, v4Purge, err)
	}
	var count int
	if err := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM node_versions WHERE node_id=?`, node.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("retained versions=%d want=1 err=%v", count, err)
	}

	// Replace 1 byte (history_limit=0) with larger 8-byte file: needs limit >= 9 for create reservation, commits net +7 -> used=8.
	versionExec(t, h, `UPDATE users SET quota_limit_bytes=9 WHERE id='usr-a'`)
	up5 := up.startAndPut("usr-a", "root", "quota.bin", "application/octet-stream", "12345678", true, "")
	checkUploadQuota(t, h, 1, 8)
	node = decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up5, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":6}`, node.ID)), 201))
	checkUploadQuota(t, h, 8, 0)
	if node.Version != 7 || node.SizeBytes != "8" {
		t.Fatalf("larger replace: %+v", node)
	}
}

func TestUploadConflictReplaceNonDBQuotaFallback(t *testing.T) {
	// Exercise the !dbQuotaHandled path (fakeAuth) with negative net quota delta.
	h := newFilesHarness(t)
	up := uploadConflictHelper{t: t, h: h}

	up1 := up.startAndPut("usr-a", "root", "shrink.txt", "text/plain", "123456", false, "")
	node := decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up1, ""), 201))
	versionStatus(t, h.do(http.MethodPut, "/api/v1/files/"+node.ID+"/version-policy", "usr-a", `{"history_limit":0}`, map[string]string{"If-Match": "1"}), 200)
	if h.auth.usedBytes("usr-a") != 6 {
		t.Fatalf("used=%d want=6", h.auth.usedBytes("usr-a"))
	}

	up2 := up.startAndPut("usr-a", "root", "shrink.txt", "text/plain", "ab", true, "")
	node = decodeData[domain.NodeDTO](t, versionStatus(t, up.complete("usr-a", up2, fmt.Sprintf(`{"conflict":"replace","target_id":%q,"target_version":2}`, node.ID)), 201))
	if node.Version != 3 || h.auth.usedBytes("usr-a") != 2 || h.auth.reservedBytes() != 0 {
		t.Fatalf("fakeAuth replace: ver=%d used=%d reserved=%d", node.Version, h.auth.usedBytes("usr-a"), h.auth.reservedBytes())
	}
}

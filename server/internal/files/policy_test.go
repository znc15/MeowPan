package files

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/storage"
)

func policyFixture(t *testing.T) (*filesHarness, func(string, ...any)) {
	h := newFilesHarness(t)
	h.service.storageReg = storage.NewRegistry(h.db, h.cfg)
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, e := h.db.Exec(t.Context(), stmt, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO storage_policies(id,name,label,driver,region,endpoint,quota_total_bytes,max_file_size_bytes,created_at,updated_at)
 VALUES ('cold','cold','归档','local','east',?,32,12,'','')`, t.TempDir())
	return h, exec
}

func TestPolicySelectionAndReservations(t *testing.T) {
	h, exec := policyFixture(t)
	ctx, s := t.Context(), h.service
	parent := h.createFolder("usr-a", "root", "parent")
	child := h.createFolder("usr-a", parent.ID, "child")
	endpoint := "/api/v1/files/" + parent.ID + "/policy"
	if res := h.do("PUT", endpoint, "usr-a", `{"policy_id":"cold"}`); res.Status != 403 {
		t.Fatal(res.Status, string(res.Body))
	}
	if _, _, _, ae := s.resolveWritePolicy(ctx, "usr-a", child.ID, "cold", "text/plain", 2); ae == nil || ae.HTTPStatus != 403 {
		t.Fatal(ae)
	}
	exec("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','cold')")
	reg := s.storageReg.(*storage.Registry)
	mux := http.NewServeMux()
	reg.RegisterRoutes(mux, h.auth)
	storageHTTP := *h
	storageHTTP.handler = mux
	if res := storageHTTP.do("POST", "/api/v1/policies/pol-s3/probe", "usr-a", ""); res.Status != 403 {
		t.Fatalf("foreign policy probe: %d", res.Status)
	}
	ps, ae := reg.ListUserPolicies(ctx, "usr-a")
	if ae != nil || len(ps) != 2 || ps[0].ID != "pol-local" || !ps[0].IsDefault || ps[1].IsDefault {
		t.Fatal(ps, ae)
	}
	if res := h.do("PUT", endpoint, "usr-a", `{"policy_id":"cold"}`); res.Status != 200 {
		t.Fatal(res.Status, string(res.Body))
	}
	hint := decodeData[policyHint](t, h.do("GET", "/api/v1/files/"+child.ID+"/policy", "usr-a", ""))
	if hint.Source != "ancestor" || hint.Effective != "cold" {
		t.Fatal(hint)
	}
	if h.createMarkdown("usr-a", child.ID, "memo", "abc").PolicyID != "cold" {
		t.Fatal("wrong inherited target")
	}
	if id, _, _, e := s.resolveWritePolicy(ctx, "usr-a", child.ID, "pol-local", "text/plain", 2); e != nil || id != "pol-local" {
		t.Fatal(id, e)
	}
	exec("UPDATE storage_policies SET allowed_mime_types='[\"text/*\"]' WHERE id='cold'")
	for _, body := range []string{`{"policy_id":"cold","display_name":"a.jpg","mime_type":"image/jpeg","total_size_bytes":"3"}`, `{"policy_id":"cold","display_name":"a.txt","mime_type":"text/plain","total_size_bytes":"13"}`} {
		if r := h.do("POST", "/api/v1/uploads", "usr-a", body); r.Status != 400 {
			t.Fatal(r.Status, string(r.Body))
		}
	}
	exec("UPDATE storage_policies SET quota_total_bytes=8 WHERE id='cold'")
	res := h.do("POST", "/api/v1/uploads", "usr-a", `{"policy_id":"cold","display_name":"a.txt","mime_type":"text/plain; charset=utf-8","total_size_bytes":"5"}`)
	if res.Status != 201 {
		t.Fatal(res.Status, string(res.Body))
	}
	upload := decodeData[map[string]any](t, res)["upload_id"].(string)
	if _, _, _, ae = s.resolveWritePolicy(ctx, "usr-a", "root", "cold", "text/plain", 1); ae == nil || ae.HTTPStatus != 409 {
		t.Fatal(ae)
	}
	if err := h.db.WithTx(ctx, func(tx *db.Tx) error {
		if e := s.checkWritePolicyTx(ctx, tx, "usr-a", "cold", "text/plain", 5, upload); e != nil {
			return e
		}
		if e := s.checkWritePolicyTx(ctx, tx, "usr-a", "cold", "text/plain", 5, ""); e == nil {
			t.Fatal("overbooked")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM group_policies")
	if id, _, _, e := s.resolveWritePolicy(ctx, "usr-a", child.ID, "", "text/plain", 1); e != nil || id != "pol-local" {
		t.Fatal(id, e)
	}
	if r := h.do("GET", "/api/v1/files/"+parent.ID+"/policy", "usr-b", ""); r.Status != 404 {
		t.Fatal(r.Status)
	}
}

func TestPolicyWeightsAndStreamLimits(t *testing.T) {
	h, exec := policyFixture(t)
	s, ctx := h.service, t.Context()
	exec("INSERT INTO group_policies(group_id,policy_id,weight) VALUES('grp-user','pol-local',0),('grp-user','cold',10)")
	exec("UPDATE groups SET balance_region='east' WHERE id='grp-user'")
	if id, _, _, e := s.resolveWritePolicy(ctx, "usr-a", "root", "", "text/plain", 2); e != nil || id != "cold" {
		t.Fatal(id, e)
	}
	exec("UPDATE groups SET balance_region='west' WHERE id='grp-user'")
	if _, _, _, e := s.resolveWritePolicy(ctx, "usr-a", "root", "", "text/plain", 2); e == nil {
		t.Fatal("cross-region routing")
	}
	exec("UPDATE groups SET balance_region='' WHERE id='grp-user'")
	exec("UPDATE storage_policies SET quota_total_bytes=3,allowed_mime_types='[\"text/plain\"]' WHERE id='cold'")
	if r := h.do("POST", "/api/v1/files/markdown", "usr-a", `{"name":"a","policy_id":"cold","content":"x"}`); r.Status != 400 {
		t.Fatal(r.Status, string(r.Body))
	}
	s.authSvc = auth.NewService(h.db, h.cfg)
	in := StreamWrite{User: "usr-a", Name: "a.txt", Policy: "cold", Size: -1, Mime: "text/plain", Source: "test"}
	if _, e := s.StoreStream(ctx, in, strings.NewReader("1234")); e == nil {
		t.Fatal("unknown stream exceeded free space")
	}
	if _, e := s.StoreStream(ctx, in, strings.NewReader("123")); e != nil {
		t.Fatal(e)
	}
}

func TestPolicyBatchMovesAndImport(t *testing.T) {
	h, exec := policyFixture(t)
	s, ctx := h.service, t.Context()
	n := h.createMarkdown("usr-b", "root", "move", "123")
	exec("UPDATE users SET role='admin',group_id='grp-admin' WHERE id='usr-a'")
	body := fmt.Sprintf(`{"kind":"move","owner_id":"usr-b","node_ids":[%q],"target_id":"cold","reason":"maintenance"}`, n.ID)
	if res := h.do("POST", "/api/v1/policy-batches", "usr-a", body); res.Status != 403 {
		t.Fatal(res.Status)
	}
	exec("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-admin'")
	preview := func(body string) policyBatch {
		t.Helper()
		res := h.do("POST", "/api/v1/policy-batches", "usr-a", body)
		if res.Status != 201 {
			t.Fatal(res.Status, string(res.Body))
		}
		return decodeData[policyBatch](t, res)
	}
	b := preview(body)
	if len(b.Items) != 1 || b.Items[0].Version != 1 {
		t.Fatal(b)
	}
	if r := h.do("POST", "/api/v1/policy-batches/"+b.ID+"/run", "usr-a", ""); r.Status != 202 {
		t.Fatal(r.Status, string(r.Body))
	}
	payload := h.jobs.jobs[len(h.jobs.jobs)-1].Payload
	exec(`INSERT INTO jobs(id,user_id,kind,status,created_at,updated_at) VALUES('job-test','usr-a','policy_batch','running','','')`)
	exec("UPDATE groups SET allow_policy_migration=0 WHERE id='grp-admin'")
	if err := s.executePolicyBatch(ctx, payload); err == nil {
		t.Fatal("permission revoked")
	}
	exec("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-admin'")
	if state, e := s.loadBatch(ctx, "usr-a", b.ID); e != nil || state.Status != "paused" {
		t.Fatal(state.Status, e)
	}
	if r := h.do("POST", "/api/v1/policy-batches/"+b.ID+"/run", "usr-a", ""); r.Status != 202 {
		t.Fatal(r.Status, string(r.Body))
	}
	if state, e := s.loadBatch(ctx, "usr-a", b.ID); e != nil || state.Status != "queued" {
		t.Fatal(state.Status, e)
	}
	if err := s.executePolicyBatch(ctx, payload); err != nil {
		t.Fatal(err)
	}
	if err := s.executePolicyBatch(ctx, payload); err != nil {
		t.Fatal(err)
	}
	var count int
	if e := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM nodes n JOIN node_versions v ON v.node_id=n.id AND v.object_id=n.object_id JOIN objects o ON o.id=v.object_id
 WHERE n.id=? AND o.policy_id='cold' AND n.policy_id='cold'`, n.ID).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	if e := h.db.QueryRow(ctx, "SELECT COUNT(*) FROM objects WHERE policy_id='pol-local' AND ref_count=0 AND purge_after IS NOT NULL").Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	if r := h.do("GET", "/api/v1/files/"+n.ID+"/download", "usr-b", ""); string(r.Body) != "123" {
		t.Fatal(r.Status, string(r.Body))
	}
	root := t.TempDir()
	t.Setenv("MEOWPAN_IMPORT_ROOTS", root)
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "readme.txt"), []byte("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(`{"kind":"import","root_name":%q,"target_id":"pol-local","reason":"archive"}`, filepath.Base(root))
	b = preview(body)
	if len(b.Items) != 1 || b.Items[0].Name != "docs/readme.txt" {
		t.Fatal(b)
	}
	s.authSvc = auth.NewService(h.db, h.cfg)
	if e := s.executePolicyBatch(ctx, map[string]any{"actor_id": "usr-a", "batch_id": b.ID}); e != nil {
		t.Fatal(e)
	}
	if next := preview(body); next.Items[0].Status != "conflict" {
		t.Fatal(next)
	}
}

func TestPolicyBatchStaleVersion(t *testing.T) {
	h, exec := policyFixture(t)
	n := h.createMarkdown("usr-a", "root", "draft", "first")
	exec("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-user'")
	exec("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','cold')")
	path := "/api/v1/policy-batches"
	data := fmt.Sprintf(`{"kind":"move","target_id":"cold","node_ids":[%q]}`, n.ID)
	res := h.do("POST", path, "usr-a", data)
	if res.Status != 201 {
		t.Fatal(res.Status, string(res.Body))
	}
	batch := decodeData[policyBatch](t, res)
	exec("UPDATE nodes SET version=version+1 WHERE id=?", n.ID)
	if err := h.service.executePolicyBatch(t.Context(), map[string]any{"batch_id": batch.ID, "actor_id": "usr-a"}); err == nil {
		t.Fatal("stale manifest executed")
	}
	if r := h.do("GET", "/api/v1/files/"+n.ID+"/download", "usr-a", ""); string(r.Body) != "first" {
		t.Fatal(r.Status, string(r.Body))
	}
	if r := h.do("GET", path+"/"+batch.ID, "usr-b", ""); r.Status != 404 {
		t.Fatal(r.Status)
	}
	if r := h.do("POST", path, "usr-b", fmt.Sprintf(`{"kind":"move","owner_id":"usr-a","target_id":"cold","node_ids":[%q]}`, n.ID)); r.Status != 403 {
		t.Fatal(r.Status)
	}
}

func TestPolicyCopyVerificationAndHistory(t *testing.T) {
	h, exec := policyFixture(t)
	ctx := t.Context()
	cold := storage.NewLocalDriver(t.TempDir())
	for key, content := range map[string]string{"a": "abc", "b": "abd"} {
		if _, err := cold.PutObject(ctx, key, "text/plain", strings.NewReader(content), 3); err != nil {
			t.Fatal(err)
		}
	}
	if err := verifyPolicyCopy(ctx, cold, cold, "a", "b", 3); err == nil {
		t.Fatal("accepted same-length corruption")
	}
	exec("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-user'")
	exec("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-user','cold')")
	s := h.service
	s.authSvc = auth.NewService(h.db, h.cfg)
	in := StreamWrite{User: "usr-a", Parent: "root", Name: "history.txt", Policy: "pol-local", Size: 3, Source: "edit", Mime: "text/plain"}
	id, err := s.StoreStream(ctx, in, strings.NewReader("old"))
	if err != nil {
		t.Fatal(err)
	}
	n, _, ae := s.loadOwnedNode(ctx, in.User, id, false)
	if ae != nil {
		t.Fatal(ae)
	}
	in.Existing = n
	if _, err = s.StoreStream(ctx, in, strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"kind":"move","target_id":"cold","node_ids":[%q]}`, id)
	res := h.do("POST", "/api/v1/policy-batches", in.User, data)
	if res.Status != 201 {
		t.Fatal(res.Status, string(res.Body))
	}
	b := decodeData[policyBatch](t, res)
	if len(b.Items) != 2 {
		t.Fatal(b)
	}
	if err = s.executePolicyBatch(ctx, map[string]any{"actor_id": in.User, "batch_id": b.ID}); err != nil {
		t.Fatal(err)
	}
	var count int
	if e := h.db.QueryRow(ctx, `SELECT COUNT(*) FROM node_versions v JOIN objects o ON o.id=v.object_id WHERE v.node_id=? AND o.policy_id='cold' AND o.ref_count=1`, id).Scan(&count); e != nil || count != 2 {
		t.Fatal(count, e)
	}
	if r := h.do("GET", "/api/v1/files/"+id+"/download", in.User, ""); string(r.Body) != "new" {
		t.Fatal(r.Status, string(r.Body))
	}
}

func TestPolicyImportContinuation(t *testing.T) {
	h, exec := policyFixture(t)
	exec("UPDATE users SET role='admin',group_id='grp-admin' WHERE id='usr-a'")
	exec("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-admin'")
	root := t.TempDir()
	t.Setenv("MEOWPAN_IMPORT_ROOTS", root)
	for i := 0; i <= batchSize; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%03d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	next := func(after string) policyBatch {
		body := fmt.Sprintf(`{"kind":"import","root_name":%q,"target_id":"pol-local","reason":"archive","after_batch_id":%q}`, filepath.Base(root), after)
		res := h.do("POST", "/api/v1/policy-batches", "usr-a", body)
		if res.Status != 201 {
			t.Fatal(res.Status, string(res.Body))
		}
		return decodeData[policyBatch](t, res)
	}
	first := next("")
	last := next(first.ID)
	if len(first.Items) != batchSize || len(last.Items) != 1 || last.Items[0].Name != "500.txt" {
		t.Fatalf("unexpected pages %d %d", len(first.Items), len(last.Items))
	}
}

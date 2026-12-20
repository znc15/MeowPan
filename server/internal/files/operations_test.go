package files

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

func TestFileHistoryCursorAndPrivacy(t *testing.T) {
	h := newFilesHarness(t)
	const path = "/api/v1/file-operations"
	ctx := context.Background()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", path, nil)
	h.service.listFileOperations(rec, req.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: "usr-a", TokenScope: "read"})))
	if rec.Code != 403 {
		t.Fatalf("personal token: %d", rec.Code)
	}
	for _, ev := range []domain.AuditEventDTO{
		{ID: "e-1", OccurredAt: "2026-01-02T00:00:00Z", ActorID: "usr-a"},
		{ID: "e-2", OccurredAt: "2026-01-02T00:00:00Z", ActorID: "usr-a"},
		{ID: "e-3", OccurredAt: "2026-01-03T00:00:00Z", ActorID: "usr-a"},
		{ID: "e-4", OccurredAt: "2026-01-02T03:00:00Z", ActorID: "usr-b"},
		{ID: "e-5", OccurredAt: "2026-01-02T04:00:00Z", ActorID: "usr-a", ErrorCode: "FAILED"},
	} {
		ev.TargetType = "node"
		ev.TargetID = "removed"
		ev.Action = "file.rename"
		ev.Details = map[string]any{"before_name": "Test_100%", "display_name": "新名称", "other": "private detail"}
		h.db.RecordAudit(ctx, ev)
	}
	base := path + "?limit=1&action=rename&q=test_100%25&from=2026-01-02T08:00:00%2B08:00&until=2026-01-03T00:00:00Z"
	type result struct {
		Data []fileOperation `json:"data"`
		Page domain.PageMeta `json:"page"`
	}
	get := func(uri string) result {
		r := h.do("GET", uri, "usr-a", "")
		var out result
		if r.Status != 200 || r.Header.Get("Cache-Control") != "no-store" || strings.Contains(string(r.Body), "private detail") || json.Unmarshal(r.Body, &out) != nil {
			t.Fatalf("history: %d %s", r.Status, r.Body)
		}
		return out
	}
	first := get(base)
	if len(first.Data) != 1 || first.Data[0].ID != "e-2" || first.Data[0].CanUndo || first.Data[0].Available || first.Page.NextCursor == nil {
		t.Fatalf("first page: %+v", first)
	}
	h.db.RecordAudit(ctx, domain.AuditEventDTO{OccurredAt: "2026-01-02T18:00:00Z", ActorID: "usr-a", Action: "file.rename", TargetType: "node", Details: map[string]any{"display_name": "test_100%"}})
	cursor := "&cursor=" + url.QueryEscape(*first.Page.NextCursor)
	second := get(base + cursor)
	if len(second.Data) != 1 || second.Data[0].ID != "e-1" || second.Page.HasMore {
		t.Fatalf("second page: %+v", second)
	}
	if len(get(path+"?q=Test_100%25x").Data) != 0 || len(get(path+"?q=_%25").Data) != 0 {
		t.Fatal("literal search")
	}
	for _, uri := range []string{path + "?action=all", path + "?limit=0", path + "?from=abc", path + "?action=star" + cursor} {
		if r := h.do("GET", uri, "usr-a", ""); r.Status != 400 {
			t.Fatalf("filter: %d %s", r.Status, r.Body)
		}
	}
	if r := h.do("GET", base+cursor, "usr-b", ""); r.Status != 400 {
		t.Fatalf("foreign cursor: %d %s", r.Status, r.Body)
	}
}

func TestFileHistoryBatchState(t *testing.T) {
	h := newFilesHarness(t)
	a := h.createFolder("usr-a", "root", "Photo")
	b := h.createFolder("usr-a", "root", "Film")
	req := fileBatch{Operation: "rename", Preview: true, Items: []fileBatchInput{batchInput(a, "Images"), batchInput(b, "Video")}}
	if h.runBatch(req).OperationID != "" {
		t.Fatal("preview recorded")
	}
	req.Preview = false
	id := h.runBatch(req).OperationID
	if id == "" {
		t.Fatal("missing batch ID")
	}
	get := func() fileOperation {
		r := h.do("GET", "/api/v1/file-operations?q=pHoTo&action=rename", "usr-a", "")
		rows := decodeData[[]fileOperation](t, r)
		if len(rows) != 1 {
			t.Fatalf("history: %s", r.Body)
		}
		return rows[0]
	}
	first := get()
	if first.DisplayName != "Images" || first.BeforeName != "Photo" || first.OperationID != id || first.OperationCount != 2 || !first.CanUndo || !first.Available || first.ParentName != "/" {
		t.Fatalf("batch: %+v", first)
	}
	if r := h.do("PATCH", "/api/v1/files/"+b.ID, "usr-a", `{"tags":["draft"]}`); r.Status != 200 || strings.Contains(string(r.Body), "operation_id") {
		t.Fatalf("metadata: %s", r.Body)
	}
	if get().CanUndo {
		t.Fatal("hidden member has changed")
	}
	if _, err := h.db.Exec(context.Background(), "UPDATE audit_logs SET archive_id='archive' WHERE file_operation_id=? AND target_id=?", id, b.ID); err != nil {
		t.Fatal(err)
	}
	if get().CanUndo {
		t.Fatal("partial archived group")
	}
}

package files

import (
	"fmt"
	"net/http"
	"testing"
)

func TestUploadInboxBatch(t *testing.T) {
	h := newFilesHarness(t)
	ctx := t.Context()
	// Keep both outbound channels queued; no worker or network connection is needed.
	if _, err := h.db.Exec(ctx, `INSERT INTO notify_subscriptions (id,user_id,channel,destination)
        VALUES ('mail','usr-a','email','a@example.test'),('hook','usr-a','webhook','https://example.test/')`); err != nil {
		t.Fatal(err)
	}
	start := func(name string) string {
		t.Helper()
		r := h.do(http.MethodPost, "/api/v1/uploads", "usr-a", fmt.Sprintf(`{"parent_id":"root","display_name":%q,"total_size_bytes":"0"}`, name))
		if r.Status != 201 {
			t.Fatalf("start %s: %d %s", name, r.Status, r.Body)
		}
		return "/api/v1/uploads/" + decodeData[map[string]any](t, r)["upload_id"].(string) + "/complete"
	}
	complete := func(path, batch string, status int) {
		t.Helper()
		r := h.do(http.MethodPost, path, "usr-a", "", map[string]string{"X-Upload-Batch": batch})
		if r.Status != status {
			t.Fatalf("complete: %d %s", r.Status, r.Body)
		}
	}
	first := start("first.txt")
	complete(first, "two words", 400)
	complete(first, "drop_1", 201)
	complete(first, "drop_2", 200)
	complete(start("second.txt"), "drop_1", 201)
	complete(start("standalone.txt"), "", 201)
	if _, err := h.db.Exec(ctx, `UPDATE users SET preferences_json='{"notifications":{"uploadDone":false}}' WHERE id='usr-a'`); err != nil {
		t.Fatal(err)
	}
	complete(start("silent.txt"), "drop_1", 201)

	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM notify_events WHERE upload_batch_id='drop_1'":                            2,
		"SELECT COUNT(*) FROM notify_events WHERE upload_batch_id IS NULL AND detail='standalone.txt'": 1,
		"SELECT COUNT(*) FROM notify_events WHERE event_type='file.uploaded'":                          3,
		"SELECT COUNT(*) FROM notify_deliveries WHERE state='pending'":                                 6,
		"SELECT COUNT(*) FROM outbox_events WHERE event_type='file.uploaded'":                          4,
	} {
		var got int
		if err := h.db.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d: %v", query, got, want, err)
		}
	}
}

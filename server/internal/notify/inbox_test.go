package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type inboxPage struct {
	Data []event         `json:"data"`
	Page domain.PageMeta `json:"page"`
}

func (f *fixture) listPage(who session, query string) (inboxPage, string) {
	f.t.Helper()
	raw := f.call(who, "GET", query, "", 200)
	var out inboxPage
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		f.t.Fatalf("decode list %s: %v", query, err)
	}
	return out, raw
}

func (f *fixture) unreadCount(who session) int {
	f.t.Helper()
	raw := f.call(who, "GET", "/unread", "", 200)
	var out struct {
		Data struct {
			Unread int `json:"unread"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		f.t.Fatalf("decode unread: %v", err)
	}
	return out.Data.Unread
}

func (f *fixture) addFileNode(ownerID, nodeID, name string) {
	f.t.Helper()
	now := domain.NowUTC()
	f.exec(`INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,created_at,updated_at)
		VALUES(?,?,?,?,?,'file','pol-local',?,?) ON CONFLICT(id) DO NOTHING`,
		nodeID, ownerID, ownerID, name, strings.ToLower(name), now, now)
}

func (f *fixture) addUploadEvent(ownerID, nodeID, name, batchID string) int {
	f.t.Helper()
	f.addFileNode(ownerID, nodeID, name)
	now := domain.NowUTC()
	var batch any
	if batchID != "" {
		batch = batchID
	}
	f.exec(`INSERT INTO notify_events(user_id,event_key,event_type,resource_id,detail,occurred_at,upload_batch_id)
		VALUES(?,?,'file.uploaded',?,?,?,?)`,
		ownerID, "upload:"+nodeID, nodeID, name, now, batch)
	return f.seqForKey(ownerID, "upload:"+nodeID)
}

func (f *fixture) addEvent(ownerID, key, eventType, resourceID, detail string) int {
	f.t.Helper()
	f.exec(`INSERT INTO notify_events(user_id,event_key,event_type,resource_id,detail,occurred_at)
		VALUES(?,?,?,?,?,?)`,
		ownerID, key, eventType, resourceID, detail, domain.NowUTC())
	return f.seqForKey(ownerID, key)
}

func (f *fixture) seqForKey(ownerID, key string) int {
	f.t.Helper()
	var seq int
	if err := f.db.QueryRow(f.t.Context(), "SELECT seq FROM notify_events WHERE user_id=? AND event_key=?", ownerID, key).Scan(&seq); err != nil {
		f.t.Fatalf("seqForKey %s/%s: %v", ownerID, key, err)
	}
	return seq
}

func (f *fixture) readAt(seq int) *string {
	f.t.Helper()
	var read *string
	if err := f.db.QueryRow(f.t.Context(), "SELECT read_at FROM notify_events WHERE seq=?", seq).Scan(&read); err != nil {
		f.t.Fatalf("readAt %d: %v", seq, err)
	}
	return read
}

func TestInboxUploadBatchAggregationDetailAndPrivacy(t *testing.T) {
	f := setup(t)
	standalone := f.addUploadEvent("alice", "node-standalone", "solo.txt", "")
	singleBatch := f.addUploadEvent("alice", "node-single", "one.txt", "secret-single-batch")
	m1 := f.addUploadEvent("alice", "node-m1", "m1.txt", "secret-multi-batch")
	m2 := f.addUploadEvent("alice", "node-m2", "m2.txt", "secret-multi-batch")
	m3 := f.addUploadEvent("alice", "node-m3", "m3.txt", "secret-multi-batch")
	// Non-upload event whose resource_id happens to match a real node must still omit file_id.
	taskSeq := f.addEvent("alice", "job:1", "offline.succeeded", "node-standalone", "done")
	// Trashed upload must not expose file_id.
	trashed := f.addUploadEvent("alice", "node-trashed", "gone.txt", "")
	f.exec("UPDATE nodes SET deleted_at=? WHERE id='node-trashed'", domain.NowUTC())

	// Aggregated unread count: 1 standalone + 1 singleBatch + 1 multiBatch + 1 task + 1 trashed = 5.
	if got := f.unreadCount(f.alice); got != 5 {
		t.Fatalf("unread count = %d, want 5", got)
	}

	page, raw := f.listPage(f.alice, "")
	if strings.Contains(raw, "secret-single-batch") || strings.Contains(raw, "secret-multi-batch") {
		t.Fatal("upload batch key leaked in list response")
	}
	if len(page.Data) != 5 {
		t.Fatalf("got %d items, want 5", len(page.Data))
	}
	wantSeqs := []int{trashed, taskSeq, m3, singleBatch, standalone}
	for i, want := range wantSeqs {
		if page.Data[i].Seq != want {
			t.Fatalf("item[%d].Seq = %d, want %d", i, page.Data[i].Seq, want)
		}
	}
	if page.Data[0].FileID != "" || page.Data[0].UploadCount != 0 {
		t.Fatalf("trashed upload unexpected fields: %+v", page.Data[0])
	}
	if page.Data[1].FileID != "" || page.Data[1].UploadCount != 0 {
		t.Fatalf("non-upload event unexpected fields: %+v", page.Data[1])
	}
	if page.Data[2].Detail != "m3.txt" || page.Data[2].UploadCount != 3 || page.Data[2].FileID != "" {
		t.Fatalf("multi batch summary mismatch: %+v", page.Data[2])
	}
	if page.Data[3].Detail != "one.txt" || page.Data[3].UploadCount != 0 || page.Data[3].FileID != "node-single" {
		t.Fatalf("single-file batch mismatch: %+v", page.Data[3])
	}
	if page.Data[4].Detail != "solo.txt" || page.Data[4].UploadCount != 0 || page.Data[4].FileID != "node-standalone" {
		t.Fatalf("standalone upload mismatch: %+v", page.Data[4])
	}

	// Expand batch detail with paging.
	bp1, rawB1 := f.listPage(f.alice, fmt.Sprintf("?batch=%d&limit=2", m3))
	if strings.Contains(rawB1, "secret-multi-batch") || strings.Contains(rawB1, "upload_count") {
		t.Fatalf("unexpected field in batch detail: %s", rawB1)
	}
	if !bp1.Page.HasMore || bp1.Page.NextCursor == nil || len(bp1.Data) != 2 {
		t.Fatalf("batch page 1: %+v", bp1)
	}
	if bp1.Data[0].Seq != m3 || bp1.Data[0].FileID != "node-m3" || bp1.Data[0].Detail != "m3.txt" {
		t.Fatalf("batch page 1 item 0: %+v", bp1.Data[0])
	}
	if bp1.Data[1].Seq != m2 || bp1.Data[1].FileID != "node-m2" || bp1.Data[1].Detail != "m2.txt" {
		t.Fatalf("batch page 1 item 1: %+v", bp1.Data[1])
	}
	bp2, _ := f.listPage(f.alice, fmt.Sprintf("?batch=%d&limit=2&cursor=%s", m3, url.QueryEscape(*bp1.Page.NextCursor)))
	if bp2.Page.HasMore || bp2.Page.NextCursor != nil || len(bp2.Data) != 1 || bp2.Data[0].Seq != m1 || bp2.Data[0].FileID != "node-m1" {
		t.Fatalf("batch page 2: %+v", bp2)
	}

	// Non-batch / non-upload / nonexistent / foreign batch IDs return 404.
	f.call(f.alice, "GET", fmt.Sprintf("?batch=%d", standalone), "", 404)
	f.call(f.alice, "GET", fmt.Sprintf("?batch=%d", taskSeq), "", 404)
	f.call(f.alice, "GET", "?batch=999999", "", 404)
	f.call(f.bob, "GET", fmt.Sprintf("?batch=%d", m3), "", 404)

	// Resolve each unread batch against the partial index.
	var plan string
	rows, err := f.db.Query(t.Context(), `EXPLAIN QUERY PLAN `+unreadInboxQuery, "alice", "alice")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if !strings.Contains(plan, "idx_notify_upload_batch") {
		t.Fatalf("expected idx_notify_upload_batch in query plan:\n%s", plan)
	}
}

func TestInboxSnapshotStabilityAfterAppend(t *testing.T) {
	f := setup(t)
	a1 := f.addUploadEvent("alice", "f-a1", "a1.txt", "drop-append")
	loginSeq := f.addEvent("alice", "audit:1", "auth.login", "", "")
	a2 := f.addUploadEvent("alice", "f-a2", "a2.txt", "drop-append")
	taskSeq := f.addEvent("alice", "job:1", "offline.succeeded", "j1", "")

	// Snapshot page 1 before a3 arrives.
	p1, _ := f.listPage(f.alice, "?limit=2")
	if len(p1.Data) != 2 || p1.Data[0].Seq != taskSeq || p1.Data[1].Seq != a2 || p1.Data[1].UploadCount != 2 || !p1.Page.HasMore || p1.Page.NextCursor == nil {
		t.Fatalf("page 1 before append: %+v", p1)
	}

	// Append a3 to the same batch after page 1 was served.
	a3 := f.addUploadEvent("alice", "f-a3", "a3.txt", "drop-append")

	// Page 2 with old cursor must dedup before cursor so a1 does not reappear.
	p2, _ := f.listPage(f.alice, "?limit=2&cursor="+url.QueryEscape(*p1.Page.NextCursor))
	if len(p2.Data) != 1 || p2.Data[0].Seq != loginSeq || p2.Page.HasMore {
		t.Fatalf("page 2 after append shifted or duplicated batch: %+v", p2)
	}

	// Expanding old batch snapshot a2 must stop at a2 and exclude a3.
	snap1, _ := f.listPage(f.alice, fmt.Sprintf("?batch=%d&limit=1", a2))
	if len(snap1.Data) != 1 || snap1.Data[0].Seq != a2 || !snap1.Page.HasMore || snap1.Page.NextCursor == nil {
		t.Fatalf("old snapshot batch page 1: %+v", snap1)
	}
	snap2, _ := f.listPage(f.alice, fmt.Sprintf("?batch=%d&limit=1&cursor=%s", a2, url.QueryEscape(*snap1.Page.NextCursor)))
	if len(snap2.Data) != 1 || snap2.Data[0].Seq != a1 || snap2.Page.HasMore {
		t.Fatalf("old snapshot batch page 2: %+v", snap2)
	}

	// Marking old snapshot a2 read marks a1 and a2 only; a3 and interleaved loginSeq remain unread.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"id":"%d"}`, a2), 204)
	if f.readAt(a1) == nil || f.readAt(a2) == nil {
		t.Fatal("batch rows through snapshot must be read")
	}
	if f.readAt(a3) != nil || f.readAt(loginSeq) != nil || f.readAt(taskSeq) != nil {
		t.Fatal("newer batch event or unrelated event was marked read")
	}
	if got := f.unreadCount(f.alice); got != 3 {
		t.Fatalf("unread after old snapshot markRead = %d, want 3", got)
	}
	// Unread list shows the latest batch event a3 with full batch count 3.
	unreadList, _ := f.listPage(f.alice, "?unread=1")
	if len(unreadList.Data) != 3 || unreadList.Data[0].Seq != a3 || unreadList.Data[0].UploadCount != 3 || unreadList.Data[0].Read != nil {
		t.Fatalf("unread list after partial batch read: %+v", unreadList.Data)
	}

	// Marking latest a3 read drops batch from unread; appending a4 makes batch unread again.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"id":"%d"}`, a3), 204)
	if got := f.unreadCount(f.alice); got != 2 {
		t.Fatalf("unread after marking latest read = %d, want 2", got)
	}
	// Unread count only tracks the latest row of a batch even if an older row is unread.
	f.exec("UPDATE notify_events SET read_at=NULL WHERE seq=?", a1)
	if got := f.unreadCount(f.alice); got != 2 {
		t.Fatalf("unread must ignore older row when latest is read: got %d", got)
	}
	unreadOnlyUploads, _ := f.listPage(f.alice, "?category=uploads&unread=1")
	if len(unreadOnlyUploads.Data) != 0 {
		t.Fatalf("older unread row surfaced under unread=1: %+v", unreadOnlyUploads.Data)
	}

	// Appending a4 reopens the batch as unread.
	a4 := f.addUploadEvent("alice", "f-a4", "a4.txt", "drop-append")
	if got := f.unreadCount(f.alice); got != 3 {
		t.Fatalf("unread after append a4 = %d, want 3", got)
	}
	// Through at a3 leaves a4 unread.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"through":"%d"}`, a3), 204)
	if f.readAt(a4) != nil || f.unreadCount(f.alice) != 1 {
		t.Fatalf("through boundary leaked onto newer a4: unread=%d", f.unreadCount(f.alice))
	}
}

func TestInboxCategoriesUnreadAndCursorBinding(t *testing.T) {
	f := setup(t)
	u1 := f.addUploadEvent("alice", "u1", "u1.txt", "cat-batch")
	u2 := f.addUploadEvent("alice", "u2", "u2.txt", "cat-batch")
	uSolo := f.addUploadEvent("alice", "u-solo", "u-solo.txt", "")
	t1 := f.addEvent("alice", "task:1", "offline.succeeded", "j1", "")
	t2 := f.addEvent("alice", "task:2", "offline.failed", "j2", "")
	s1 := f.addEvent("alice", "share:1", "share.submitted", "sh-1", "Inbox")
	s2 := f.addEvent("alice", "share:2", "report.reviewed", "rp-1", "revoked")
	s3 := f.addEvent("alice", "share:3", "appeal.reviewed", "rp-1", "accepted")
	accountTypes := []string{
		"auth.login", "oauth.login", "auth.password_change", "auth.identity_unlink",
		"oauth.bind", "totp.verify", "totp.disable", "token.create",
	}
	accountSeqs := make([]int, 0, len(accountTypes))
	for i, typ := range accountTypes {
		accountSeqs = append(accountSeqs, f.addEvent("alice", fmt.Sprintf("sec:%d", i), typ, "", ""))
	}
	m1 := f.addEvent("alice", "mem:1", "membership.expiring", "", "2027-01-01T00:00:00Z")
	d1 := f.addEvent("alice", "del:1", "email.failed", "", "check settings")
	d2 := f.addEvent("alice", "del:2", "webhook.failed", "", "check settings")
	_ = u1

	// Every category returns its exact set in descending seq order.
	wantByCat := map[string][]int{
		"uploads":    {uSolo, u2},
		"tasks":      {t2, t1},
		"shares":     {s3, s2, s1},
		"account":    {accountSeqs[7], accountSeqs[6], accountSeqs[5], accountSeqs[4], accountSeqs[3], accountSeqs[2], accountSeqs[1], accountSeqs[0]},
		"membership": {m1},
		"delivery":   {d2, d1},
	}
	for cat, want := range wantByCat {
		got, _ := f.listPage(f.alice, "?category="+cat)
		if len(got.Data) != len(want) {
			t.Fatalf("category=%s len=%d want=%d", cat, len(got.Data), len(want))
		}
		for i, w := range want {
			if got.Data[i].Seq != w {
				t.Fatalf("category=%s [%d]=%d want=%d", cat, i, got.Data[i].Seq, w)
			}
		}
	}

	// Combine category + unread=1 and paginate.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"id":"%d"}`, s2), 204)
	sp1, _ := f.listPage(f.alice, "?category=shares&unread=1&limit=1")
	if len(sp1.Data) != 1 || sp1.Data[0].Seq != s3 || !sp1.Page.HasMore || sp1.Page.NextCursor == nil {
		t.Fatalf("shares unread page 1: %+v", sp1)
	}
	sp2, _ := f.listPage(f.alice, "?category=shares&unread=1&limit=1&cursor="+url.QueryEscape(*sp1.Page.NextCursor))
	if len(sp2.Data) != 1 || sp2.Data[0].Seq != s1 || sp2.Page.HasMore {
		t.Fatalf("shares unread page 2: %+v", sp2)
	}

	// Legacy unfiltered cursor signature remains accepted on unfiltered list.
	legacyToken := httpwrap.EncodeCursor(f.cfg.CursorSecret, "alice", "notifications:seq:desc", d2)
	afterD2, _ := f.listPage(f.alice, "?limit=2&cursor="+url.QueryEscape(legacyToken))
	if len(afterD2.Data) != 2 || afterD2.Data[0].Seq != d1 || afterD2.Data[1].Seq != m1 {
		t.Fatalf("legacy cursor failed: %+v", afterD2.Data)
	}

	// Cursor binding across filter, unread, batch, and account boundaries.
	unfilteredCursor := *afterD2.Page.NextCursor
	f.call(f.alice, "GET", "?category=delivery&cursor="+url.QueryEscape(unfilteredCursor), "", 400)
	f.call(f.alice, "GET", "?unread=1&cursor="+url.QueryEscape(unfilteredCursor), "", 400)
	f.call(f.alice, "GET", fmt.Sprintf("?batch=%d&cursor=%s", u2, url.QueryEscape(unfilteredCursor)), "", 400)
	f.call(f.bob, "GET", "?cursor="+url.QueryEscape(unfilteredCursor), "", 400)

	sharesUnreadCursor := *sp1.Page.NextCursor
	f.call(f.alice, "GET", "?cursor="+url.QueryEscape(sharesUnreadCursor), "", 400)
	f.call(f.alice, "GET", "?category=shares&cursor="+url.QueryEscape(sharesUnreadCursor), "", 400)
	f.call(f.alice, "GET", "?category=tasks&unread=1&cursor="+url.QueryEscape(sharesUnreadCursor), "", 400)
	f.call(f.alice, "GET", "?unread=1&cursor="+url.QueryEscape(sharesUnreadCursor), "", 400)
	f.call(f.bob, "GET", "?category=shares&unread=1&cursor="+url.QueryEscape(sharesUnreadCursor), "", 400)

	u3 := f.addUploadEvent("alice", "u3", "u3.txt", "cat-batch")
	bp1, _ := f.listPage(f.alice, fmt.Sprintf("?batch=%d&limit=1", u3))
	if bp1.Page.NextCursor == nil {
		t.Fatal("missing batch cursor")
	}
	batchCursor := *bp1.Page.NextCursor
	f.call(f.alice, "GET", fmt.Sprintf("?batch=%d&cursor=%s", u2, url.QueryEscape(batchCursor)), "", 400)
	f.call(f.alice, "GET", "?cursor="+url.QueryEscape(batchCursor), "", 400)
	f.call(f.alice, "GET", "?category=uploads&cursor="+url.QueryEscape(batchCursor), "", 400)
	f.call(f.bob, "GET", fmt.Sprintf("?batch=%d&cursor=%s", u3, url.QueryEscape(batchCursor)), "", 400)

	// Legacy empty limit defaults to 50 and Atoi-compatible leading zero works.
	if p, _ := f.listPage(f.alice, "?limit="); len(p.Data) == 0 {
		t.Fatal("empty limit must keep default")
	}
	if p, _ := f.listPage(f.alice, "?limit=01"); len(p.Data) != 1 {
		t.Fatalf("limit=01 got %d items", len(p.Data))
	}

	// Invalid query parameters are rejected with 400.
	badQueries := []string{
		"?category=",
		"?category=all",
		"?category=invalid",
		"?unread=",
		"?unread=0",
		"?unread=2",
		"?unread=true",
		"?batch=",
		"?batch=0",
		"?batch=-1",
		"?batch=01",
		"?batch=abc",
		fmt.Sprintf("?batch=%d&category=uploads", u3),
		fmt.Sprintf("?batch=%d&unread=1", u3),
		fmt.Sprintf("?batch=%d&category=", u3),
		fmt.Sprintf("?batch=%d&unread=", u3),
		"?limit=0",
		"?limit=-1",
		"?limit=101",
		"?limit=abc",
		"?cursor=bad",
	}
	for _, q := range badQueries {
		f.call(f.alice, "GET", q, "", 400)
	}
}

func TestInboxReadModesAtomicityCrossAccountAndCategory(t *testing.T) {
	f := setup(t)
	// Both accounts happen to share the same upload_batch_id value.
	ab1 := f.addUploadEvent("alice", "a-b1", "ab1.txt", "shared-batch-name")
	ab2 := f.addUploadEvent("alice", "a-b2", "ab2.txt", "shared-batch-name")
	aTask := f.addEvent("alice", "a-task", "offline.failed", "job-a", "")
	ab3 := f.addUploadEvent("alice", "a-b3", "ab3.txt", "shared-batch-name")
	aAccount := f.addEvent("alice", "a-acc", "auth.login", "", "")
	aSolo := f.addUploadEvent("alice", "a-solo", "asolo.txt", "")

	bb1 := f.addUploadEvent("bob", "b-b1", "bb1.txt", "shared-batch-name")
	bb2 := f.addUploadEvent("bob", "b-b2", "bb2.txt", "shared-batch-name")

	// Cross-account read attempts fail with 404 and modify nothing.
	f.call(f.bob, "PUT", "/read", fmt.Sprintf(`{"id":"%d"}`, ab2), 404)
	f.call(f.bob, "PUT", "/read", fmt.Sprintf(`{"ids":["%d"]}`, ab2), 404)
	f.call(f.bob, "PUT", "/read", fmt.Sprintf(`{"through":"%d"}`, ab2), 404)
	f.call(f.bob, "PUT", "/read", fmt.Sprintf(`{"through":"%d","category":"uploads"}`, ab2), 404)

	// Mixed ids containing a foreign or nonexistent id fail atomically without marking valid items.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"ids":["%d","%d"]}`, aTask, bb1), 404)
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"ids":["%d","999999"]}`, ab2), 404)
	if f.readAt(aTask) != nil || f.readAt(ab1) != nil || f.readAt(ab2) != nil || f.readAt(bb1) != nil || f.readAt(bb2) != nil {
		t.Fatal("failed mixed ids read partially mutated rows")
	}

	// Mixed ids with ordinary + upload batch marks both atomically, respects batch cutoff ab2, and never touches bob.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"ids":["%d","%d"]}`, aTask, ab2), 204)
	if f.readAt(aTask) == nil || f.readAt(ab1) == nil || f.readAt(ab2) == nil {
		t.Fatal("valid mixed ids read did not mark target rows")
	}
	if f.readAt(ab3) != nil || f.readAt(aAccount) != nil || f.readAt(aSolo) != nil {
		t.Fatal("mixed ids read marked newer or unselected rows")
	}
	if f.readAt(bb1) != nil || f.readAt(bb2) != nil {
		t.Fatal("alice batch read leaked to bob with same upload_batch_id")
	}

	// Retries (including duplicate IDs in payload) are idempotent and preserve original read_at.
	const fixedTS = "2026-01-01T00:00:00Z"
	f.exec("UPDATE notify_events SET read_at=? WHERE seq IN (?,?)", fixedTS, aTask, ab2)
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"ids":["%d","%d","%d"]}`, aTask, ab2, aTask), 204)
	if got := f.readAt(aTask); got == nil || *got != fixedTS {
		t.Fatalf("retry overwrote read_at on aTask: %v", got)
	}
	if got := f.readAt(ab2); got == nil || *got != fixedTS {
		t.Fatalf("retry overwrote read_at on ab2: %v", got)
	}
	if f.readAt(ab3) != nil {
		t.Fatal("retry marked newer batch event ab3")
	}

	// Category-scoped through marks only matching category <= boundary and keeps newer & other categories unread.
	aUploadNewer := f.addUploadEvent("alice", "a-newer", "newer.txt", "")
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"through":"%d","category":"uploads"}`, aSolo), 204)
	if f.readAt(ab3) == nil || f.readAt(aSolo) == nil {
		t.Fatal("category through did not mark uploads <= boundary")
	}
	if f.readAt(aAccount) != nil || f.readAt(aUploadNewer) != nil {
		t.Fatal("category through marked another category or newer upload")
	}
	// Retry category through after all matching rows <= boundary are already read remains 204 (boundary semantics).
	f.exec("UPDATE notify_events SET read_at=? WHERE seq=?", fixedTS, aSolo)
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"through":"%d","category":"uploads"}`, aSolo), 204)
	if got := f.readAt(aSolo); got == nil || *got != fixedTS {
		t.Fatalf("category through retry overwrote read_at: %v", got)
	}
	// Boundary from another category still preserves boundary ownership check and retries idempotently.
	f.call(f.alice, "PUT", "/read", fmt.Sprintf(`{"through":"%d","category":"uploads"}`, aAccount), 204)
	if f.readAt(aAccount) != nil || f.readAt(aUploadNewer) != nil {
		t.Fatal("category through with non-category boundary marked wrong rows")
	}
	f.call(f.alice, "PUT", "/read", `{"through":"999999","category":"uploads"}`, 404)

	// Invalid read payloads are rejected with 400.
	badBodies := []string{
		`{}`,
		`{"ids":[]}`,
		`{"id":"0"}`,
		`{"id":"01"}`,
		`{"through":"0"}`,
		`{"ids":["1","abc"]}`,
		`{"ids":["1","0"]}`,
		fmt.Sprintf(`{"id":"%d","ids":["%d"]}`, aAccount, aAccount),
		fmt.Sprintf(`{"id":"%d","through":"%d"}`, aAccount, aAccount),
		fmt.Sprintf(`{"ids":["%d"],"through":"%d"}`, aAccount, aAccount),
		fmt.Sprintf(`{"id":"%d","category":"uploads"}`, aAccount),
		fmt.Sprintf(`{"ids":["%d"],"category":"uploads"}`, aAccount),
		fmt.Sprintf(`{"through":"%d","category":"invalid"}`, aAccount),
	}
	for _, body := range badBodies {
		f.call(f.alice, "PUT", "/read", body, 400)
	}

	// Exact 100-item ids limit (covering 100 upload batches with multiple files each) succeeds; 101 items fails with 400.
	hundred := make([]string, 0, 100)
	firstOfBatch := make([]int, 0, 100)
	afterBatch := make([]int, 0, 100)
	for i := range 100 {
		batch := fmt.Sprintf("bulk-batch-%d", i)
		firstOfBatch = append(firstOfBatch, f.addUploadEvent("alice", fmt.Sprintf("b%d-1", i), fmt.Sprintf("b%d-1.txt", i), batch))
		second := f.addUploadEvent("alice", fmt.Sprintf("b%d-2", i), fmt.Sprintf("b%d-2.txt", i), batch)
		afterBatch = append(afterBatch, f.addUploadEvent("alice", fmt.Sprintf("b%d-3", i), fmt.Sprintf("b%d-3.txt", i), batch))
		hundred = append(hundred, strconv.Itoa(second))
	}
	tooMany := append(append([]string{}, hundred...), strconv.Itoa(aAccount))
	raw101, _ := json.Marshal(map[string]any{"ids": tooMany})
	f.call(f.alice, "PUT", "/read", string(raw101), 400)
	if f.readAt(aAccount) != nil || f.readAt(firstOfBatch[0]) != nil {
		t.Fatal("101-item ids rejection mutated rows")
	}
	raw100, _ := json.Marshal(map[string]any{"ids": hundred})
	f.call(f.alice, "PUT", "/read", string(raw100), 204)
	for i, s := range hundred {
		seq, _ := strconv.Atoi(s)
		if f.readAt(firstOfBatch[i]) == nil || f.readAt(seq) == nil {
			t.Fatalf("100-batch bulk read missed batch %d", i)
		}
		if f.readAt(afterBatch[i]) != nil {
			t.Fatalf("100-batch bulk read marked newer event in batch %d", i)
		}
	}
}

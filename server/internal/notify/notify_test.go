package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type session struct {
	cookie *http.Cookie
	csrf   string
}

type fixture struct {
	*Service
	t          *testing.T
	mux        *http.ServeMux
	alice, bob session
}

func setup(t *testing.T) *fixture {
	t.Helper()
	database, e := db.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { database.Close() })
	cfg := &config.Config{DataDir: t.TempDir(), MasterKeys: map[string][]byte{"test": bytes.Repeat([]byte{7}, 32)}, ActiveKeyVer: "test", CursorSecret: []byte("test-cursor")}
	ctx := t.Context()
	if e = database.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	if e = database.SeedDefaults(ctx, cfg); e != nil {
		t.Fatal(e)
	}
	a := auth.NewService(database, cfg)
	f := &fixture{Service: NewService(database, cfg, a), t: t, mux: http.NewServeMux()}
	f.RegisterRoutes(f.mux)
	a.RegisterRoutes(f.mux)
	for _, pair := range []struct {
		id      string
		session *session
	}{{"alice", &f.alice}, {"bob", &f.bob}} {
		now := domain.NowUTC()
		f.exec("INSERT INTO users(id,email,name,group_id,created_at,updated_at) VALUES(?,?,?,'grp-user',?,?)", pair.id, pair.id+"@example.test", pair.id, now, now)
		rec := httptest.NewRecorder()
		_, csrf, e := a.CreateSessionForUser(ctx, rec, httptest.NewRequest("POST", "/", nil), pair.id, false)
		if e != nil {
			t.Fatal(e)
		}
		*pair.session = session{rec.Result().Cookies()[0], csrf}
	}
	return f
}

func (f *fixture) exec(stmt string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(f.t.Context(), stmt, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) call(who session, method, path, body string, want int) string {
	f.t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/v1/notifications"+path, strings.NewReader(body))
	if who.cookie != nil {
		r.AddCookie(who.cookie)
	}
	r.Header.Set("X-CSRF-Token", who.csrf)
	f.mux.ServeHTTP(rec, r)
	if rec.Code != want {
		f.t.Fatalf("%s %s expected %d, got %d", method, path, want, rec.Code)
	}
	return rec.Body.String()
}

func (f *fixture) upload(id string) {
	f.t.Helper()
	now := domain.NowUTC()
	f.exec(`INSERT INTO nodes(id,space_id,owner_id,display_name,normalized_name,kind,policy_id,created_at,updated_at)
 VALUES(?,'alice','alice',?,?,'file','pol-local',?,?) ON CONFLICT(id) DO NOTHING`, id, id+".txt", id, now, now)
	f.exec(`INSERT INTO outbox_events(id,event_type,aggregate_id,payload_json,created_at)
 VALUES(?,'file.uploaded',?,'{"owner_id":"bob","token":"sensitive"}',?)`, uuid.NewString(), id, now)
}

func (f *fixture) assertCount(table string, n int) {
	f.t.Helper()
	var count int
	if err := f.db.QueryRow(f.t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != n {
		f.t.Fatalf("%s count: %d, want %d (%v)", table, count, n, err)
	}
}

func (f *fixture) dispatchOne() {
	f.t.Helper()
	ok, e := f.dispatch(f.t.Context())
	if !ok || e != nil {
		f.t.Fatalf("dispatch: %v, %v", ok, e)
	}
}

func TestInboxAnnouncementsAndReportLinks(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO announcements(id,title,content,status,group_ids_json,popup,created_at,updated_at) VALUES
	('notice','维护','仅成员可见','published','["grp-user"]',1,'2026-01-01','2026-01-01'),
	('private','内部','admin-only','published','["grp-admin"]',1,'2026-01-01','2026-01-01')`)
	f.exec(`INSERT INTO notify_events(user_id,event_key,event_type,resource_id,detail,occurred_at)
		VALUES('alice','a','report.reviewed','report-1','revoked',?),
		('alice','b','appeal.reviewed','report-1','accepted',?),
		('bob','c','file.uploaded','private-id','example.txt',?)`, domain.NowUTC(), domain.NowUTC(), domain.NowUTC())
	if s := f.call(f.alice, "GET", "/unread", "", 200); strings.Contains(s, "announcements") || !strings.Contains(s, `"unread":2`) {
		t.Fatal("unread count must remain inbox-only")
	}
	var response struct {
		Data struct {
			Unread        int
			Announcements db.AnnouncementSummaryDTO
			ServerTime    string `json:"server_time"`
		}
	}
	raw := f.call(f.alice, "GET", "/unread?announcements=1", "", 200)
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		t.Fatal(err)
	}
	v := response.Data
	if v.Unread != 2 || v.Announcements.Unread != 1 || v.Announcements.Popup == nil || v.Announcements.Popup.ID != "notice" || v.ServerTime == "" || strings.Contains(raw, "admin-only") {
		t.Fatal("announcement scope or count")
	}
	raw = f.call(f.alice, "GET", "", "", 200)
	if strings.Count(raw, `"report_id":"report-1"`) != 2 || !strings.Contains(raw, "申诉处理结果") || !strings.Contains(raw, "分享处理结果") {
		t.Fatal("missing decision links")
	}
	raw = f.call(f.bob, "GET", "", "", 200)
	if strings.Contains(raw, "report_id") || strings.Contains(raw, "private-id") {
		t.Fatal("unexpected notification resource")
	}
	f.call(f.alice, "PUT", "/read", `{"through":"2"}`, 204)
	raw = f.call(f.alice, "GET", "/unread?announcements=1", "", 200)
	if err := json.Unmarshal([]byte(raw), &response); err != nil || response.Data.Unread != 0 || response.Data.Announcements.Unread != 1 {
		t.Fatal("marking inbox read must not mark announcements")
	}
}

func TestInboxAuthorizationAndStableReadBoundary(t *testing.T) {
	f := setup(t)
	f.call(session{}, "GET", "", "", 401)
	f.call(session{cookie: f.alice.cookie}, "PUT", "/read", `{"id":"1"}`, 403)
	f.upload("first")
	f.upload("first")
	f.exec("UPDATE outbox_events SET published_at=?", domain.NowUTC())
	if e := db.InsertAudit(t.Context(), f.db, domain.AuditEventDTO{Action: "auth.password_change", ActorID: "alice", TargetID: "sensitive", Details: map[string]any{"session": "sensitive"}}); e != nil {
		t.Fatal(e)
	}
	f.assertCount("notify_events", 2)
	f.assertCount("notify_deliveries", 0)
	f.call(f.alice, "GET", "?limit=101", "", 400)
	first := f.call(f.alice, "GET", "?limit=1", "", 200)
	if strings.Contains(first, "sensitive") {
		t.Fatal("private audit field in inbox")
	}
	var page struct {
		Data []event
		Page domain.PageMeta
	}
	if e := json.Unmarshal([]byte(first), &page); e != nil || len(page.Data) != 1 || !page.Page.HasMore || page.Data[0].Type != "auth.password_change" {
		t.Fatalf("first page %v", e)
	}
	path := "?cursor=" + *page.Page.NextCursor
	f.call(f.bob, "GET", path, "", 400)
	id := strconv.Itoa(page.Data[0].Seq)
	f.call(f.bob, "PUT", "/read", `{"id":"`+id+`"}`, 404)
	f.call(f.bob, "PUT", "/read", `{"through":"`+id+`"}`, 404)
	if !strings.Contains(f.call(f.bob, "GET", "", "", 200), `"data":[]`) {
		t.Fatal("foreign inbox")
	}
	f.upload("next")
	if e := json.Unmarshal([]byte(f.call(f.alice, "GET", path, "", 200)), &page); e != nil || len(page.Data) != 1 || page.Data[0].Detail != "first.txt" {
		t.Fatal("cursor shifted")
	}
	for range 2 {
		f.call(f.alice, "PUT", "/read", `{"id":"`+id+`"}`, 204)
	}
	f.call(f.alice, "PUT", "/read", `{"through":"`+id+`"}`, 204)
	if !strings.Contains(f.call(f.alice, "GET", "/unread", "", 200), `"unread":1`) {
		t.Fatal("new arrival was marked read")
	}
	f.exec("UPDATE users SET status='disabled' WHERE id='alice'")
	f.call(f.alice, "GET", "", "", 401)
}

func TestTopicsMembershipAndTerminalTask(t *testing.T) {
	f := setup(t)
	f.exec(`UPDATE users SET preferences_json='{"notifications":{"uploadDone":false,"securityLogin":false}}' WHERE id='alice'`)
	f.upload("muted")
	if e := db.InsertAudit(t.Context(), f.db, domain.AuditEventDTO{ActorID: "alice", Action: "token.create"}); e != nil {
		t.Fatal(e)
	}
	f.assertCount("notify_events", 0)
	now := time.Now().UTC()
	f.exec(`INSERT INTO jobs(id,user_id,kind,status,created_at,updated_at) VALUES('job','alice','offline_download','running',?,?)`, domain.NowUTC(), domain.NowUTC())
	f.exec("UPDATE jobs SET status='failed'")
	f.exec("UPDATE jobs SET status='failed'")
	f.exec("UPDATE jobs SET status='running',attempt=attempt+1")
	f.exec("UPDATE jobs SET status='succeeded'")
	f.exec(`INSERT INTO user_memberships(user_id,plan_id,status,starts_at,expires_at,base_group_id,base_quota_bytes)
 VALUES('alice','plan-pro','active',?,?,'grp-user',0)`, domain.NowUTC(), now.AddDate(0, 0, 16).Format(time.RFC3339Nano))
	for i := range 3 {
		if e := f.remind(t.Context(), now.AddDate(0, 0, i)); e != nil {
			t.Fatal(e)
		}
		f.assertCount("notify_events", min(2+i, 3))
	}
}

func (f *fixture) addHook() string {
	f.t.Helper()
	result := f.call(f.alice, "POST", "/webhook", `{"url":"https://hooks.example.test/tasks?key=sensitive"}`, 201)
	var data struct{ Data struct{ Secret string } }
	if err := json.Unmarshal([]byte(result), &data); err != nil || data.Data.Secret == "" {
		f.t.Fatal("missing key")
	}
	return data.Data.Secret
}

func (f *fixture) receiver(h http.HandlerFunc) {
	srv := httptest.NewTLSServer(h)
	f.t.Cleanup(srv.Close)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	tr.TLSClientConfig.ServerName = "example.com"
	f.client.Transport = tr
}

func TestWebhookSignatureRotationRetryAndDedup(t *testing.T) {
	f := setup(t)
	for _, bad := range []string{"http://hooks.example.test", "https://user@hooks.example.test", "https://127.0.0.1", "https://[::ffff:10.0.0.1]", "https://169.254.169.254/latest"} {
		f.call(f.alice, "POST", "/webhook", fmt.Sprintf(`{"url":%q}`, bad), 400)
	}
	key := f.addHook()
	f.call(f.alice, "POST", "/webhook", `{"url":"https://hooks.example.test/other"}`, 409)
	view := f.call(f.alice, "GET", "/subscriptions", "", 200)
	if strings.Contains(view, key) || strings.Contains(view, "sensitive") {
		t.Fatal("secret or endpoint disclosed")
	}
	f.call(f.bob, "POST", "/webhook/rotate", "", 404)
	var storedURL, storedKey string
	if err := f.db.QueryRow(t.Context(), "SELECT url_enc,secret_enc FROM notify_subscriptions").Scan(&storedURL, &storedKey); err != nil || strings.Contains(storedURL, "sensitive") || storedKey == key {
		t.Fatal("unsealed credentials")
	}
	f.upload("node")
	f.upload("node")
	f.assertCount("notify_deliveries", 1)
	var hits atomic.Int32
	var firstID, activeKey atomic.Value
	activeKey.Store(key)
	f.receiver(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ts := r.Header.Get("X-MeowPan-Timestamp")
		seconds, e := strconv.ParseInt(ts, 10, 64)
		mac := hmac.New(sha256.New, []byte(activeKey.Load().(string)))
		mac.Write([]byte(ts + "."))
		mac.Write(raw)
		sig, err := hex.DecodeString(strings.TrimPrefix(r.Header.Get("X-MeowPan-Signature"), "v1="))
		var event webhookEvent
		if e != nil || err != nil || !hmac.Equal(mac.Sum(nil), sig) || time.Since(time.Unix(seconds, 0)).Abs() > 5*time.Minute ||
			json.Unmarshal(raw, &event) != nil || event.ID == "" || event.ID != r.Header.Get("Idempotency-Key") || event.Resource != "node" || event.Type != "file.uploaded" || bytes.Contains(raw, []byte("sensitive")) || bytes.Contains(raw, []byte(".txt")) {
			t.Error("invalid signed event")
		}
		if hits.Add(1) == 1 {
			firstID.Store(event.ID)
			w.WriteHeader(503)
			return
		}
		if firstID.Load() != event.ID {
			t.Error("delivery id changed on retry")
		}
		w.WriteHeader(204)
	})
	f.dispatchOne()
	f.assertCount("notify_deliveries WHERE state='pending' AND attempts=1 AND last_error='http_503'", 1)
	if ok, e := f.dispatch(t.Context()); ok || e != nil {
		t.Fatal("retried early")
	}
	var rotated struct{ Data struct{ Secret string } }
	if json.Unmarshal([]byte(f.call(f.alice, "POST", "/webhook/rotate", "", 200)), &rotated) != nil || rotated.Data.Secret == "" || rotated.Data.Secret == key {
		t.Fatal("rotation failed")
	}
	activeKey.Store(rotated.Data.Secret)
	f.exec("UPDATE notify_deliveries SET due_at=0")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, e := f.dispatch(t.Context()); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if hits.Load() != 2 {
		t.Fatalf("got %d attempts", hits.Load())
	}
	f.assertCount("notify_deliveries WHERE state='sent' AND attempts=2", 1)
}

func TestFailureQueueAndUnsubscribe(t *testing.T) {
	f := setup(t)
	f.addHook()
	var hits atomic.Int32
	f.receiver(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); w.WriteHeader(500) })
	f.upload("node")
	for range 5 {
		f.exec("UPDATE notify_deliveries SET due_at=0")
		f.dispatchOne()
	}
	f.assertCount("notify_deliveries WHERE state='failed'", 1)
	f.assertCount("audit_logs WHERE action='notify.delivery_failed'", 1)
	f.assertCount("notify_events WHERE event_type='webhook.failed'", 1)
	f.upload("optout")
	f.exec(`UPDATE users SET preferences_json='{"notifications":{"uploadDone":false}}' WHERE id='alice'`)
	f.dispatchOne()
	f.assertCount("notify_deliveries WHERE state='skipped'", 1)
	f.exec(`UPDATE users SET preferences_json='{}' WHERE id='alice'`)
	f.upload("disabled")
	f.exec("UPDATE users SET status='disabled' WHERE id='alice'")
	f.dispatchOne()
	f.exec("UPDATE users SET status='active' WHERE id='alice'")
	f.upload("removed")
	f.call(f.alice, "DELETE", "/webhook", "", 204)
	f.addHook()
	if hits.Load() != 5 {
		t.Fatal("delivery after opt-out")
	}
	f.assertCount("notify_deliveries", 0)
}

func TestWorkerReclaimsLeaseAndDisablesGoneEndpoint(t *testing.T) {
	f := setup(t)
	f.addHook()
	f.upload("abandoned")
	lease, err := f.claim(t.Context())
	if err != nil || lease == nil {
		t.Fatalf("claim: %v", err)
	}
	if other, err := f.claim(t.Context()); err != nil || other != nil {
		t.Fatalf("duplicate lease: %v", err)
	}
	f.exec("UPDATE notify_deliveries SET due_at=0")
	f.receiver(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != lease.id() {
			t.Error("reclaimed event changed identity")
		}
		w.WriteHeader(http.StatusGone)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("worker did not stop")
		}
	}()
	for {
		var stopped bool
		if err := f.db.QueryRow(ctx, "SELECT NOT EXISTS(SELECT 1 FROM notify_subscriptions)").Scan(&stopped); err != nil {
			t.Fatal(err)
		}
		if stopped {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("endpoint still enabled")
		case <-time.After(20 * time.Millisecond):
		}
	}
	f.upload("after-removal")
	f.assertCount("notify_deliveries", 0)
	f.assertCount("notify_events WHERE event_type='webhook.failed'", 1)
}

func TestWriteTokenCannotManageSubscriptions(t *testing.T) {
	f := setup(t)
	req := httptest.NewRequest("POST", "/api/v1/auth/tokens", strings.NewReader(`{"name":"local test","scope":"write"}`))
	req.AddCookie(f.alice.cookie)
	req.Header.Set("X-CSRF-Token", f.alice.csrf)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	var issued struct{ Data struct{ Token string } }
	if json.Unmarshal(rec.Body.Bytes(), &issued) != nil || issued.Data.Token == "" {
		t.Fatal("test token unavailable")
	}
	for _, method := range []string{"GET", "DELETE"} {
		path := "/api/v1/notifications/webhook"
		if method == "GET" {
			path = "/api/v1/notifications/subscriptions"
		}
		req = httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+issued.Data.Token)
		rec = httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("bearer %s: %d", method, rec.Code)
		}
	}
}

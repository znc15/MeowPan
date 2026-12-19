package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/domain"
)

const reportsPath = "/api/v1/reports"

func TestReportAppealLifecycle(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	e.exec(`INSERT INTO notify_subscriptions(id,user_id,channel,destination) VALUES
        ('mail','owner','email','owner@test.local'),('hook','owner','webhook','test')`)
	report := e.do("POST", "/api/v1/public/reports", []byte(`{"target":"share","share_id":"share","reason":"privacy","description":"reporter-secret"}`), "", "")
	var receipt map[string]string
	decodeData(t, report, &receipt)
	id := receipt["id"]
	path := "reports/" + id
	appeal := reportsPath + "/" + id + "/appeal"
	e.call("PATCH", path, `{"status":"revoked","resolution":"internal-note","owner_message":"请检查授权范围"}`, 200, nil)
	submit := []byte(`{"reason":" 已获得许可 "}`)
	if res := e.do("POST", appeal, submit, "usr-admin", "admin"); res.Code != 404 {
		t.Fatal("non-owner could appeal", res.Code)
	}
	if res := e.do("POST", appeal, []byte(`{"reason":" "}`), "owner", "user"); res.Code != 400 {
		t.Fatal("blank reason accepted")
	}
	// Two clients submitting or reviewing the same report must not duplicate the audit or inbox event.
	race := func(want int, call func() int) {
		t.Helper()
		results := make(chan int, 2)
		for range 2 {
			go func() { results <- call() }()
		}
		a, b := <-results, <-results
		if !(a == want && b == 409 || b == want && a == 409) {
			t.Fatalf("expected %d and 409, got %d and %d", want, a, b)
		}
	}
	race(201, func() int { return e.do("POST", appeal, submit, "owner", "user").Code })
	var queue page[abuseReport]
	e.call("GET", "reports?appeal_status=pending&status=revoked&q=Owner", "", 200, &queue)
	if queue.Total != 1 || queue.Items[0].Appeal == nil || queue.Items[0].Appeal.Reason != "已获得许可" || queue.Items[0].Resolution != "internal-note" {
		t.Fatalf("appeal queue: %+v", queue)
	}
	e.call("PATCH", path+"/appeal", `{"status":"accepted","result":" "}`, 400, nil)
	e.call("PATCH", path+"/appeal", `{"status":"resolved","result":"wrong status"}`, 400, nil)
	review := []byte(`{"status":"accepted","result":"授权已核实"}`)
	adminPath := "/api/v1/admin/" + path + "/appeal"
	if res := e.do("PATCH", adminPath, review, "owner", "user"); res.Code != 403 {
		t.Fatal("non-admin could review", res.Code)
	}
	race(200, func() int { return e.do("PATCH", adminPath, review, "usr-admin", "admin").Code })
	e.call("PATCH", path+"/appeal", `{"status":"rejected","result":"changed"}`, 409, nil)
	if res := e.do("POST", appeal, submit, "owner", "user"); res.Code != 409 {
		t.Fatal("second appeal after review", res.Code)
	}
	e.call("GET", "reports?appeal_status=pending", "", 200, &queue)
	if queue.Total != 0 {
		t.Fatal("reviewed appeal still pending")
	}
	e.call("GET", "reports?appeal_status=accepted", "", 200, &queue)
	if queue.Total != 1 || queue.Items[0].Appeal.Reviewer != "usr-admin" || queue.Items[0].Status != "revoked" || queue.Items[0].Resolution != "internal-note" {
		t.Fatalf("review history: %+v", queue)
	}
	own := e.do("GET", reportsPath+"?id="+id, nil, "owner", "user")
	for _, forbidden := range []string{"reporter-secret", "privacy", "internal-note", "reviewer_id", "usr-admin", "share_id", "private-session", "private-extract", "resolution", "description"} {
		if strings.Contains(own.Body.String(), forbidden) {
			t.Fatalf("owner response contains %q", forbidden)
		}
	}
	var p page[ownerReport]
	decodeData(t, own, &p)
	if p.Total != 1 || p.Items[0].OwnerMessage != "请检查授权范围" || p.Items[0].File != "banner.png" || p.Items[0].Status != "revoked" {
		t.Fatalf("owner view: %+v", p)
	}
	if a := p.Items[0].Appeal; a == nil || a.Status != "accepted" || a.Result != "授权已核实" || a.Reviewed == nil || a.Reason != "已获得许可" {
		t.Fatalf("owner appeal: %+v", a)
	}
	var public map[string]any
	decodeData(t, e.do("GET", "/api/v1/public/"+path, nil, "", ""), &public)
	if len(public) != 3 || public["status"] != "revoked" || public["created_at"] == nil || public["reviewed_at"] != *p.Items[0].Reviewed {
		t.Fatal("public receipt changed", public)
	}
	e.checkInt(1, "SELECT COUNT(*) FROM shares WHERE id='share' AND revoked_at IS NOT NULL")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE target_id=? AND action='appeal.submitted' AND actor_id='owner'", id)
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE target_id=? AND action='admin.appeal.accepted' AND actor_id='usr-admin'", id)
	e.checkInt(2, `SELECT COUNT(*) FROM notify_events WHERE user_id='owner' AND resource_id=? AND
        ((event_type='report.reviewed' AND detail='revoked') OR (event_type='appeal.reviewed' AND detail='accepted'))`, id)
	e.checkInt(0, "SELECT COUNT(*) FROM notify_deliveries")
	e.exec(`INSERT INTO notify_events(user_id,event_key,event_type,occurred_at) VALUES('owner','upload','file.uploaded',?)`, domain.NowUTC())
	e.checkInt(2, "SELECT COUNT(*) FROM notify_deliveries")
}

func TestOwnerReportPagingAndEligibility(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	now := domain.NowUTC()
	e.exec(`INSERT INTO abuse_reports(id,share_id,owner_id,target,reason,description,status,created_at,reviewed_at,resolution) VALUES
        ('a','deleted','owner','user','other','private','resolved',?,?,'old note'),
        ('b','share','owner','share','other','private','resolved',?,?,'old note'),
        ('c','share','owner','share','spam','private','pending',?,NULL,''),
        ('d','share','owner','share','spam','private','pending',?,NULL,''),
        ('e','other','usr-admin','share','spam','private','revoked',?,?,'other note')`, now, now, now, now, now, now, now, now)
	e.call("PATCH", "reports/d", `{"status":"dismissed","resolution":"not applicable"}`, 200, nil)
	var p page[ownerReport]
	decodeData(t, e.do("GET", reportsPath+"?page=2&limit=1&owner_id=usr-admin", nil, "owner", "user"), &p)
	if p.Total != 2 || p.TotalPages != 2 || len(p.Items) != 1 || p.Items[0].ID != "a" || p.Items[0].OwnerMessage != "" || p.Items[0].File != "" || p.Items[0].Appeal != nil {
		t.Fatalf("history: %+v", p)
	}
	decodeData(t, e.do("GET", reportsPath+"?id=e", nil, "owner", "user"), &p)
	if p.Total != 0 || len(p.Items) != 0 {
		t.Fatal("foreign case returned")
	}
	for _, id := range []string{"c", "d", "e", "missing", "a"} {
		res := e.do("POST", reportsPath+"/"+id+"/appeal", []byte(`{"reason":"复核"}`), "owner", "user")
		if id == "a" && res.Code != 201 || id != "a" && res.Code != 404 {
			t.Fatal(id, res.Code)
		}
	}
	e.call("PATCH", "reports/a/appeal", `{"status":"rejected","result":"授权已过期"}`, 200, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM notify_events WHERE user_id='owner'")
	e.checkInt(1, "SELECT COUNT(*) FROM notify_events WHERE resource_id='a' AND detail='rejected'")
	e.checkInt(1, "SELECT COUNT(*) FROM audit_logs WHERE action='admin.appeal.rejected'")
	e.call("PATCH", "reports/c", `{"status":"resolved","resolution":"private","owner_message":"`+strings.Repeat("字", 1001)+`"}`, 400, nil)
	e.call("PATCH", "reports/c", `{"status":"resolved","resolution":"private"}`, 200, nil)
	e.checkInt(1, "SELECT COUNT(*) FROM notify_events WHERE user_id='owner' AND resource_id='c' AND event_type='report.reviewed' AND detail='resolved'")
	decodeData(t, e.do("GET", reportsPath+"?id=c", nil, "owner", "user"), &p)
	if p.Total != 1 || p.Items[0].OwnerMessage != "" {
		t.Fatal("internal note used as owner message")
	}
}

func TestAppealDelegatedShareHidesSourceName(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	now := domain.NowUTC()
	e.exec(`INSERT INTO shares(id,owner_id,node_id,source_share_id,token_hash,token_prefix,created_at,updated_at)
        VALUES('delegated','usr-admin','file','share','hash2','prefix2',?,?)`, now, now)
	e.exec(`INSERT INTO abuse_reports(id,share_id,owner_id,target,reason,description,status,created_at,reviewed_at)
        VALUES('delegated-case','delegated','usr-admin','share','other','evidence','resolved',?,?)`, now, now)
	e.exec(`UPDATE shares SET revoked_at=? WHERE id='share'`, now)
	e.exec(`UPDATE nodes SET display_name='renamed-after-revocation' WHERE id='file'`)
	var p page[ownerReport]
	decodeData(t, e.do("GET", reportsPath, nil, "usr-admin", "admin"), &p)
	if len(p.Items) != 1 || p.Items[0].ID != "delegated-case" || p.Items[0].File != "" {
		t.Fatalf("delegated share: %+v", p)
	}
}

func TestAppealSessionsAndCSRF(t *testing.T) {
	e := newAdminEnv(t)
	a := auth.NewService(e.db, e.cfg)
	mux := http.NewServeMux()
	NewService(e.db, e.cfg, a, e.registry, nil).RegisterRoutes(mux)
	login := httptest.NewRecorder()
	if _, _, err := a.CreateSessionForUser(t.Context(), login, httptest.NewRequest("GET", "/", nil), "usr-admin", false); err != nil {
		t.Fatal(err)
	}
	for method, path := range map[string]string{"GET": reportsPath, "POST": reportsPath + "/a/appeal", "PATCH": "/api/v1/admin/reports/a/appeal"} {
		req := httptest.NewRequest(method, path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatal("missing session", method, w.Code)
		}
		if method != "GET" {
			req.AddCookie(login.Result().Cookies()[0])
			w = httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != 403 {
				t.Fatal("missing CSRF", method, w.Code)
			}
		}
	}
}

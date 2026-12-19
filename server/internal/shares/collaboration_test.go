package shares

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/domain"
)

type memberAuth struct {
	*fakeAuth
	quota *auth.Service
}

func (a memberAuth) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-User") != "" {
			a.RequireAuth(next).ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (a memberAuth) RequireAuth(next http.Handler) http.Handler {
	return a.fakeAuth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := domain.PrincipalFromContext(r.Context()); p.UserID == "usr-a" {
			p.Role = domain.RoleAdmin
		}
		next.ServeHTTP(w, r)
	}))
}
func (a memberAuth) ReserveQuota(ctx context.Context, uid, op string, size int64) *domain.APIError {
	return a.quota.ReserveQuota(ctx, uid, op, size)
}
func (a memberAuth) ReleaseQuota(ctx context.Context, uid, op string) *domain.APIError {
	return a.quota.ReleaseQuota(ctx, uid, op)
}

func collaborationHarness(t *testing.T) (*sharesHarness, domain.ShareDTO, string) {
	t.Helper()
	h := newSharesHarness(t)
	m := http.NewServeMux()
	svc := NewService(h.db, h.cfg, memberAuth{&fakeAuth{}, auth.NewService(h.db, h.cfg)}, &fakeRegistry{driver: h.driver})
	svc.RegisterRoutes(m)
	h.handler = m
	h.insertFolder("docs", "usr-a", "root", "Docs")
	h.insertFolder("team", "usr-a", "docs", "Team")
	h.insertFile("report", "usr-a", "team", "report.txt", "text/plain", "first")
	h.insertFile("external", "usr-a", "root", "other.txt", "text/plain", "outside")
	sh := h.createShare("usr-a", `{"node_id":"docs"}`)
	return h, sh, "/api/v1/public/shares/" + sh.Token
}

func expect(t *testing.T, r testResponse, status int) testResponse {
	t.Helper()
	if r.Status != status {
		t.Fatalf("got %d, want %d: %s", r.Status, status, r.Body)
	}
	return r
}
func access(h *sharesHarness, id string, ver int, public bool, price int, rules string) testResponse {
	return h.do("PUT", "/api/v1/shares/"+id+"/access", "usr-a", fmt.Sprintf(`{"auth_version":%d,"public_read":%t,"price_cents":%d,"rules":[%s]}`, ver, public, price, rules))
}
func execute(h *sharesHarness, q string, args ...any) {
	h.t.Helper()
	if _, err := h.db.Exec(context.Background(), q, args...); err != nil {
		h.t.Fatal(err)
	}
}

const groupRule = `{"node_id":"docs","subject_type":"group","subject_id":"grp-user","allow":["list","read","download","create","update","delete","share"],"pinned":true}`

func TestInheritedAccessAndReshare(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	rules := groupRule + `,{"node_id":"report","subject_type":"user","subject_id":"b@example.test","deny":["download","delete"]}`
	expect(t, access(h, sh.ID, 1, false, 0, rules), 204)
	expect(t, access(h, sh.ID, 1, true, 0, ""), 409)
	expect(t, access(h, sh.ID, 2, true, 0, `{"node_id":"external","subject_type":"anonymous","allow":["create"]}`), 403)
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/access", "usr-b", ""), 404)
	saved := decodeData[struct {
		Rules []ruleView `json:"rules"`
	}](t, expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/access", "usr-a", ""), 200))
	if len(saved.Rules) != 2 {
		t.Fatal("ACL lost after failed edit")
	}
	expect(t, h.do("GET", path, "", ""), 403)
	incoming := decodeData[[]struct{ Pinned bool }](t, expect(t, h.do("GET", "/api/v1/shares/incoming", "usr-b", ""), 200))
	if len(incoming) != 1 || !incoming[0].Pinned {
		t.Fatal("missing default group shortcut")
	}
	expect(t, h.do("GET", path+"/download?node_id=report", "usr-b", ""), 403)
	expect(t, h.do("GET", path+"/preview?node_id=report", "usr-b", ""), 200)
	expect(t, h.do("GET", path+"/preview?node_id=external", "usr-b", ""), 403)
	headers := map[string]string{"If-Match": "1"}
	expect(t, h.do("DELETE", path+"/nodes/team?auth_version=2", "usr-b", "", headers), 403)
	expect(t, h.do("PATCH", path+"/nodes/report?auth_version=1", "usr-b", `{"display_name":"new.txt"}`, headers), 412)
	expect(t, h.do("PATCH", path+"/nodes/report?auth_version=2", "usr-b", `{"display_name":"new.txt"}`, headers), 204)
	expect(t, h.do("PUT", path+"/content?node_id=report&auth_version=2", "usr-b", "edited", headers), 412)
	expect(t, h.do("PUT", path+"/content?node_id=report&auth_version=2", "usr-b", "edited", map[string]string{"If-Match": "2"}), 200)
	expect(t, h.do("PUT", path+"/content?parent_id=team&name=upload.txt&auth_version=2", "usr-b", "uploaded", headers), 200)
	resp := expect(t, h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", headers), 201)
	checkCount := func(want int) {
		t.Helper()
		ctx := domain.ContextWithPrincipal(t.Context(), &domain.Principal{UserID: "usr-b"})
		svc := NewService(h.db, h.cfg, &fakeAuth{}, &fakeRegistry{driver: h.driver})
		count, err := svc.CountVisible(ctx, "usr-b")
		list := decodeData[[]any](t, expect(t, h.do("GET", "/api/v1/shares", "usr-b", ""), 200))
		page := decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?limit=1&q=team", "usr-b", ""), 200))
		if page.AllTotal != want || page.Total != want || len(page.Items) != want {
			t.Fatalf("visible page: %d of %d, want %d", page.Total, page.AllTotal, want)
		}
		if err != nil || count != want || count != len(list) {
			t.Fatalf("visible shares: count=%d list=%d want=%d err=%v", count, len(list), want, err)
		}
	}
	checkCount(1)
	url := decodeData[struct{ URL string }](t, resp).URL
	sub := "/api/v1/public/shares/" + strings.TrimPrefix(url, "/s/")
	expect(t, h.do("GET", sub+"/download?node_id=report", "", ""), 403)
	if string(expect(t, h.do("GET", sub+"/preview?node_id=report", "", ""), 200).Body) != "edited" {
		t.Fatal("stale preview")
	}
	expect(t, h.do("DELETE", sub+"/nodes/team?auth_version=1", "usr-b", "", headers), 403)
	execute(h, "UPDATE users SET group_id='grp-admin' WHERE id='usr-b'")
	expect(t, h.do("GET", sub, "", ""), 403)
	checkCount(0)
	execute(h, "UPDATE users SET group_id='grp-user' WHERE id='usr-b'")
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), 204)
	expect(t, h.do("GET", sub, "", ""), 404)
	expect(t, h.do("DELETE", path+"/nodes/team?auth_version=3", "usr-b", "", headers), 204)
	expect(t, h.do("GET", path+"/preview?node_id=report", "usr-b", ""), 403)
	expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204)
	if len(decodeData[[]any](t, h.do("GET", "/api/v1/shares/incoming", "usr-b", ""))) != 0 {
		t.Fatal("revoked link still indexed")
	}
}

func TestChildOnlyAndNoList(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	rule := `{"node_id":"report","subject_type":"user","subject_id":"usr-b","allow":["read"]}`
	expect(t, access(h, sh.ID, 1, false, 0, rule), 204)
	expect(t, h.do("GET", path, "usr-b", ""), 403)
	expect(t, h.do("GET", path+"/children?parent_id=team", "usr-b", ""), 403)
	resp := expect(t, h.do("GET", path+"?node_id=report", "usr-b", ""), 200)
	if strings.Contains(string(resp.Body), "team") || strings.Contains(string(resp.Body), "Docs") {
		t.Fatal("child grant leaked ancestors")
	}
	expect(t, h.do("GET", path+"/preview?node_id=report", "", ""), 403)
	execute(h, "UPDATE nodes SET parent_id='root' WHERE id='team'")
	expect(t, h.do("GET", path+"/preview?node_id=report", "usr-b", ""), 403)
	if len(decodeData[[]any](t, h.do("GET", "/api/v1/shares/incoming", "usr-b", ""))) != 0 {
		t.Fatal("moved item still indexed")
	}
	execute(h, "UPDATE nodes SET parent_id='docs' WHERE id='team'")
	expect(t, access(h, sh.ID, 2, false, 0, `{"node_id":"docs","subject_type":"group","subject_id":"grp-user","allow":["read","list"]},{"node_id":"team","subject_type":"user","subject_id":"usr-b","deny":["list"]}`), 204)
	for _, suffix := range []string{"", "/children"} {
		if strings.Contains(string(expect(t, h.do("GET", path+suffix, "usr-b", ""), 200).Body), "Team") {
			t.Fatal("hidden folder exposed")
		}
	}
}

func TestLegacySwitchesAndPurchase(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	for _, disable := range []string{`INSERT INTO system_settings(key,value_json,updated_at) VALUES('public_share_enabled','false','')`, `UPDATE groups SET share_enabled=0 WHERE id='grp-user'`} {
		execute(h, disable)
		for _, suffix := range []string{"", "/children", "/download?node_id=report", "/preview?node_id=report"} {
			expect(t, h.do("GET", path+suffix, "", ""), 403)
		}
		expect(t, h.do("POST", path+"/unlock", "", "{}"), 403)
		execute(h, "DELETE FROM system_settings WHERE key='public_share_enabled'")
		execute(h, "UPDATE groups SET share_enabled=1 WHERE id='grp-user'")
	}
	expect(t, access(h, sh.ID, 1, true, 125, ""), 204)
	data := decodeData[map[string]any](t, expect(t, h.do("GET", path, "", ""), 200))
	if data["node"] != nil || data["children"] != nil || data["payment_required"] != true || data["price_cents"] != float64(125) {
		t.Fatal("wrong payment gate")
	}
	for _, suffix := range []string{"/children", "/preview?node_id=report", "/download?node_id=report"} {
		expect(t, h.do("GET", path+suffix, "usr-b", ""), 403)
	}
	const order = `INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,quota_bytes,group_id,duration_days,created_at,guest_id)
 VALUES(?,?,?,'share',?,'Docs','once',125,'paid',0,'',0,'',?)`
	execute(h, order, "member", "member", "usr-b", sh.ID, "")
	execute(h, order, "guest", "guest", "", sh.ID, config.SecretID("guest", "paid-receipt"))
	expect(t, h.do("GET", path+"/download?node_id=report", "usr-b", ""), 200)
	cookie := map[string]string{"Cookie": "mp_share_receipt=paid-receipt"}
	expect(t, h.do("GET", path+"/children", "", "", cookie), 200)
	execute(h, "UPDATE orders SET status='refunded'")
	expect(t, h.do("GET", path+"/children", "", "", cookie), 403)
	expect(t, h.do("GET", path+"/download?node_id=report", "usr-b", ""), 403)
}

func TestAnonymousDropAndReview(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, `{"node_id":"docs","subject_type":"anonymous","allow":["create"]}`), 204)
	headers := map[string]string{"If-Match": "1", "Content-Type": "text/plain"}
	expect(t, h.do("GET", path+"/children", "", ""), 403)
	expect(t, h.do("DELETE", path+"/nodes/report?auth_version=2", "", "", headers), 403)
	for i := range 2 {
		resp := expect(t, h.do("PUT", path+"/content?parent_id=docs&auth_version=2&name=note.txt", "", "note", headers), 200)
		if !decodeData[map[string]bool](t, resp)["pending"] {
			t.Fatal("anonymous post published directly")
		}
		var count int
		if e := h.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM nodes WHERE display_name='note.txt'").Scan(&count); e != nil || count != i {
			t.Fatal("pending upload in file tree")
		}
		base := "/api/v1/share-submissions"
		pending := decodeData[[]struct{ ID string }](t, expect(t, h.do("GET", base, "usr-a", ""), 200))
		if len(pending) != 1 {
			t.Fatal("wrong submission count")
		}
		url := base + "/" + pending[0].ID
		expect(t, h.do("GET", url, "usr-b", ""), 404)
		if string(expect(t, h.do("GET", url, "usr-a", ""), 200).Body) != "note" {
			t.Fatal("review stream")
		}
		expect(t, h.do("POST", url, "usr-a", fmt.Sprintf(`{"approve":%t}`, i == 0)), 204)
		expect(t, h.do("POST", url, "usr-a", `{"approve":false}`), 404)
	}
	var quota int
	if err := h.db.QueryRow(context.Background(), "SELECT quota_used_bytes FROM users WHERE id='usr-a'").Scan(&quota); err != nil || quota != 4 {
		t.Fatalf("quota=%d: %v", quota, err)
	}
}

type onRead struct {
	*strings.Reader
	first func()
}

func (r *onRead) Read(p []byte) (int, error) {
	if r.first != nil {
		r.first()
		r.first = nil
	}
	return r.Reader.Read(p)
}
func TestRevocationDuringUpload(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	body := &onRead{strings.NewReader("body"), func() { expect(t, h.do("DELETE", "/api/v1/shares/"+sh.ID, "usr-a", ""), 204) }}
	req := httptest.NewRequest("PUT", path+"/content?parent_id=team&name=new.txt&auth_version=2", body)
	req.ContentLength = 4
	req.Header.Set("If-Match", "1")
	req.Header.Set("X-Test-User", "usr-b")
	req.Header.Set("X-Test-CSRF", "ok")
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	if w.Code != 412 {
		t.Fatalf("revoked write=%d %s", w.Code, w.Body)
	}
	var used, reserved, count int
	if e := h.db.QueryRow(context.Background(), `SELECT quota_used_bytes,quota_reserved_bytes,(SELECT COUNT(*) FROM nodes WHERE display_name='new.txt') FROM users WHERE id='usr-a'`).Scan(&used, &reserved, &count); e != nil || used+reserved+count != 0 {
		t.Fatalf("after revoke: %d %d %d %v", used, reserved, count, e)
	}
}

func TestAnonymousActionsAreIndependent(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	grant := `{"node_id":"report","subject_type":"anonymous","allow":["update"]}`
	expect(t, access(h, sh.ID, 1, false, 0, grant), 204)
	name := `{"display_name":"revised.txt"}`
	headers := map[string]string{"If-Match": "1"}
	expect(t, h.do("PATCH", path+"/nodes/report?auth_version=2", "", name, headers), 204)
	headers["If-Match"] = "2"
	expect(t, h.do("DELETE", path+"/nodes/report?auth_version=2", "", "", headers), 403)
	expect(t, h.do("PATCH", path+"/nodes/external?auth_version=2", "", name, headers), 403)
	expect(t, h.do("PATCH", path+"/nodes/report?auth_version=2", "usr-b", name, headers), 403)
	expect(t, access(h, sh.ID, 2, false, 0, `{"node_id":"report","subject_type":"anonymous","allow":["delete"]}`), 204)
	expect(t, h.do("PATCH", path+"/nodes/report?auth_version=3", "", name, headers), 403)
	expect(t, h.do("DELETE", path+"/nodes/report?auth_version=3", "", "", headers), 204)
	expect(t, h.do("GET", path+"?node_id=report", "", ""), 403)
}

func TestMemberOnlyPaidChildAndDefaultIndex(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	grant := `{"node_id":"report","subject_type":"user","subject_id":"usr-b","allow":["read"]}`
	expect(t, access(h, sh.ID, 1, false, 20, grant), 204)
	if n := len(decodeData[[]any](t, expect(t, h.do("GET", "/api/v1/shares/incoming?defaults=true", "usr-b", ""), 200))); n != 0 {
		t.Fatalf("personal grants in defaults: %d", n)
	}
	expect(t, h.do("GET", path+"?node_id=report", "usr-b", ""), 200)
	svc := NewService(h.db, h.cfg, &fakeAuth{}, &fakeRegistry{driver: h.driver})
	req := httptest.NewRequest("GET", path+"/checkout", nil)
	req.SetPathValue("token", sh.Token)
	if _, err := svc.CheckoutShare(req); err == nil {
		t.Fatal("checkout without a grant")
	}
	req = req.WithContext(domain.ContextWithPrincipal(req.Context(), &domain.Principal{UserID: "usr-b"}))
	if id, err := svc.CheckoutShare(req); id != sh.ID || err != nil {
		t.Fatalf("file checkout failed: %v", err)
	}
	expect(t, h.do("GET", path+"/preview?node_id=report", "usr-b", ""), 403)
	expect(t, access(h, sh.ID, 2, false, 0, groupRule), 204)
	insertTestUser(t, h.db, "new-user", "new@example.test", "New")
	if n := len(decodeData[[]any](t, expect(t, h.do("GET", "/api/v1/shares/incoming?defaults=true", "new-user", ""), 200))); n != 1 {
		t.Fatalf("default missing on first access: %d", n)
	}
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/targets?parent_id=team", "usr-a", ""), 200)
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/targets?parent_id=external", "usr-a", ""), 403)
	expect(t, h.do("GET", "/api/v1/shares/"+sh.ID+"/targets?parent_id=team", "usr-b", ""), 404)
}

func TestListDoesNotGrantContent(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	rule := `{"node_id":"docs","subject_type":"user","subject_id":"usr-b","allow":["list"]}`
	expect(t, access(h, sh.ID, 1, false, 0, rule), 204)
	items := decodeData[[]guestNodeDTO](t, expect(t, h.do("GET", path+"/children?parent_id=team", "usr-b", ""), 200))
	if len(items) != 1 || items[0].DisplayName != "report.txt" || len(items[0].Actions) > 0 || items[0].SHA256 != "" {
		t.Fatal("list should only disclose file metadata")
	}
	expect(t, h.do("GET", path+"/preview?node_id=report", "usr-b", ""), 403)
	expect(t, h.do("GET", path+"/download?node_id=report", "usr-b", ""), 403)
	rule += `,{"node_id":"report","subject_type":"user","subject_id":"usr-b","deny":["list"]}`
	expect(t, access(h, sh.ID, 2, false, 0, rule), 204)
	if len(decodeListNodes(t, expect(t, h.do("GET", path+"/children?parent_id=team", "usr-b", ""), 200))) != 0 {
		t.Fatal("hidden file name leaked")
	}
}

func expiredPro(h *sharesHarness, uid string) {
	h.t.Helper()
	execute(h, `INSERT INTO user_memberships(user_id,plan_id,status,starts_at,expires_at,base_group_id,base_quota_bytes)
 SELECT id,'plan-pro','active','2025-01-01T00:00:00Z','2025-02-01T00:00:00Z',group_id,quota_limit_bytes FROM users WHERE id=?`, uid)
	execute(h, `INSERT INTO billing_grants(user_id,source_id,plan_id,group_id,quota_bytes,created_at,expires_at,term_cycle,term_days)
 VALUES(?,'expired-pro','plan-pro','grp-pro',500000000000,'2025-01-01T00:00:00Z','2025-02-01T00:00:00Z','monthly',31)`, uid)
	execute(h, "UPDATE users SET group_id='grp-pro',quota_limit_bytes=500000000000 WHERE id=?", uid)
}

func TestOfflineShareOwnerExpiry(t *testing.T) {
	for _, entry := range []string{"public", "incoming", "source", "resharer", "derived list"} {
		t.Run(entry, func(t *testing.T) {
			h, sh, path := collaborationHarness(t)
			uid, other := "usr-a", "usr-b"
			if entry == "resharer" {
				uid, other = other, uid
			}
			// Only the expired member returns to the group that disallows sharing.
			execute(h, "UPDATE users SET group_id='grp-ultra' WHERE id=?", other)
			if entry != "public" {
				expect(t, access(h, sh.ID, 1, false, 0, `{"node_id":"docs","subject_type":"user","subject_id":"usr-b","allow":["list","read","share"]}`), 204)
			}
			if entry == "source" || entry == "resharer" || entry == "derived list" {
				resp := expect(t, h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"}), 201)
				path = "/api/v1/public/shares/" + strings.TrimPrefix(decodeData[struct{ URL string }](t, resp).URL, "/s/")
			}
			expiredPro(h, uid)
			execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
			switch entry {
			case "incoming", "derived list":
				url := "/api/v1/shares"
				if entry == "incoming" {
					url += "/incoming"
				}
				if len(decodeData[[]any](t, expect(t, h.do("GET", url, "usr-b", ""), 200))) != 0 {
					t.Fatal("share still visible after membership expiry")
				}
			default:
				expect(t, h.do("GET", path, "", ""), 403)
			}
			var group string
			if err := h.db.QueryRow(t.Context(), "SELECT group_id FROM users WHERE id=?", uid).Scan(&group); err != nil || group != "grp-user" {
				t.Fatalf("owner group = %q, err = %v", group, err)
			}
		})
	}
}

func TestShareDownloadRefreshesOwnerRate(t *testing.T) {
	h, _, path := collaborationHarness(t)
	expiredPro(h, "usr-a")
	execute(h, "UPDATE groups SET speed_limit_kbps=128 WHERE id='grp-user'")
	resp := expect(t, h.do("GET", path+"/download?node_id=report", "", ""), 200)
	if string(resp.Body) != "first" {
		t.Fatal("download changed after group downgrade")
	}
	var rate int
	if err := h.db.QueryRow(t.Context(), `SELECT g.speed_limit_kbps FROM users u JOIN groups g ON u.group_id=g.id WHERE u.id='usr-a'`).Scan(&rate); err != nil || rate != 128 {
		t.Fatalf("owner rate = %d kbps, err = %v", rate, err)
	}
}

func TestOwnerBenefitsExpireDuringSharedUpload(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, `{"node_id":"docs","subject_type":"anonymous","allow":["create"]}`), 204)
	expiredPro(h, "usr-a")
	execute(h, "UPDATE billing_grants SET expires_at='2999-01-01T00:00:00Z' WHERE user_id='usr-a'")
	execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	body := &onRead{strings.NewReader("note"), func() {
		execute(h, "UPDATE billing_grants SET expires_at='2025-02-01T00:00:00Z' WHERE user_id='usr-a'")
	}}
	req := httptest.NewRequest("PUT", path+"/content?parent_id=docs&auth_version=2&name=drop.txt", body)
	req.ContentLength = 4
	req.Header.Set("If-Match", "1")
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	if w.Code != 403 || body.first != nil {
		t.Fatalf("expected denial after reading body, got %d", w.Code)
	}
	var used, reserved, pending int
	err := h.db.QueryRow(t.Context(), `SELECT quota_used_bytes,quota_reserved_bytes,
 (SELECT COUNT(*) FROM share_submissions) FROM users WHERE id='usr-a'`).Scan(&used, &reserved, &pending)
	if err != nil || used != 0 || reserved != 0 || pending != 0 {
		t.Fatalf("after expiry: used=%d reserved=%d pending=%d err=%v", used, reserved, pending, err)
	}
}

func TestSharedContentRouting(t *testing.T) {
	h, sh, path := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, groupRule+`,{"node_id":"docs","subject_type":"anonymous","allow":["create"]}`), 204)
	for _, id := range []string{"preferred", "balanced"} {
		execute(h, `INSERT INTO storage_policies(id,name,label,driver,created_at,updated_at) VALUES(?,?,?,'local',?,?)`, id, id, id, domain.NowUTC(), domain.NowUTC())
	}
	execute(h, `INSERT INTO group_policies(group_id,policy_id,weight) VALUES('grp-user','preferred',0),('grp-user','balanced',100)`)
	execute(h, `INSERT INTO folder_policies(node_id,policy_id) VALUES('team','preferred')`)
	headers := map[string]string{"If-Match": "1", "Content-Type": "text/plain"}
	expect(t, h.do("PUT", path+"/content?parent_id=team&name=member.txt&auth_version=2", "usr-b", "member", headers), 200)
	expect(t, h.do("PUT", path+"/content?parent_id=docs&name=guest.txt&auth_version=2", "", "guest", headers), 200)
	expect(t, h.do("PUT", path+"/content?node_id=report&auth_version=2", "usr-b", "revision", headers), 200)
	for name, want := range map[string]string{"member.txt": "preferred", "guest.txt": "balanced", "report.txt": "pol-local"} {
		var got string
		err := h.db.QueryRow(t.Context(), `SELECT o.policy_id FROM objects o JOIN (
 SELECT display_name,object_id FROM nodes WHERE owner_id='usr-a' AND kind='file'
 UNION ALL SELECT display_name,object_id FROM share_submissions WHERE owner_id='usr-a'
 ) f ON f.object_id=o.id WHERE f.display_name=?`, name).Scan(&got)
		if err != nil || got != want {
			t.Errorf("%s storage = %q, want %q, err = %v", name, got, want, err)
		}
	}
}

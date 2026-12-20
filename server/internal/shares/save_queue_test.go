package shares

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/jobs"
)

func saveServices(h *sharesHarness, d *saveStorage) (*Service, *jobs.Runner) {
	a := memberAuth{&fakeAuth{}, auth.NewService(h.db, h.cfg)}
	reg := &fakeRegistry{driver: d}
	runner := jobs.NewRunner(h.db, reg, nil)
	f := files.NewService(h.db, h.cfg, a, reg, runner)
	s := NewService(h.db, h.cfg, a, reg)
	s.UseFiles(f)
	runner.RegisterCopyHandler(f.RunCopyJob, nil)
	return s, runner
}

func enableSaveQueue(h *sharesHarness, d *saveStorage) {
	s, _ := saveServices(h, d)
	m := http.NewServeMux()
	s.RegisterRoutes(m)
	h.handler = m
}

func acceptedSave(t *testing.T, r testResponse) string {
	t.Helper()
	job := decodeData[map[string]string](t, expect(t, r, http.StatusAccepted))
	if len(job) != 1 || job["job_id"] == "" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("expected only a job ID and a non-cacheable response")
	}
	return job["job_id"]
}

// A fresh worker has only the persisted plan and the recipient from the job.
func runSaveWorker(t *testing.T, h *sharesHarness, d *saveStorage, id, wantCode string) {
	t.Helper()
	_, runner := saveServices(h, d)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); runner.Start(ctx) }()
	defer func() { stop(); <-done }()
	for {
		var status, code string
		if err := h.db.QueryRow(ctx, "SELECT status,error_code FROM jobs WHERE id=?", id).Scan(&status, &code); err != nil {
			t.Fatal(err)
		}
		if status == domain.JobFailed || status == domain.JobSucceeded {
			if code != wantCode || (status == domain.JobSucceeded) != (wantCode == "") {
				t.Fatalf("job %s: code %q, want %q", status, code, wantCode)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSaveShareBackgroundMode(t *testing.T) {
	h, _, path, d := saveHarness(t)
	body := saveBody("docs", "root", 1, 1)
	save := func(mode string) testResponse {
		return h.do("POST", path+"/save?background="+mode, "usr-b", body)
	}
	expect(t, save("1"), 503)
	expect(t, save("invalid"), 400)
	item := decodeData[domain.NodeDTO](t, expect(t, save("auto"), 201))
	if item.ID == "" || item.DisplayName != "Docs" {
		t.Fatal("small auto save did not return the saved folder")
	}
	enableSaveQueue(h, d)
	for i := 1; i < 100; i++ {
		name := fmt.Sprintf("file-%d.txt", i)
		h.insertFile(name, "usr-a", "team", name, "text/plain", "x")
	}
	acceptedSave(t, save("auto"))
	execute(h, "UPDATE objects SET size_bytes=? WHERE id='obj-report'", 64<<20)
	body = saveBody("report", "root", 1, 1)
	acceptedSave(t, save("auto"))
	if len(d.written) != 1 {
		t.Fatal("queued saves wrote objects during the HTTP request")
	}
}

const paidShareOrder = `INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,quota_bytes,group_id,duration_days,created_at,guest_id)
 VALUES('sale','sale',?,'share',?,'Docs','once',125,'paid',0,'',0,'',?)`

func TestSaveShareQueuedGrant(t *testing.T) {
	h, _, _, d := saveHarness(t)
	enableSaveQueue(h, d)
	sh := h.createShare("usr-a", `{"node_id":"docs","password":"Glacier7"}`)
	expect(t, access(h, sh.ID, 1, true, 125, ""), 204)
	const receipt = "guest-receipt-from-checkout"
	guestID := config.SecretID("guest", receipt)
	execute(h, paidShareOrder, "", sh.ID, guestID)
	path := "/api/v1/public/shares/" + sh.Token
	unlock := expect(t, h.do("POST", path+"/unlock", "usr-b", `{"code":"Glacier7"}`), 200)
	cookie := cookieFromResponse(t, unlock, "meowpan_share_"+sh.ID)
	save := func(c string) testResponse {
		return h.do("POST", path+"/save?background=1", "usr-b", saveBody("team", "root", 1, 2), map[string]string{"Cookie": c})
	}
	const purchase = "; mp_share_receipt=" + receipt
	expect(t, save(cookie), 403)
	expect(t, save(cookie+"x"+purchase), 403)
	id := acceptedSave(t, save(cookie+purchase))
	var raw, payload, event string
	err := h.db.QueryRow(t.Context(), `SELECT p.plan_json,j.payload_json,e.payload_json FROM jobs j
		JOIN copy_plans p ON p.job_id=j.id JOIN outbox_events e ON e.aggregate_id=j.id
		WHERE j.id=? AND j.kind='share_save' AND j.user_id='usr-b'`, id).Scan(&raw, &payload, &event)
	if err != nil {
		t.Fatal(err)
	}
	_, value, _ := strings.Cut(cookie, "=")
	for _, secret := range []string{sh.Token, receipt, value, "Glacier7"} {
		if strings.Contains(raw+payload+event, secret) {
			t.Fatal("raw share credential persisted")
		}
	}
	if strings.Contains(payload+event, guestID) || strings.Contains(payload+event, sh.ID) {
		t.Fatal("private share grant exposed in a job event")
	}
	var plan struct{ Grant files.ShareGrant }
	expires, err := strconv.ParseInt(strings.Split(value, "|")[2], 10, 64)
	want := files.ShareGrant{ShareID: sh.ID, NodeID: "team", Version: 1, AuthVersion: 2, GuestID: guestID, UnlockUntil: expires}
	if err != nil || json.Unmarshal([]byte(raw), &plan) != nil || plan.Grant != want {
		t.Fatal("queued scope differs from the authorized request")
	}
	s, _ := saveServices(h, d)
	ctx := domain.ContextWithPrincipal(t.Context(), &domain.Principal{UserID: "usr-b"})
	expired := plan.Grant
	expired.UnlockUntil = time.Now().Unix() - 1
	err = h.db.WithTx(ctx, func(tx *db.Tx) error {
		_, err := s.readShareGrant(ctx, tx, expired)
		return err
	})
	if err == nil || asError(err).HTTPStatus != 403 {
		t.Fatal("publication accepted an expired unlock")
	}
	runSaveWorker(t, h, d, id, "")
	var count, events, downloads int
	err = h.db.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b'),
		(SELECT COUNT(*) FROM audit_logs WHERE actor_id='usr-b' AND action='share.save'), downloads FROM shares WHERE id=?`, sh.ID).
		Scan(&count, &events, &downloads)
	if err != nil || count != 2 || events != 1 || downloads != 0 || len(d.written) != 1 {
		t.Fatal("incomplete or miscounted background save", count, events, downloads, err)
	}
}

func TestSaveShareQueuedDelegation(t *testing.T) {
	h, sh, path, d := saveHarness(t)
	enableSaveQueue(h, d)
	insertTestUser(t, h.db, "usr-c", "c@example.test", "Carol")
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	r := h.do("POST", path+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"})
	child := decodeData[domain.ShareDTO](t, expect(t, r, 201))
	sub := "/api/v1/public/shares/" + strings.TrimPrefix(child.URL, "/s/")
	id := acceptedSave(t, h.do("POST", sub+"/save?background=1", "usr-c", saveBody("team", "root", 1, 1)))
	expect(t, h.do("POST", "/api/v1/shares/"+sh.ID+"/reset-code", "usr-a", `{"password":"Glacier8"}`), 200)
	runSaveWorker(t, h, d, id, domain.CodeResourceNotFound)
	if len(d.written) != 0 {
		t.Fatal("worker copied from an invalidated delegation")
	}
}

func TestSaveShareQueuedRecheck(t *testing.T) {
	for _, tc := range []struct {
		name, change, code string
	}{
		{"revoke during copy", "UPDATE shares SET revoked_at=created_at", domain.CodeResourceNotFound},
		{"new access version", "UPDATE shares SET auth_version=auth_version+1", domain.CodeVersionConflict},
		{"child moved", "UPDATE nodes SET parent_id='root' WHERE id='report'", domain.CodeVersionConflict},
		{"downloads disabled", "INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')", domain.CodePermissionDenied},
		{"guest refund", "UPDATE orders SET status='refunded'", domain.CodePermissionDenied},
		{"lost group access", "UPDATE users SET group_id='grp-admin' WHERE id='usr-b'", domain.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, sh, path, d := saveHarness(t)
			enableSaveQueue(h, d)
			version := 1
			headers := map[string]string{}
			switch tc.name {
			case "guest refund":
				expect(t, access(h, sh.ID, 1, true, 125, ""), 204)
				execute(h, paidShareOrder, "", sh.ID, config.SecretID("guest", "paid-receipt"))
				headers["Cookie"] = "mp_share_receipt=paid-receipt"
				version++
			case "lost group access":
				expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
				version++
			}
			id := acceptedSave(t, h.do("POST", path+"/save?background=1", "usr-b", saveBody("docs", "root", 1, version), headers))
			var changeErr error
			d.afterWrite = func() { _, changeErr = h.db.Exec(t.Context(), tc.change) }
			runSaveWorker(t, h, d, id, tc.code)
			if changeErr != nil || len(d.written) != 1 {
				t.Fatal("wrong recheck stage", len(d.written), changeErr)
			}
			var count, events int
			err := h.db.QueryRow(t.Context(), `SELECT (SELECT COUNT(*) FROM nodes WHERE owner_id='usr-b'),
				(SELECT COUNT(*) FROM audit_logs WHERE action='share.save')`).Scan(&count, &events)
			if err != nil || count != 0 || events != 0 {
				t.Fatal("unauthorized publication", count, events, err)
			}
		})
	}
}

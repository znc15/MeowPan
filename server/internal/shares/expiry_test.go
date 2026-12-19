package shares

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/domain"
)

func TestUpdateShareExpiry(t *testing.T) {
	h, sh, public := collaborationHarness(t)
	path := "/api/v1/shares/" + sh.ID + "/expiry"
	const at = "2099-04-05T16:30:00+08:00"
	body := fmt.Sprintf(`{"current_expires_at":%q,"expires_at":%q}`, *sh.ExpiresAt, at)
	expect(t, h.do("PATCH", path, "", body), 401)
	expect(t, h.do("PATCH", path, "usr-a", body, map[string]string{"X-Test-CSRF": ""}), 403)
	expect(t, h.do("PATCH", path, "usr-b", body), 404)
	for _, invalid := range []string{
		`{"expires_in_days":0}`, `{"current_expires_at":"","expires_in_days":1}`,
		`{"current_expires_at":12,"expires_in_days":1}`, `{"current_expires_at":"2099-04-05","expires_in_days":1}`,
	} {
		expect(t, h.do("PATCH", path, "usr-a", invalid), 400)
	}
	for _, fields := range []string{
		"", `,"expires_at":null`, `,"expires_in_days":null`, `,"expires_in_days":-1`,
		`,"expires_in_days":0.5`, `,"expires_in_days":9223372036854775807`,
		`,"expires_at":"2020-01-01T00:00:00Z"`, `,"expires_at":"2099-01-01T00:00:00"`,
		`,"expires_at":"2099-01-01T00:00:00Z","expires_in_days":0`,
	} {
		expect(t, h.do("PATCH", path, "usr-a", fmt.Sprintf(`{"current_expires_at":%q%s}`, *sh.ExpiresAt, fields)), 400)
	}
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	result := decodeData[map[string]any](t, expect(t, h.do("PATCH", path, "usr-a", body), 200))
	if result["expires_at"] != "2099-04-05T08:30:00Z" {
		t.Fatal("expiry was not normalized to UTC")
	}
	expect(t, h.do("GET", public, "", ""), 403)
	member := decodeData[map[string]any](t, expect(t, h.do("GET", public, "usr-b", ""), 200))
	if member["auth_version"] != float64(2) || member["expires_at"] != result["expires_at"] {
		t.Fatal("expiry change lost ACL state or did not reach members")
	}
	staleWrite := expect(t, h.do("PATCH", path, "usr-a", body), 412)
	if decodeError(t, staleWrite).Code != domain.CodeVersionConflict {
		t.Fatal("expected a version conflict")
	}
	permanent := fmt.Sprintf(`{"current_expires_at":%q,"expires_in_days":0}`, at)
	r := decodeData[map[string]any](t, expect(t, h.do("PATCH", path, "usr-a", permanent), 200))
	if v, ok := r["expires_at"]; !ok || v != nil {
		t.Fatal("permanent receipt must include null")
	}
	expect(t, h.do("PATCH", path, "usr-a", permanent), 412)
	days := `{"current_expires_at":null,"expires_in_days":12}`
	before := time.Now().UTC()
	renewed := decodeData[domain.ShareDTO](t, expect(t, h.do("PATCH", path, "usr-a", days), 200))
	if renewed.ExpiresAt == nil {
		t.Fatal("expected a finite expiry")
	}
	end, err := time.Parse(time.RFC3339Nano, *renewed.ExpiresAt)
	if err != nil || end.Before(before.AddDate(0, 0, 12)) || end.After(time.Now().UTC().AddDate(0, 0, 12)) {
		t.Fatal("relative expiry must start at edit time")
	}
	expect(t, h.do("PATCH", path, "usr-a", days), 412)
	execute(h, "UPDATE groups SET share_enabled=0 WHERE id='grp-user'")
	expect(t, h.do("PATCH", path, "usr-a", fmt.Sprintf(`{"current_expires_at":%q,"expires_in_days":0}`, *renewed.ExpiresAt)), 403)
}

func expectResetRejected(t *testing.T, resp testResponse, status int) {
	t.Helper()
	if resp.Status != status {
		t.Fatalf("reset returned %d, want %d", resp.Status, status)
	}
}

func TestRenewAndProtectLinks(t *testing.T) {
	for _, target := range []string{`"node_id":"dir"`, `"node_ids":["dir"]`} {
		t.Run(target, func(t *testing.T) {
			h := newSharesHarness(t)
			h.insertFolder("dir", "usr-a", "root", "Docs")
			sh := h.createShare("usr-a", `{`+target+`,"allow_download":false}`)
			path := "/api/v1/shares/" + sh.ID
			public := "/api/v1/public/shares/" + sh.Token
			execute(h, "UPDATE shares SET expires_at='2020-01-01T00:00:00Z' WHERE id=?", sh.ID)
			expect(t, h.do("GET", public, "", ""), 404)
			expectResetRejected(t, h.do("POST", path+"/reset-code", "usr-a", ""), 404)
			expect(t, h.do("PATCH", path+"/expiry", "usr-a", `{"current_expires_at":"2020-01-01T00:00:00Z","expires_in_days":0}`), 200)
			info := decodeData[map[string]any](t, expect(t, h.do("GET", public, "", ""), 200))
			if info["locked"] != false || info["allow_download"] != false || info["auth_version"] != float64(1) {
				t.Fatal("renewal changed protection or download settings")
			}
			for _, n := range []int{3, 33} {
				b, _ := json.Marshal(map[string]string{"password": strings.Repeat("字", n)})
				expectResetRejected(t, h.do("POST", path+"/reset-code", "usr-a", string(b)), 400)
			}
			code, err := generateExtractCode()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(map[string]string{"password": " " + code + " "})
			resp := h.do("POST", path+"/reset-code", "usr-a", string(b))
			if resp.Status != 200 || decodeData[domain.ShareDTO](t, resp).ExtractCode != code {
				t.Fatal("failed to set a custom code")
			}
			if !decodeData[map[string]any](t, h.do("GET", public, "", ""))["locked"].(bool) {
				t.Fatal("visitor could bypass the new code")
			}
			unlock := fmt.Sprintf(`{"code":%q}`, code)
			expect(t, h.do("POST", public+"/unlock", "", unlock), 200)
			resp = h.do("POST", path+"/reset-code", "usr-a", "")
			if resp.Status != 200 || len(decodeData[domain.ShareDTO](t, resp).ExtractCode) != 8 {
				t.Fatal("missing generated code")
			}
			expect(t, h.do("POST", public+"/unlock", "", unlock), 403)
			execute(h, "UPDATE nodes SET deleted_at=? WHERE id='dir'", nowString())
			body := `{"current_expires_at":null,"expires_in_days":1}`
			expect(t, h.do("PATCH", path+"/expiry", "usr-a", body), 404)
			expectResetRejected(t, h.do("POST", path+"/reset-code", "usr-a", ""), 404)
			execute(h, "UPDATE nodes SET deleted_at=NULL WHERE id='dir'")
			expect(t, h.do("DELETE", path, "usr-a", ""), 204)
			expect(t, h.do("PATCH", path+"/expiry", "usr-a", body), 404)
			expectResetRejected(t, h.do("POST", path+"/reset-code", "usr-a", ""), 404)
		})
	}
}

func TestDelegatedLinkExpiry(t *testing.T) {
	h, sh, public := collaborationHarness(t)
	expect(t, access(h, sh.ID, 1, false, 0, groupRule), 204)
	r := h.do("POST", public+"/reshare?node_id=team&auth_version=2", "usr-b", "", map[string]string{"If-Match": "1"})
	child := decodeData[domain.ShareDTO](t, expect(t, r, 201))
	path := "/api/v1/shares/" + child.ID
	change := func(owner string, link domain.ShareDTO, days int) testResponse {
		t.Helper()
		return h.do("PATCH", "/api/v1/shares/"+link.ID+"/expiry", owner,
			fmt.Sprintf(`{"current_expires_at":%q,"expires_in_days":%d}`, *link.ExpiresAt, days))
	}
	expect(t, change("usr-a", child, 1), 404)
	expect(t, change("usr-b", child, 0), 400)
	expect(t, change("usr-b", child, 8), 400)
	child.ExpiresAt = decodeData[domain.ShareDTO](t, expect(t, change("usr-b", child, 3), 200)).ExpiresAt
	maximum := decodeData[domain.ShareDTO](t, expect(t, change("usr-a", sh, 2), 200))
	expect(t, change("usr-b", child, 1), 412)
	child.ExpiresAt = maximum.ExpiresAt
	sh.ExpiresAt = maximum.ExpiresAt
	expect(t, change("usr-b", child, 3), 400)
	expect(t, change("usr-a", sh, 5), 200)
	sub := "/api/v1/public/shares/" + strings.TrimPrefix(child.URL, "/s/")
	view := decodeData[domain.ShareDTO](t, expect(t, h.do("GET", sub, "", ""), 200))
	if *view.ExpiresAt != *maximum.ExpiresAt {
		t.Fatal("source change extended the delegated expiry")
	}
	past := "2020-01-01T00:00:00Z"
	execute(h, "UPDATE shares SET expires_at=? WHERE id=?", past, child.ID)
	child.ExpiresAt = &past
	expiredPage := func() sharePage {
		t.Helper()
		return decodeData[sharePage](t, expect(t, h.do("GET", "/api/v1/shares?status=expired&page=1", "usr-b", ""), 200))
	}
	pg := expiredPage()
	if pg.AllTotal != 1 || pg.ActiveCount != 0 || pg.Total != 1 || len(pg.Items) != 1 || pg.Items[0].ID != child.ID || pg.Items[0].ExpiresAt == nil || *pg.Items[0].ExpiresAt != past {
		t.Fatal("expired delegation missing from renewal list")
	}
	expect(t, h.do("GET", sub, "", ""), 404)
	child.ExpiresAt = decodeData[domain.ShareDTO](t, expect(t, change("usr-b", child, 1), 200)).ExpiresAt
	expect(t, h.do("GET", sub, "", ""), 200)
	execute(h, "UPDATE nodes SET parent_id='root' WHERE id='team'")
	expect(t, change("usr-b", child, 1), 403)
	execute(h, "UPDATE nodes SET parent_id='docs' WHERE id='team'")
	execute(h, "UPDATE shares SET expires_at='2000-01-01T00:00:00Z' WHERE id=?", sh.ID)
	expect(t, change("usr-b", child, 1), 404)
	execute(h, "UPDATE shares SET expires_at=? WHERE id=?", past, child.ID)
	child.ExpiresAt = &past
	if pg := expiredPage(); pg.Total != 0 || pg.AllTotal != 0 {
		t.Fatal("inactive source exposed in renewal list")
	}
	expectResetRejected(t, h.do("POST", path+"/reset-code", "usr-b", ""), 404)
	execute(h, "UPDATE shares SET expires_at=NULL,auth_version=auth_version+1 WHERE id=?", sh.ID)
	expect(t, change("usr-b", child, 1), 404)
}

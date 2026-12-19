package files

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
)

const exclusiveLock = `<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner>Editor</D:owner></D:lockinfo>`

func davClient(t *testing.T, h *filesHarness, user string) func(string, string, string, int, ...string) testResponse {
	t.Helper()
	hash, err := auth.HashPassword("Test-passphrase1")
	if err != nil {
		t.Fatal(err)
	}
	versionExec(t, h, "UPDATE groups SET webdav_enabled=1 WHERE id='grp-user'")
	versionExec(t, h, `INSERT INTO webdav_accounts(id,user_id,name,username,password_hash,root_path,read_only,created_at)
 VALUES(?,'usr-a',?,?,?,'/',0,'')`, user, user, user, hash)
	return func(method, path, body string, want int, headers ...string) testResponse {
		t.Helper()
		fields := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":Test-passphrase1"))}
		for i := 0; i < len(headers); i += 2 {
			fields[headers[i]] = headers[i+1]
		}
		resp := h.do(method, "/dav/"+path, "", body, fields)
		if resp.Status != want {
			t.Fatalf("%s %s got=%d want=%d: %s", method, path, resp.Status, want, resp.Body)
		}
		return resp
	}
}

func TestDAVLockEditUnlockAndExpiry(t *testing.T) {
	h := versionHarness(t)
	n := h.createMarkdown("usr-a", "root", "note", "abc")
	primary := davClient(t, h, "editor")
	other := davClient(t, h, "other")
	opt := primary("OPTIONS", "", "", 200)
	if !strings.Contains(opt.Header.Get("Allow"), "LOCK") || opt.Header.Get("DAV") != "1, 2" {
		t.Fatal("lock capability missing")
	}
	lock := primary("LOCK", "note.md", exclusiveLock, 200, "Timeout", "Second-45")
	token := lock.Header.Get("Lock-Token")
	if !strings.HasPrefix(token, "<urn:uuid:") || !strings.Contains(string(lock.Body), "lockdiscovery") {
		t.Fatal("missing lock token or discovery")
	}
	primary("LOCK", "note.md", exclusiveLock, 423)
	other("PUT", "note.md", "blocked", 423)
	other("UNLOCK", "note.md", "", 409, "Lock-Token", token)
	other("PUT", "note.md", "blocked", 412, "If", "("+token+")")
	result := other("PROPFIND", "note.md", "", 207)
	if !strings.Contains(string(result.Body), "activelock") || strings.Contains(string(result.Body), strings.Trim(token, "<>")) {
		t.Fatal("wrong lock visibility")
	}
	base := "/api/v1/files/" + n.ID
	versionStatus(t, h.do("PUT", base+"/content", "usr-a", `{"content":"web"}`), 423)
	policy := decodeData[map[string]any](t, versionStatus(t, h.do("GET", base+"/version-policy", "usr-a", ""), 200))
	if policy["dav_locked_until"] == nil {
		t.Fatal("lock not visible in inspector")
	}
	primary("PUT", "note.md", "blocked", 412, "If", "(Not "+token+")")
	primary("PUT", "other.md", "blocked", 412, "If", "("+token+")")
	primary("PUT", "note.md", "blocked", 412, "If", "</dav/> ("+token+")")
	primary("LOCK", "note.md", "", 200, "If", "("+token+")", "Timeout", "Infinite")
	primary("PUT", "note.md", "ok", 204, "If", "("+token+")")
	checkVersionQuota(t, h, 5)
	primary("UNLOCK", "note.md", "", 204, "Lock-Token", token)
	versionExec(t, h, "INSERT INTO wopi_locks(node_id,version,lock_value,expires_ms) VALUES(?,2,'editor',?)", n.ID, time.Now().Add(time.Minute).UnixMilli())
	primary("LOCK", "note.md", exclusiveLock, 423)
	primary("PUT", "note.md", "blocked", 423)
	versionExec(t, h, "DELETE FROM wopi_locks WHERE node_id=?", n.ID)
	primary("PUT", "note.md", "denied", 412, "If", "("+token+")")
	primary("LOCK", "note.md", exclusiveLock, 200)
	versionExec(t, h, "UPDATE dav_locks SET expires_at=0")
	other("PUT", "note.md", "yes", 204)
	checkVersionQuota(t, h, 8)
	other("LOCK", "note.md", exclusiveLock, 200)
	versionExec(t, h, "UPDATE webdav_accounts SET read_only=1 WHERE id='editor'")
	primary("LOCK", "note.md", exclusiveLock, 403)
	primary("UNLOCK", "note.md", "", 403, "Lock-Token", token)
}

func TestDAVLockCollectionsAndNewResources(t *testing.T) {
	h := versionHarness(t)
	folder := h.createFolder("usr-a", "root", "dir")
	n := h.createMarkdown("usr-a", folder.ID, "existing", "abc")
	h.createMarkdown("usr-a", "root", "outside", "abc")
	client := davClient(t, h, "editor")
	tok := client("LOCK", "dir/", exclusiveLock, 200, "Depth", "0").Header.Get("Lock-Token")
	client("PUT", "dir/existing.md", "ok", 204)
	client("MKCOL", "dir/sub", "", 423)
	client("DELETE", "dir/existing.md", "", 423)
	client("COPY", "outside.md", "", 423, "Destination", "/dav/dir/copy")
	client("MOVE", "outside.md", "", 423, "Destination", "/dav/dir/new")
	client("MKCOL", "dir/sub", "", 201, "If", "</dav/dir/> ("+tok+")")
	client("UNLOCK", "dir/", "", 204, "Lock-Token", tok)
	tok = client("LOCK", "dir/new.txt", exclusiveLock, 201).Header.Get("Lock-Token")
	client("LOCK", "dir", exclusiveLock, 423)
	client("DELETE", "dir", "", 423)
	client("MOVE", "dir", "", 423, "Destination", "/dav/moved")
	if ae := CheckDAVLock(context.Background(), h.db, "usr-a", n.ID, false); ae != nil {
		t.Fatal("sibling locked")
	}
	client("PUT", "dir/new.txt", "new", 204, "If", "("+tok+")")
	client("UNLOCK", "dir/new.txt", "", 204, "Lock-Token", tok)
	tok = client("LOCK", "dir/", exclusiveLock, 200).Header.Get("Lock-Token")
	client("LOCK", "dir/sub/", exclusiveLock, 423)
	client("PUT", "dir/existing.md", "blocked", 423)
	client("PUT", "dir/sub/item", "blocked", 423)
	client("PUT", "dir/sub/item", "allowed", 201, "If", "("+tok+")")
	client("UNLOCK", "dir/", "", 204, "Lock-Token", tok)
	client("LOCK", "outside.md", exclusiveLock, 200, "Timeout", "Second-120")
	versionStatus(t, h.do("PATCH", "/api/v1/webdav/accounts/editor", "usr-a", `{"root_path":"/dir"}`), 200)
	client("GET", "outside.md", "", 404)
	tok = client("LOCK", "existing.md", exclusiveLock, 200).Header.Get("Lock-Token")
	client("MOVE", "existing.md", "", 403, "Destination", "https://other.invalid/dav/outside.md", "If", "("+tok+")")
	versionStatus(t, h.do("PATCH", "/api/v1/webdav/accounts/editor", "usr-a", `{"root_path":"/"}`), 200)
	client("LOCK", "", exclusiveLock, 200)
	client("PUT", "outside.md", "blocked", 423)
}

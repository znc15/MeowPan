package admin

import "testing"

func TestRequestLinkAdminSettings(t *testing.T) {
	e := newAdminEnv(t)
	e.seedFiles()
	e.exec("UPDATE shares SET upload_only=1,node_id='folder',allow_preview=0,allow_download=0,public_read=0 WHERE id='share'")
	var item share
	e.call("GET", "shares/share", "", 200, &item)
	if !item.UploadOnly || item.Preview || item.Download || item.PublicRead {
		t.Fatal("file request not distinguished")
	}
	e.call("PATCH", "shares/share", `{"allow_download":true}`, 409, nil)
	e.call("PATCH", "shares/share", `{"allow_preview":true}`, 409, nil)
	e.call("PATCH", "shares/share", `{"revoked":true}`, 200, &item)
	if item.Status != "revoked" {
		t.Fatal("could not revoke request")
	}
	e.call("PATCH", "shares/share", `{"revoked":false,"expires_at":null}`, 200, &item)
	if !item.UploadOnly || item.Preview || item.Download || item.Status != "active" {
		t.Fatal("reopen changed capabilities")
	}
}

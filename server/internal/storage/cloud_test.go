package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
)

func TestCloudObjects(t *testing.T) {
	for _, kind := range []string{"google_drive", "dropbox", "box", "yandex_disk"} {
		t.Run(kind, func(t *testing.T) {
			var put, del, prefix atomic.Bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/transfer" && r.Header.Get("Authorization") == "" {
					w.WriteHeader(401)
					return
				}
				data, _ := io.ReadAll(r.Body)
				p := r.URL.Path
				if strings.Contains(r.URL.RawQuery+r.Header.Get("Dropbox-API-Arg")+string(data), "home") || p == "/folders/0/items" {
					prefix.Store(true)
				}
				switch {
				case r.Method == "DELETE" || p == "/files/delete_v2":
					del.Store(true)
					fmt.Fprint(w, "{}")
				case p == "/files" && r.Method == "GET":
					fmt.Fprint(w, `{"files":[{"name":"home","id":"home","mimeType":"application/vnd.google-apps.folder"},{"name":"blob","id":"f"}]}`)
				case strings.HasSuffix(p, "/items"):
					fmt.Fprint(w, `{"entries":[{"name":"home","id":"home","type":"folder"},{"name":"blob","id":"f","type":"file"}]}`)
				case p == "/resources/upload" || p == "/resources/download":
					fmt.Fprintf(w, `{"href":"%s/transfer"}`, "http://"+r.Host)
				case p == "/resources":
					w.WriteHeader(201)
				case p == "/files/download" || p == "/files/f" || p == "/files/f/content" || p == "/transfer" && r.Method == "GET":
					fmt.Fprint(w, "payload")
				case strings.Contains(string(data), "payload"):
					put.Store(true)
					fmt.Fprint(w, "{}")
				default:
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			api := srv.URL
			d, ae := NewRegistry(nil, nil).buildDriver(&policyRow{Driver: kind, Endpoint: api, Prefix: "home", OptionsJSON: `{"access_token":"mock"}`})
			if ae != nil {
				t.Fatal(ae)
			}
			ctx := t.Context()
			if _, e := d.PutObject(ctx, "blob", "text/plain", strings.NewReader("payload"), 7); e != nil || !put.Load() || !prefix.Load() {
				t.Fatal("write", e)
			}
			rc, n, e := d.OpenRange(ctx, "blob", 1, 3)
			if e != nil || n != 7 || readAllFrom(t, rc) != "ayl" {
				t.Fatal("range", e)
			}
			if e = d.DeleteObject(ctx, "blob"); e != nil || !del.Load() {
				t.Fatal("delete", e)
			}
		})
	}
}

func TestCloudRefreshSingleFlight(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"access_token":"refreshed","refresh_token":"rotated","expires_in":3600}`)
	}))
	defer srv.Close()
	c := &config.Config{MasterKeys: map[string][]byte{"v1": make([]byte, 32)}, ActiveKeyVer: "v1"}
	d, e := db.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := context.Background()
	if e = d.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	raw, e := SecureOptions(map[string]any{"client_id": "id", "refresh_token": "old", "token_url": srv.URL}, c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = d.Exec(ctx, "INSERT INTO storage_policies(id,name,label,driver,options_json,created_at,updated_at) VALUES('box','box','box','box',?,'','')", raw); e != nil {
		t.Fatal(e)
	}
	reg := NewRegistry(d, c)
	var wg sync.WaitGroup
	for range 12 {
		drv, ae := reg.buildDriver(&policyRow{ID: "box", Driver: "box", OptionsJSON: raw})
		if ae != nil {
			t.Fatal(ae)
		}
		wg.Go(func() {
			v, e := drv.(*cloudDriver).token(ctx, "")
			if v != "refreshed" || e != nil {
				t.Error("refresh failed", e)
			}
		})
	}
	wg.Wait()
	var enc string
	if hits.Load() != 1 || d.QueryRow(ctx, "SELECT options_json FROM storage_policies WHERE id='box'").Scan(&enc) != nil || strings.Contains(enc, "rotated") || decryptOptionsMap(parseOptionsJSON(enc), c)["refresh_token"] != "rotated" {
		t.Fatal("refresh rotation", hits.Load())
	}
}

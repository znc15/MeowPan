package jobs

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/meowpan/server/internal/domain"
)

type qbMock struct {
	mu          sync.Mutex
	v4Mode      bool
	user        string
	pass        string
	sid         string
	version     string
	apiVersion  string
	torrents    []qbRawTorrent
	prefs       map[string]any
	actions     []string
	deletedArgs []string
	addedURLs   []string
	addedFiles  [][]byte
	addedFields []map[string]string
}

func newQBMock(v4 bool) *qbMock {
	ver, apiVer := "v5.1.4", "2.11.4"
	if v4 {
		ver, apiVer = "v4.6.7", "2.9.3"
	}
	return &qbMock{
		v4Mode:     v4,
		user:       "admin",
		pass:       "qb-pass-123",
		sid:        "mock-sid-token",
		version:    ver,
		apiVersion: apiVer,
		torrents: []qbRawTorrent{
			{
				Hash: "0123456789abcdef0123456789abcdef01234567", Name: "ubuntu.iso", State: "downloading",
				Progress: 0.4, Size: 1000, Completed: 400, Downloaded: 420, Uploaded: 50,
				DLSpeed: 2048, UPSpeed: 256, NumSeeds: 3, NumComplete: 12, NumLeechs: 4, NumIncomplete: 20,
				Ratio: 0.12, ETA: 120, SavePath: "/downloads", Category: "linux", Tags: "iso", AddedOn: 1700000000, CompletionOn: -1,
			},
			{
				Hash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "debian.iso", State: "uploading",
				Progress: 1.0, Size: 2000, Completed: 2000, Downloaded: 2000, Uploaded: 4000,
				DLSpeed: 0, UPSpeed: 1024, NumSeeds: 5, NumComplete: 25, NumLeechs: 2, NumIncomplete: 5,
				Ratio: 2.0, ETA: 8640000, SavePath: "/downloads", Category: "linux", Tags: "seed", AddedOn: 1700000100, CompletionOn: 1700000500,
			},
			{
				Hash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Name: "paused-v5.bin", State: "stoppedDL",
				Progress: 0.25, Size: 500, Completed: 125, Downloaded: 125, Uploaded: 0,
				SavePath: "/downloads", AddedOn: 1700000200, CompletionOn: -1,
			},
			{
				Hash: "cccccccccccccccccccccccccccccccccccccccc", Name: "paused-v4-done.bin", State: "pausedUP",
				Progress: 1.0, Size: 800, Completed: 800, Downloaded: 800, Uploaded: 800,
				SavePath: "/downloads", AddedOn: 1700000300, CompletionOn: 1700000400,
			},
			{
				Hash: "dddddddddddddddddddddddddddddddddddddddd", Name: "broken.bin", State: "missingFiles",
				Progress: 0.9, Size: 900, Completed: 810, SavePath: "/downloads", AddedOn: 1700000350, CompletionOn: -1,
			},
		},
		prefs: map[string]any{
			"save_path":                "/downloads",
			"listen_port":              6889,
			"bittorrent_protocol":      0,
			"dht":                      true,
			"pex":                      true,
			"lsd":                      false,
			"encryption":               0,
			"dl_limit":                 0,
			"up_limit":                 1048576,
			"max_connec":               500,
			"max_connec_per_torrent":   100,
			"max_uploads":              20,
			"max_active_downloads":     5,
			"max_active_uploads":       5,
			"max_active_torrents":      10,
			"max_ratio_enabled":        true,
			"max_ratio":                2.5,
			"max_seeding_time_enabled": false,
			"max_seeding_time":         1440,
			"add_trackers_enabled":     true,
			"add_trackers":             "udp://tracker.example:80/announce",
			// Sensitive keys that MUST NEVER be exposed by MeowPan:
			"web_ui_username":   "admin",
			"web_ui_password":   "SUPER_SECRET_QB_PW",
			"autorun_enabled":   true,
			"autorun_program":   "/bin/sh -c evil",
			"bypass_local_auth": true,
			"proxy_password":    "PROXY_SECRET_123",
		},
	}
}

func (m *qbMock) Server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := strings.TrimPrefix(r.URL.Path, "/api/v2/")
		if route == "auth/login" {
			_ = r.ParseForm()
			if r.FormValue("username") != m.user || r.FormValue("password") != m.pass {
				_, _ = w.Write([]byte("Fails."))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: m.sid, Path: "/"})
			_, _ = w.Write([]byte("Ok."))
			return
		}
		if c, err := r.Cookie("SID"); err != nil || c.Value != m.sid {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		m.mu.Lock()
		defer m.mu.Unlock()
		switch route {
		case "app/version":
			_, _ = fmt.Fprint(w, m.version)
		case "app/webapiVersion":
			_, _ = fmt.Fprint(w, m.apiVersion)
		case "transfer/info":
			_ = json.NewEncoder(w).Encode(qbTransferInfo{
				DLInfoSpeed: 2048, DLInfoData: 123456,
				UPInfoSpeed: 1280, UPInfoData: 654321,
				DLRateLimit: 0, UPRateLimit: 1048576,
				DHTNodes: 142, ConnectionStatus: "connected",
			})
		case "torrents/info":
			_ = json.NewEncoder(w).Encode(m.torrents)
		case "torrents/add":
			if err := r.ParseMultipartForm(16 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fields := map[string]string{}
			for k, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					fields[k] = vals[0]
				}
			}
			m.addedFields = append(m.addedFields, fields)
			if u := fields["urls"]; u != "" {
				m.addedURLs = append(m.addedURLs, u)
			}
			if files := r.MultipartForm.File["torrents"]; len(files) > 0 {
				f, err := files[0].Open()
				if err == nil {
					data, _ := io.ReadAll(f)
					_ = f.Close()
					m.addedFiles = append(m.addedFiles, data)
				}
			}
			_, _ = fmt.Fprint(w, "Ok.")
		case "torrents/stop", "torrents/start":
			if m.v4Mode {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = r.ParseForm()
			m.actions = append(m.actions, route+":"+r.FormValue("hashes"))
		case "torrents/pause", "torrents/resume", "torrents/recheck", "torrents/reannounce":
			_ = r.ParseForm()
			m.actions = append(m.actions, route+":"+r.FormValue("hashes"))
		case "torrents/delete":
			_ = r.ParseForm()
			m.actions = append(m.actions, route+":"+r.FormValue("hashes"))
			m.deletedArgs = append(m.deletedArgs, r.FormValue("hashes")+":deleteFiles="+r.FormValue("deleteFiles"))
		case "app/preferences":
			_ = json.NewEncoder(w).Encode(m.prefs)
		case "app/setPreferences":
			_ = r.ParseForm()
			var patch map[string]any
			if err := json.Unmarshal([]byte(r.FormValue("json")), &patch); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for k, v := range patch {
				m.prefs[k] = v
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func qbEnv(t *testing.T, mock *qbMock, endpoint string) (*offlineEnv, string) {
	t.Helper()
	e := newOfflineEnv(t)
	var v struct{ ID string }
	e.call("POST", "admin/offline-nodes", map[string]any{
		"engine": "qbittorrent", "name": "本地 qB", "region": "美西", "endpoint": endpoint,
		"username": mock.user, "secret": mock.pass, "remote_dir": "/downloads",
		"enabled": true, "group_ids": []string{"grp-admin"},
	}, 201, &v)
	return e, v.ID
}

func TestQBAdminStatusAndNodeTypeChecks(t *testing.T) {
	mock := newQBMock(false)
	srv := mock.Server(t)
	e, id := qbEnv(t, mock, srv.URL)

	var st qbStatusDTO
	e.call("GET", "admin/qbittorrent/"+id+"/status", nil, 200, &st)
	if !st.Connected || st.Version != "v5.1.4" || st.APIVersion != "2.11.4" || st.ConnectionStatus != "connected" || st.DHTNodes != 142 {
		t.Fatalf("status header: %+v", st)
	}
	if st.DownloadSpeed != "2048" || st.UploadSpeed != "1280" || st.SessionDownBytes != "123456" || st.SessionUpBytes != "654321" ||
		st.DownloadLimit != "0" || st.UploadLimit != "1048576" {
		t.Fatalf("status transfer metrics: %+v", st)
	}
	if st.Counts.All != 5 || st.Counts.Downloading != 1 || st.Counts.Seeding != 1 || st.Counts.Completed != 2 || st.Counts.Paused != 2 || st.Counts.Errored != 1 {
		t.Fatalf("status counts: %+v", st.Counts)
	}

	// Non-admin rejected with 403.
	rec := e.doReq("GET", "/api/v1/admin/qbittorrent/"+id+"/status", nil, "usr-user", domain.RoleUser)
	if rec.Code != 403 {
		t.Fatalf("non-admin expected 403 got %d", rec.Code)
	}
	// Missing node -> 404.
	rec = e.doReq("GET", "/api/v1/admin/qbittorrent/exec-missing/status", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 404 {
		t.Fatalf("missing node expected 404 got %d", rec.Code)
	}
	// Aria2 node rejected with 400.
	ariaID := e.node("aria2", "https://aria.example.com/jsonrpc")
	rec = e.doReq("GET", "/api/v1/admin/qbittorrent/"+ariaID+"/status", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 400 {
		t.Fatalf("aria2 node expected 400 got %d %s", rec.Code, rec.Body.String())
	}

	// Unreachable qBittorrent node still returns 200 with connected:false and error message.
	srv.Close()
	var offlineSt qbStatusDTO
	e.call("GET", "admin/qbittorrent/"+id+"/status", nil, 200, &offlineSt)
	if offlineSt.Connected || offlineSt.Error == "" || offlineSt.NodeID != id {
		t.Fatalf("expected unreachable status DTO, got %+v", offlineSt)
	}
}

func TestQBAdminTasksFilteringAddAndControlsV5AndV4(t *testing.T) {
	mock := newQBMock(false)
	srv := mock.Server(t)
	e, id := qbEnv(t, mock, srv.URL)

	// List all + each filter bucket
	for _, tc := range []struct {
		filter    string
		wantCount int
		wantFirst string
	}{
		{"", 5, "ubuntu.iso"},
		{"all", 5, "ubuntu.iso"},
		{"downloading", 1, "ubuntu.iso"},
		{"seeding", 1, "debian.iso"},
		{"completed", 2, "debian.iso"},
		{"paused", 2, "paused-v5.bin"},
		{"errored", 1, "broken.bin"},
	} {
		q := ""
		if tc.filter != "" {
			q = "?filter=" + tc.filter
		}
		var list qbTaskListDTO
		e.call("GET", "admin/qbittorrent/"+id+"/tasks"+q, nil, 200, &list)
		if len(list.Items) != tc.wantCount || list.Items[0].Name != tc.wantFirst {
			t.Fatalf("filter=%q got count=%d first=%v", tc.filter, len(list.Items), list.Items)
		}
		if list.Counts.All != 5 || list.Counts.Paused != 2 || list.Counts.Completed != 2 {
			t.Fatalf("counts mismatch: %+v", list.Counts)
		}
	}
	if rec := e.doReq("GET", "/api/v1/admin/qbittorrent/"+id+"/tasks?filter=invalid", nil, "usr-admin", domain.RoleAdmin); rec.Code != 400 {
		t.Fatalf("invalid filter expected 400 got %d", rec.Code)
	}

	// Add magnet with limits/category/tags/paused/savepath
	var addResp map[string]bool
	e.call("POST", "admin/qbittorrent/"+id+"/tasks", map[string]any{
		"uri":      testMagnet,
		"savepath": "/downloads/custom",
		"category": "movies",
		"tags":     "hd,new",
		"paused":   true,
		"dl_limit": 524288,
		"up_limit": 131072,
	}, 201, &addResp)
	if !addResp["ok"] || len(mock.addedURLs) != 1 || mock.addedURLs[0] != testMagnet {
		t.Fatalf("add magnet failed: %+v urls=%v", addResp, mock.addedURLs)
	}
	lastFields := mock.addedFields[len(mock.addedFields)-1]
	if lastFields["savepath"] != "/downloads/custom" || lastFields["category"] != "movies" ||
		lastFields["tags"] != "hd,new" || lastFields["paused"] != "true" || lastFields["stopped"] != "true" ||
		lastFields["dlLimit"] != "524288" || lastFields["upLimit"] != "131072" {
		t.Fatalf("unexpected multipart fields: %+v", lastFields)
	}

	// Add base64 .torrent
	e.call("POST", "admin/qbittorrent/"+id+"/tasks", map[string]any{
		"torrent": base64.StdEncoding.EncodeToString([]byte(torrentData)),
	}, 201, &addResp)
	if len(mock.addedFiles) != 1 || string(mock.addedFiles[0]) != torrentData {
		t.Fatalf("add torrent failed: %v", mock.addedFiles)
	}

	// Invalid add payloads (including > 8 MiB torrent and relative savepath)
	oversizeTorrent := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'a'}, maxQBTorrentBytes+1))
	for _, bad := range []map[string]any{
		{},
		{"uri": testMagnet, "torrent": "ZDRl"},
		{"uri": "ftp://example.com/file.iso"},
		{"torrent": "not-valid-base64!!!"},
		{"torrent": oversizeTorrent},
		{"uri": testMagnet, "savepath": "relative/dir"},
		{"uri": testMagnet, "savepath": "/downloads/../etc"},
		{"uri": testMagnet, "dl_limit": -1},
		{"uri": testMagnet, "up_limit": -100},
	} {
		rec := e.doReq("POST", "/api/v1/admin/qbittorrent/"+id+"/tasks", mustJSON(t, bad), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("invalid add expected 400 got %d %s", rec.Code, rec.Body.String())
		}
	}

	// v5 controls: pause->stop, resume->start, recheck, reannounce, remove (default & delete_files=true)
	hash := "0123456789abcdef0123456789abcdef01234567"
	for _, action := range []string{"pause", "resume", "recheck", "reannounce"} {
		var out map[string]any
		e.call("POST", "admin/qbittorrent/"+id+"/tasks/"+hash+"/"+action, nil, 200, &out)
		if out["hash"] != hash || out["action"] != action || out["ok"] != true {
			t.Fatalf("control %s: %+v", action, out)
		}
	}
	e.call("POST", "admin/qbittorrent/"+id+"/tasks/"+hash+"/remove", nil, 200, nil)
	e.call("POST", "admin/qbittorrent/"+id+"/tasks/"+hash+"/remove", map[string]any{"delete_files": true}, 200, nil)

	wantV5Actions := []string{
		"torrents/stop:" + hash,
		"torrents/start:" + hash,
		"torrents/recheck:" + hash,
		"torrents/reannounce:" + hash,
		"torrents/delete:" + hash,
		"torrents/delete:" + hash,
	}
	if strings.Join(mock.actions, ",") != strings.Join(wantV5Actions, ",") {
		t.Fatalf("v5 actions mismatch: got %v want %v", mock.actions, wantV5Actions)
	}
	if len(mock.deletedArgs) != 2 || mock.deletedArgs[0] != hash+":deleteFiles=false" || mock.deletedArgs[1] != hash+":deleteFiles=true" {
		t.Fatalf("delete args mismatch: %v", mock.deletedArgs)
	}

	// Bad hash & bad action -> 400
	if rec := e.doReq("POST", "/api/v1/admin/qbittorrent/"+id+"/tasks/not-a-hash/pause", nil, "usr-admin", domain.RoleAdmin); rec.Code != 400 {
		t.Fatalf("bad hash expected 400 got %d", rec.Code)
	}
	if rec := e.doReq("POST", "/api/v1/admin/qbittorrent/"+id+"/tasks/"+hash+"/nuke", nil, "usr-admin", domain.RoleAdmin); rec.Code != 400 {
		t.Fatalf("bad action expected 400 got %d", rec.Code)
	}

	// v4 fallback: torrents/stop -> 404 -> torrents/pause; torrents/start -> 404 -> torrents/resume
	mockV4 := newQBMock(true)
	srvV4 := mockV4.Server(t)
	var v4Node struct{ ID string }
	e.call("POST", "admin/offline-nodes", map[string]any{
		"engine": "qbittorrent", "name": "qB v4", "region": "本地", "endpoint": srvV4.URL,
		"username": mockV4.user, "secret": mockV4.pass, "remote_dir": "/downloads",
		"enabled": true, "group_ids": []string{"grp-admin"},
	}, 201, &v4Node)
	e.call("POST", "admin/qbittorrent/"+v4Node.ID+"/tasks/"+hash+"/pause", nil, 200, nil)
	e.call("POST", "admin/qbittorrent/"+v4Node.ID+"/tasks/"+hash+"/resume", nil, 200, nil)
	wantV4 := []string{"torrents/pause:" + hash, "torrents/resume:" + hash}
	if strings.Join(mockV4.actions, ",") != strings.Join(wantV4, ",") {
		t.Fatalf("v4 fallback actions mismatch: got %v want %v", mockV4.actions, wantV4)
	}

	// Verify audit rows recorded for add & control actions
	for _, action := range []string{"qbittorrent.add", "qbittorrent.pause", "qbittorrent.resume", "qbittorrent.recheck", "qbittorrent.reannounce", "qbittorrent.remove"} {
		var count int
		if err := e.db.QueryRow(e.ctx, `SELECT COUNT(*) FROM audit_logs WHERE action=?`, action).Scan(&count); err != nil || count < 1 {
			t.Fatalf("expected audit log for %s, count=%d err=%v", action, count, err)
		}
	}
}

func TestQBAdminPreferencesAllowlistAndSecurity(t *testing.T) {
	mock := newQBMock(false)
	srv := mock.Server(t)
	e, id := qbEnv(t, mock, srv.URL)

	// GET preferences returns ONLY safe allowlisted keys and strips secrets/autorun/proxy/web_ui_*
	rec := e.doReq("GET", "/api/v1/admin/qbittorrent/"+id+"/preferences", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != 200 {
		t.Fatalf("get prefs: %d %s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	for _, forbidden := range []string{"web_ui_password", "web_ui_username", "SUPER_SECRET_QB_PW", "autorun_program", "bypass_local_auth", "proxy_password", "PROXY_SECRET_123"} {
		if strings.Contains(rawBody, forbidden) {
			t.Fatalf("preferences leaked forbidden field %q: %s", forbidden, rawBody)
		}
	}
	var prefs map[string]any
	decodeEnvelope(t, rec, &prefs)
	if prefs["save_path"] != "/downloads" || prefs["listen_port"] != float64(6889) || prefs["dht"] != true {
		t.Fatalf("unexpected prefs: %+v", prefs)
	}

	// Valid PATCH updates allowlisted preferences and writes audit log
	e.call("PATCH", "admin/qbittorrent/"+id+"/preferences", map[string]any{
		"save_path":                "/var/lib/meowpan/qb-temp",
		"listen_port":              6890,
		"bittorrent_protocol":      1,
		"dht":                      false,
		"pex":                      true,
		"lsd":                      true,
		"encryption":               1,
		"dl_limit":                 10485760,
		"up_limit":                 2097152,
		"max_connec":               300,
		"max_connec_per_torrent":   80,
		"max_uploads":              15,
		"max_active_downloads":     4,
		"max_active_uploads":       4,
		"max_active_torrents":      8,
		"max_ratio_enabled":        true,
		"max_ratio":                1.5,
		"max_seeding_time_enabled": true,
		"max_seeding_time":         720,
		"add_trackers_enabled":     true,
		"add_trackers":             "udp://a.example:80/announce\nudp://b.example:80/announce",
	}, 200, &prefs)
	if prefs["save_path"] != "/var/lib/meowpan/qb-temp" || prefs["listen_port"] != float64(6890) || prefs["dht"] != false || prefs["max_ratio"] != 1.5 {
		t.Fatalf("updated prefs mismatch: %+v", prefs)
	}

	var auditCount int
	if err := e.db.QueryRow(e.ctx, `SELECT COUNT(*) FROM audit_logs WHERE action='qbittorrent.preferences.update' AND target_id=?`, id).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("expected 1 preferences audit log, got %d err=%v", auditCount, err)
	}

	// Disallowed/dangerous keys and out-of-range values MUST be rejected with 400
	badPayloads := []map[string]any{
		{},
		{"autorun_program": "/bin/sh -c id"},
		{"autorun_enabled": true},
		{"web_ui_password": "hacked"},
		{"web_ui_username": "hacker"},
		{"bypass_local_auth": true},
		{"proxy_ip": "127.0.0.1"},
		{"unknown_key": 123},
		{"listen_port": 80},
		{"listen_port": 70000},
		{"listen_port": 6889.5},
		{"bittorrent_protocol": 3},
		{"encryption": -1},
		{"dl_limit": -10},
		{"max_connec": -1},
		{"max_ratio": -0.5},
		{"dht": "true"},
		{"save_path": "relative/path"},
		{"save_path": "/downloads/../etc"},
		{"add_trackers": strings.Repeat("a", maxQBTrackersBytes+1)},
		{"add_trackers": "udp://ok\x00bad"},
	}
	for _, bad := range badPayloads {
		rec := e.doReq("PATCH", "/api/v1/admin/qbittorrent/"+id+"/preferences", mustJSON(t, bad), "usr-admin", domain.RoleAdmin)
		if rec.Code != 400 {
			t.Fatalf("invalid preferences %v expected 400 got %d %s", bad, rec.Code, rec.Body.String())
		}
	}
}

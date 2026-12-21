package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/storage"
)

func TestPolicyUploadOptionsValidationPatchAndReset(t *testing.T) {
	env := newAdminEnv(t)
	createBody := func(options string) []byte {
		return []byte(`{"name":"上传选项","label":"上传选项","driver":"local","options":` + options + `}`)
	}

	invalid := []struct {
		options string
		field   string
	}{
		{`{"chunk_size_mib":0}`, "chunk_size_mib"},
		{`{"chunk_size_mib":1025}`, "chunk_size_mib"},
		{`{"chunk_size_mib":1.5}`, "chunk_size_mib"},
		{`{"chunk_size_mib":"8"}`, "chunk_size_mib"},
		{`{"parallel_parts":0}`, "parallel_parts"},
		{`{"parallel_parts":-1}`, "parallel_parts"},
		{`{"parallel_parts":33}`, "parallel_parts"},
		{`{"parallel_parts":2.5}`, "parallel_parts"},
		{`{"parallel_parts":"3"}`, "parallel_parts"},
		{`{"session_ttl_hours":0}`, "session_ttl_hours"},
		{`{"session_ttl_hours":169}`, "session_ttl_hours"},
		{`{"session_ttl_hours":1.5}`, "session_ttl_hours"},
		{`{"upload_mode":"direct"}`, "upload_mode"},
		{`{"upload_mode":true}`, "upload_mode"},
	}
	for _, tc := range invalid {
		rec := env.do(http.MethodPost, "/api/v1/admin/policies", createBody(tc.options), "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("options %s: status %d %s", tc.options, rec.Code, rec.Body.String())
		}
		if field := decodeErr(t, rec).FieldErrors[tc.field]; field == "" {
			t.Fatalf("options %s: missing field_errors[%q]: %s", tc.options, tc.field, rec.Body.String())
		}
	}

	rec := env.do(http.MethodPost, "/api/v1/admin/policies",
		createBody(`{"chunk_size_mib":16,"parallel_parts":4,"session_ttl_hours":48,"upload_mode":"proxy","force_path_style":true}`),
		"usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create options: %d %s", rec.Code, rec.Body.String())
	}
	var created domain.StoragePolicyInfo
	decodeData(t, rec, &created)
	if created.Options["chunk_size_mib"] != float64(16) || created.Options["parallel_parts"] != float64(4) ||
		created.Options["session_ttl_hours"] != float64(48) || created.Options["upload_mode"] != "proxy" ||
		created.Options["force_path_style"] != true {
		t.Fatalf("created options = %+v", created.Options)
	}
	var stored string
	if err := env.db.QueryRow(t.Context(), `SELECT options_json FROM storage_policies WHERE id=?`, created.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var storedOptions map[string]any
	if err := json.Unmarshal([]byte(stored), &storedOptions); err != nil {
		t.Fatal(err)
	}
	if storedOptions["chunk_size_mib"] != float64(16) || storedOptions["parallel_parts"] != float64(4) ||
		storedOptions["session_ttl_hours"] != float64(48) || storedOptions["upload_mode"] != "proxy" {
		t.Fatalf("stored options = %s", stored)
	}

	// Partial PATCH keeps other options and driver settings.
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID, []byte(`{"options":{"parallel_parts":2}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch partial options: %d %s", rec.Code, rec.Body.String())
	}
	var updated policyView
	decodeData(t, rec, &updated)
	if updated.Options["parallel_parts"] != float64(2) || updated.Options["chunk_size_mib"] != float64(16) ||
		updated.Options["session_ttl_hours"] != float64(48) || updated.Options["upload_mode"] != "proxy" ||
		updated.Options["force_path_style"] != true {
		t.Fatalf("partial patch options = %+v", updated.Options)
	}

	// Null resets one option to inherited behavior without touching others.
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID, []byte(`{"options":{"upload_mode":null}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset upload_mode: %d %s", rec.Code, rec.Body.String())
	}
	var resetOne policyView
	decodeData(t, rec, &resetOne)
	if _, ok := resetOne.Options["upload_mode"]; ok {
		t.Fatalf("upload_mode not removed: %+v", resetOne.Options)
	}
	if resetOne.Options["chunk_size_mib"] != float64(16) || resetOne.Options["parallel_parts"] != float64(2) ||
		resetOne.Options["session_ttl_hours"] != float64(48) {
		t.Fatalf("reset disturbed other options: %+v", resetOne.Options)
	}

	// Resetting the remaining keys restores inheritance; unrelated options stay.
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"options":{"chunk_size_mib":null,"parallel_parts":null,"session_ttl_hours":null}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset upload options: %d %s", rec.Code, rec.Body.String())
	}
	var resetAll policyView
	decodeData(t, rec, &resetAll)
	for _, key := range []string{"chunk_size_mib", "parallel_parts", "session_ttl_hours", "upload_mode"} {
		if _, ok := resetAll.Options[key]; ok {
			t.Fatalf("%s not removed: %+v", key, resetAll.Options)
		}
	}
	if resetAll.Options["force_path_style"] != true {
		t.Fatalf("reset removed driver option: %+v", resetAll.Options)
	}

	// Inclusive bounds remain valid for PATCH.
	for _, options := range []string{
		`{"chunk_size_mib":1,"parallel_parts":1,"session_ttl_hours":1,"upload_mode":"proxy"}`,
		`{"chunk_size_mib":1024,"parallel_parts":32,"session_ttl_hours":168,"upload_mode":"auto"}`,
	} {
		rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID, []byte(`{"options":`+options+`}`), "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusOK {
			t.Fatalf("boundary options %s: %d %s", options, rec.Code, rec.Body.String())
		}
	}

	// Probe still works after saving upload options.
	rec = env.do(http.MethodPost, "/api/v1/admin/policies/"+created.ID+"/probe", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe policy with upload options: %d %s", rec.Code, rec.Body.String())
	}

	// Creating with null values leaves the keys unset (inherited).
	rec = env.do(http.MethodPost, "/api/v1/admin/policies",
		[]byte(`{"name":"继承默认","label":"继承默认","driver":"local","options":{"chunk_size_mib":null,"parallel_parts":null,"session_ttl_hours":null,"upload_mode":null}}`),
		"usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with null options: %d %s", rec.Code, rec.Body.String())
	}
	var inherited domain.StoragePolicyInfo
	decodeData(t, rec, &inherited)
	for _, key := range []string{"chunk_size_mib", "parallel_parts", "session_ttl_hours", "upload_mode"} {
		if _, ok := inherited.Options[key]; ok {
			t.Fatalf("create null kept %s: %+v", key, inherited.Options)
		}
	}
}

func TestPolicyStorageOptionsValidationPersistenceAndReset(t *testing.T) {
	env := newAdminEnv(t)
	createBody := func(driver, options string) []byte {
		if driver == "google_drive" {
			return []byte(`{"name":"云盘策略","label":"云盘策略","driver":"google_drive","options":{"access_token":"tok","root_folder_id":"root-folder","drive_id":"shared-drive"}}`)
		}
		return []byte(`{"name":"扩展策略","label":"扩展策略","driver":"local","options":` + options + `}`)
	}

	invalid := []struct {
		options string
		field   string
	}{
		{`{"dir_name_rule":"` + strings.Repeat("a", 181) + `"}`, "dir_name_rule"},
		{`{"dir_name_rule":"../escape"}`, "dir_name_rule"},
		{`{"dir_name_rule":"a\u0000b"}`, "dir_name_rule"},
		{`{"file_name_rule":"a/b"}`, "file_name_rule"},
		{`{"file_name_rule":"a..b"}`, "file_name_rule"},
		{`{"file_name_rule":"a\nb"}`, "file_name_rule"},
		{`{"auto_rename":"yes"}`, "auto_rename"},
		{`{"ext_filter_mode":"block"}`, "ext_filter_mode"},
		{`{"ext_filter_list":"jpg"}`, "ext_filter_list"},
		{`{"ext_filter_list":["jpg","bad-ext"]}`, "ext_filter_list"},
		{`{"ext_filter_list":[".."]}`, "ext_filter_list"},
		{`{"min_file_size_bytes":-1}`, "min_file_size_bytes"},
		{`{"min_file_size_bytes":1.5}`, "min_file_size_bytes"},
		{`{"min_file_size_bytes":1125899906842625}`, "min_file_size_bytes"},
		{`{"verify_checksum":1}`, "verify_checksum"},
		{`{"custom_domain":"ftp://files.example.com"}`, "custom_domain"},
		{`{"custom_domain":"https://user@files.example.com/a"}`, "custom_domain"},
		{`{"custom_domain":"https://files.example.com/a?x=1"}`, "custom_domain"},
		{`{"custom_domain":"https://files.example.com/a#frag"}`, "custom_domain"},
		{`{"custom_domain":"https://"}`, "custom_domain"},
		{`{"download_proxy":"yes"}`, "download_proxy"},
		{`{"force_download":"no"}`, "force_download"},
		{`{"is_private":0}`, "is_private"},
		{`{"download_url_ttl_sec":59}`, "download_url_ttl_sec"},
		{`{"download_url_ttl_sec":86401}`, "download_url_ttl_sec"},
		{`{"enable_direct_link":"x"}`, "enable_direct_link"},
		{`{"thumb_enabled":"x"}`, "thumb_enabled"},
		{`{"thumb_max_size":63}`, "thumb_max_size"},
		{`{"thumb_max_size":2049}`, "thumb_max_size"},
		{`{"thumb_quality":39}`, "thumb_quality"},
		{`{"thumb_quality":96}`, "thumb_quality"},
		{`{"extract_media_meta":"x"}`, "extract_media_meta"},
		{`{"quota_warn_percent":-1}`, "quota_warn_percent"},
		{`{"quota_warn_percent":101}`, "quota_warn_percent"},
		{`{"delete_remote_on_purge":"x"}`, "delete_remote_on_purge"},
	}
	for _, tc := range invalid {
		rec := env.do(http.MethodPost, "/api/v1/admin/policies", createBody("local", tc.options), "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("options %s: status %d %s", tc.options, rec.Code, rec.Body.String())
		}
		if field := decodeErr(t, rec).FieldErrors[tc.field]; field == "" {
			t.Fatalf("options %s: missing field_errors[%q]: %s", tc.options, tc.field, rec.Body.String())
		}
	}

	valid := `{
		"dir_name_rule":"uploads/{uid}/{year}/{month}/{day}",
		"file_name_rule":"{uuid}-{upload_id}-{randomkey8}-{originname}-{ext}",
		"auto_rename":true,
		"ext_filter_mode":"allow",
		"ext_filter_list":["JPG",".mp4"],
		"min_file_size_bytes":1024,
		"verify_checksum":true,
		"custom_domain":"https://cdn.example.com/files",
		"download_proxy":true,
		"force_download":false,
		"is_private":false,
		"download_url_ttl_sec":120,
		"enable_direct_link":false,
		"thumb_enabled":false,
		"thumb_max_size":512,
		"thumb_quality":90,
		"extract_media_meta":false,
		"quota_warn_percent":90,
		"delete_remote_on_purge":false
	}`
	rec := env.do(http.MethodPost, "/api/v1/admin/policies", createBody("local", valid), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create extended options: %d %s", rec.Code, rec.Body.String())
	}
	var created domain.StoragePolicyInfo
	decodeData(t, rec, &created)
	if created.Options["dir_name_rule"] != "uploads/{uid}/{year}/{month}/{day}" ||
		created.Options["file_name_rule"] != "{uuid}-{upload_id}-{randomkey8}-{originname}-{ext}" ||
		created.Options["auto_rename"] != true || created.Options["ext_filter_mode"] != "allow" ||
		created.Options["min_file_size_bytes"] != float64(1024) || created.Options["verify_checksum"] != true ||
		created.Options["custom_domain"] != "https://cdn.example.com/files" ||
		created.Options["download_proxy"] != true || created.Options["force_download"] != false ||
		created.Options["is_private"] != false || created.Options["download_url_ttl_sec"] != float64(120) ||
		created.Options["enable_direct_link"] != false || created.Options["thumb_enabled"] != false ||
		created.Options["thumb_max_size"] != float64(512) || created.Options["thumb_quality"] != float64(90) ||
		created.Options["extract_media_meta"] != false || created.Options["quota_warn_percent"] != float64(90) ||
		created.Options["delete_remote_on_purge"] != false {
		t.Fatalf("created extended options = %+v", created.Options)
	}
	var stored string
	if err := env.db.QueryRow(t.Context(), `SELECT options_json FROM storage_policies WHERE id=?`, created.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var storedOptions map[string]any
	if err := json.Unmarshal([]byte(stored), &storedOptions); err != nil {
		t.Fatal(err)
	}
	if storedOptions["dir_name_rule"] != "uploads/{uid}/{year}/{month}/{day}" ||
		storedOptions["enable_direct_link"] != false || storedOptions["thumb_quality"] != float64(90) {
		t.Fatalf("stored extended options = %s", stored)
	}

	// Null clears individual keys while other options remain.
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"options":{"dir_name_rule":null,"custom_domain":null,"thumb_enabled":null}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset extended options: %d %s", rec.Code, rec.Body.String())
	}
	var reset policyView
	decodeData(t, rec, &reset)
	for _, key := range []string{"dir_name_rule", "custom_domain", "thumb_enabled"} {
		if _, ok := reset.Options[key]; ok {
			t.Fatalf("%s not removed: %+v", key, reset.Options)
		}
	}
	if reset.Options["file_name_rule"] == "" || reset.Options["enable_direct_link"] != false {
		t.Fatalf("reset disturbed other options: %+v", reset.Options)
	}

	// Inclusive boundaries remain accepted.
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"options":{"min_file_size_bytes":0,"download_url_ttl_sec":60,"thumb_max_size":64,"thumb_quality":40,"quota_warn_percent":0}}`),
		"usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("lower boundary options: %d %s", rec.Code, rec.Body.String())
	}
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"options":{"min_file_size_bytes":1125899906842624,"download_url_ttl_sec":86400,"thumb_max_size":2048,"thumb_quality":95,"quota_warn_percent":100}}`),
		"usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("upper boundary options: %d %s", rec.Code, rec.Body.String())
	}

	// Google Drive accepts root_folder_id and drive_id and stores them.
	rec = env.do(http.MethodPost, "/api/v1/admin/policies", createBody("google_drive", ""), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create google drive policy: %d %s", rec.Code, rec.Body.String())
	}
	var gdrive domain.StoragePolicyInfo
	decodeData(t, rec, &gdrive)
	if gdrive.Options["root_folder_id"] != "root-folder" || gdrive.Options["drive_id"] != "shared-drive" {
		t.Fatalf("google drive options = %+v", gdrive.Options)
	}
}

func TestDriverCatalogExtraFields(t *testing.T) {
	hasField := func(item storage.DriverCatalogItem, key string) *storage.DriverField {
		for i := range item.Fields {
			if item.Fields[i].Key == key {
				return &item.Fields[i]
			}
		}
		return nil
	}
	for _, item := range storage.DriverCatalog() {
		switch item.Driver {
		case "s3", "oss", "cos", "obs", "r2", "b2", "qiniu":
			f := hasField(item, "storage_class")
			if f == nil || f.Type != "select" || len(f.Options) != 4 || f.Options[0] != "" || f.Options[3] != "GLACIER" {
				t.Fatalf("%s storage_class field = %+v", item.Driver, f)
			}
		case "google_drive":
			root := hasField(item, "root_folder_id")
			drive := hasField(item, "drive_id")
			if root == nil || root.Label != "根目录 ID" || drive == nil || drive.Label != "共享云端硬盘 ID" {
				t.Fatalf("google_drive fields root=%+v drive=%+v", root, drive)
			}
		}
	}
}

func TestAdminSettingsDefaultParallelParts(t *testing.T) {
	env := newAdminEnv(t)

	// Default site setting is 10.
	rec := env.do(http.MethodGet, "/api/v1/admin/settings", nil, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("get settings: %d %s", rec.Code, rec.Body.String())
	}
	var initial struct {
		DefaultParallelParts int `json:"default_parallel_parts"`
	}
	decodeData(t, rec, &initial)
	if initial.DefaultParallelParts != 10 {
		t.Fatalf("default_parallel_parts = %d, want 10", initial.DefaultParallelParts)
	}

	// Reject null, floats, strings, booleans, and out-of-range integers.
	invalidPayloads := []struct {
		body        string
		wantMessage string
	}{
		{`{"default_parallel_parts":null}`, ""},
		{`{"default_parallel_parts":0}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":-1}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":33}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":1.5}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":1.0}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":"10"}`, "默认上传并发线程数应为 1 至 32"},
		{`{"default_parallel_parts":true}`, "默认上传并发线程数应为 1 至 32"},
	}
	for _, tc := range invalidPayloads {
		rec = env.do(http.MethodPatch, "/api/v1/admin/settings", []byte(tc.body), "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("patch %s: status %d %s", tc.body, rec.Code, rec.Body.String())
		}
		ae := decodeErr(t, rec)
		msg := ae.FieldErrors["default_parallel_parts"]
		if msg == "" {
			t.Fatalf("patch %s: missing field_errors[default_parallel_parts]: %s", tc.body, rec.Body.String())
		}
		if tc.wantMessage != "" && msg != tc.wantMessage {
			t.Fatalf("patch %s: field error = %q, want %q", tc.body, msg, tc.wantMessage)
		}
	}

	// Accept boundary and typical values and persist them.
	for _, want := range []int{1, 16, 32, 10} {
		payload := []byte(`{"default_parallel_parts":` + strings.TrimSpace(string(mustJSON(t, want))) + `}`)
		rec = env.do(http.MethodPatch, "/api/v1/admin/settings", payload, "usr-admin", domain.RoleAdmin)
		if rec.Code != http.StatusOK {
			t.Fatalf("patch %d: %d %s", want, rec.Code, rec.Body.String())
		}
		var patched struct {
			DefaultParallelParts int `json:"default_parallel_parts"`
		}
		decodeData(t, rec, &patched)
		if patched.DefaultParallelParts != want {
			t.Fatalf("patch response default_parallel_parts = %d, want %d", patched.DefaultParallelParts, want)
		}

		getRec := env.do(http.MethodGet, "/api/v1/admin/settings", nil, "usr-admin", domain.RoleAdmin)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get after patch %d: %d %s", want, getRec.Code, getRec.Body.String())
		}
		var fetched struct {
			DefaultParallelParts int `json:"default_parallel_parts"`
		}
		decodeData(t, getRec, &fetched)
		if fetched.DefaultParallelParts != want {
			t.Fatalf("persisted default_parallel_parts = %d, want %d", fetched.DefaultParallelParts, want)
		}
	}

	// Out-of-range value written directly via SQL falls back to 10.
	for _, raw := range []string{"0", "99"} {
		if _, err := env.db.Exec(t.Context(), `UPDATE system_settings SET value_json=? WHERE key='default_parallel_parts'`, raw); err != nil {
			t.Fatal(err)
		}
		getRec := env.do(http.MethodGet, "/api/v1/admin/settings", nil, "usr-admin", domain.RoleAdmin)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get after direct sql %s: %d %s", raw, getRec.Code, getRec.Body.String())
		}
		var fetched struct {
			DefaultParallelParts int `json:"default_parallel_parts"`
		}
		decodeData(t, getRec, &fetched)
		if fetched.DefaultParallelParts != 10 {
			t.Fatalf("dirty sql %s: default_parallel_parts = %d, want fallback 10", raw, fetched.DefaultParallelParts)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPolicyRemarkCRUDAndUserExposure(t *testing.T) {
	env := newAdminEnv(t)

	// 1. Create with top-level remark (including >120 runes & middle dot normalization)
	longRemark := "  华东主节点·" + strings.Repeat("备", 130) + "  "
	body := mustJSON(t, map[string]any{
		"name":      "带备注策略",
		"label":     "带备注策略",
		"driver":    "local",
		"remark":    longRemark,
		"group_ids": []string{"grp-admin"},
	})
	rec := env.do(http.MethodPost, "/api/v1/admin/policies", body, "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create policy with remark: %d %s", rec.Code, rec.Body.String())
	}
	var created policyView
	decodeData(t, rec, &created)
	if strings.Contains(created.Remark, "·") || len([]rune(created.Remark)) != 120 {
		t.Fatalf("created remark not normalized: len=%d val=%q", len([]rune(created.Remark)), created.Remark)
	}
	if created.Options["remark"] != created.Remark {
		t.Fatalf("remark and options.remark diverged: %q vs %v", created.Remark, created.Options["remark"])
	}

	// 2. Verify exposure in GET /api/v1/admin/policies and GET /api/v1/policies
	adminListRec := env.do(http.MethodGet, "/api/v1/admin/policies", nil, "usr-admin", domain.RoleAdmin)
	if adminListRec.Code != http.StatusOK {
		t.Fatalf("admin list policies: %d %s", adminListRec.Code, adminListRec.Body.String())
	}
	var adminList []policyView
	decodeData(t, adminListRec, &adminList)
	foundAdmin := false
	for _, p := range adminList {
		if p.ID == created.ID && p.Remark == created.Remark {
			foundAdmin = true
		}
	}
	if !foundAdmin {
		t.Fatalf("remark missing from /api/v1/admin/policies: %+v", adminList)
	}

	userMux := http.NewServeMux()
	realReg := storage.NewRegistry(env.db, env.cfg)
	realReg.RegisterRoutes(userMux, &fakeAuth{})
	userReq := httptest.NewRequest(http.MethodGet, "/api/v1/policies", nil)
	userReq.Header.Set("X-Test-User", "usr-admin")
	userReq.Header.Set("X-Test-Role", domain.RoleAdmin)
	userRec := httptest.NewRecorder()
	userMux.ServeHTTP(userRec, userReq)
	if userRec.Code != http.StatusOK {
		t.Fatalf("user list policies: %d %s", userRec.Code, userRec.Body.String())
	}
	var userList []domain.StoragePolicyInfo
	decodeData(t, userRec, &userList)
	foundUser := false
	for _, p := range userList {
		if p.ID == created.ID && p.Remark == created.Remark {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatalf("remark missing from /api/v1/policies: %+v", userList)
	}

	// 3. Update via options.remark only
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"options":{"remark":"  冷备归档存储  "}}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch options.remark: %d %s", rec.Code, rec.Body.String())
	}
	var updated policyView
	decodeData(t, rec, &updated)
	if updated.Remark != "冷备归档存储" || updated.Options["remark"] != "冷备归档存储" {
		t.Fatalf("options.remark update failed: %q %+v", updated.Remark, updated.Options)
	}

	// 4. Update via top-level remark only
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"remark":"高速主仓"}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch top-level remark: %d %s", rec.Code, rec.Body.String())
	}
	var updated2 policyView
	decodeData(t, rec, &updated2)
	if updated2.Remark != "高速主仓" || updated2.Options["remark"] != "高速主仓" {
		t.Fatalf("top-level remark update failed: %q %+v", updated2.Remark, updated2.Options)
	}

	// 5. Clear remark with empty string
	rec = env.do(http.MethodPatch, "/api/v1/admin/policies/"+created.ID,
		[]byte(`{"remark":"   "}`), "usr-admin", domain.RoleAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear remark: %d %s", rec.Code, rec.Body.String())
	}
	var cleared policyView
	decodeData(t, rec, &cleared)
	if cleared.Remark != "" {
		t.Fatalf("expected cleared remark, got %q", cleared.Remark)
	}
	if _, exists := cleared.Options["remark"]; exists {
		t.Fatalf("expected options.remark deleted, got %+v", cleared.Options)
	}
}

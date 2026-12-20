package admin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meowpan/server/internal/domain"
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
		{`{"parallel_parts":7}`, "parallel_parts"},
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
		`{"chunk_size_mib":1024,"parallel_parts":6,"session_ttl_hours":168,"upload_mode":"auto"}`,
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

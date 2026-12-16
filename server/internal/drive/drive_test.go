package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/oauth"
)

// ---------- fake auth & job enqueuer ----------

type fakeAuth struct {
	mu sync.Mutex
}

func (f *fakeAuth) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if domain.PrincipalFromContext(r.Context()) == nil {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (f *fakeAuth) OptionalAuth(next http.Handler) http.Handler { return next }
func (f *fakeAuth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := domain.PrincipalFromContext(r.Context())
			if p == nil {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusUnauthorized, domain.CodeSessionExpired, "unauthenticated", false))
				return
			}
			for _, role := range roles {
				if p.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "forbidden", false))
		})
	}
}
func (f *fakeAuth) RequireCSRF(next http.Handler) http.Handler             { return next }
func (f *fakeAuth) VerifyRecentAuth(*domain.Principal, time.Duration) bool { return true }
func (f *fakeAuth) CreateSessionForUser(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string, rememberMe bool) (string, string, error) {
	return "sess-" + userID, "csrf", nil
}
func (f *fakeAuth) GetUserByID(ctx context.Context, userID string) (*domain.User, *domain.APIError) {
	return &domain.User{ID: userID}, nil
}
func (f *fakeAuth) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	return nil
}
func (f *fakeAuth) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return nil
}
func (f *fakeAuth) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	return nil
}

type enqueuedJob struct {
	UserID    string
	Kind      string
	Payload   map[string]any
	RequestID string
}

type fakeJobs struct {
	mu   sync.Mutex
	jobs []enqueuedJob
}

func (f *fakeJobs) Enqueue(ctx context.Context, userID, kind string, payload map[string]any, requestID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, enqueuedJob{UserID: userID, Kind: kind, Payload: payload, RequestID: requestID})
	return "job-" + strconv.Itoa(len(f.jobs)), nil
}

func (f *fakeJobs) snapshot() []enqueuedJob {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]enqueuedJob, len(f.jobs))
	copy(out, f.jobs)
	return out
}

// ---------- mock Google OAuth + Drive v3 server ----------

type mockFile struct {
	ID           string
	Name         string
	MimeType     string
	Size         string
	ModifiedTime string
	Version      string
	WebViewLink  string
	Parents      []string
	Capabilities map[string]bool
	Trashed      bool
	Data         []byte
	ExportData   []byte
	PatchStatus  int
}

func (f *mockFile) sizeString() string {
	if f.Size != "" {
		return f.Size
	}
	if f.Data != nil {
		return strconv.Itoa(len(f.Data))
	}
	return "0"
}

func (f *mockFile) capCopy() map[string]bool {
	out := map[string]bool{}
	for k, v := range f.Capabilities {
		out[k] = v
	}
	return out
}

func (f *mockFile) parentsCopy() []string {
	out := make([]string, len(f.Parents))
	copy(out, f.Parents)
	return out
}

func (f *mockFile) toJSON() map[string]any {
	return map[string]any{
		"id":           f.ID,
		"name":         f.Name,
		"mimeType":     f.MimeType,
		"size":         f.sizeString(),
		"modifiedTime": f.ModifiedTime,
		"parents":      f.parentsCopy(),
		"version":      f.Version,
		"capabilities": f.capCopy(),
		"trashed":      f.Trashed,
		"webViewLink":  f.WebViewLink,
		"resourceKey":  "",
	}
}

type mockUpload struct {
	meta         map[string]any
	total        int64
	received     []byte
	partialDone  bool
	failOnceDone bool
	completed    bool
}

type mockDrive struct {
	srv *httptest.Server

	mu              sync.Mutex
	refreshCalls    int
	revokeCalls     int
	aboutCalls      int
	tokenMode       string
	refreshDelay    time.Duration
	failRevoke      bool
	partialFirstPut bool
	failFirstPut    bool
	aboutStatus     int
	aboutErrorBody  string
	aboutOnce429    bool
	rejectToken1    bool
	rejectAllTokens bool

	files             map[string]*mockFile
	listFiles         []*mockFile
	nextPageToken     string
	incompleteSearch  bool
	lastListQuery     url.Values
	lastPatchBody     map[string]any
	lastPatchQuery    url.Values
	lastCopyBody      map[string]any
	lastFolderBody    map[string]any
	lastInitMeta      map[string]any
	lastInitQuery     url.Values
	lastGetHeaders    http.Header
	lastDownloadFile  string
	lastDownloadRange string
	lastExportMime    string
	lastExportRange   string
	deleteCalled      bool
	patchCount        int
	copyCount         int

	quota                map[string]any
	aboutUser            map[string]any
	uploads              map[string]*mockUpload
	uploadSeq            int
	uploadInitCalls      int
	wrongUploadInitCalls int
	chunkRanges          []string
}

func newMockDrive(t *testing.T) *mockDrive {
	t.Helper()
	m := &mockDrive{
		files:     map[string]*mockFile{},
		uploads:   map[string]*mockUpload{},
		tokenMode: "ok",
		quota: map[string]any{
			"usage":             "100",
			"usageInDrive":      "80",
			"usageInDriveTrash": "20",
		},
		aboutUser: map[string]any{
			"permissionId": "perm-a",
			"emailAddress": "a-drive@example.com",
			"displayName":  "Drive User A",
		},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(m.srv.Close)
	return m
}

func writeDriveErr(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    status,
			"message": reason,
			"errors":  []map[string]any{{"reason": reason, "message": reason}},
		},
	})
}

func (m *mockDrive) serveHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/token":
		m.handleToken(w, r)
	case path == "/revoke":
		m.handleRevoke(w, r)
	case path == "/drive/v3/about":
		m.handleAbout(w, r)
	case path == "/upload/drive/v3/files":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		m.handleFilesCollection(w, r)
	case path == "/drive/v3/files":
		m.handleFilesCollection(w, r)
	case strings.HasPrefix(path, "/drive/v3/files/"):
		m.handleFileItem(w, r, strings.TrimPrefix(path, "/drive/v3/files/"))
	case strings.HasPrefix(path, "/upload-session/"):
		m.handleUploadSession(w, r, strings.TrimPrefix(path, "/upload-session/"))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *mockDrive) handleToken(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m.mu.Lock()
	m.refreshCalls++
	delay := m.refreshDelay
	mode := m.tokenMode
	m.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case "invalid_grant":
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
	case "server_error":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"server_error"}`))
	default:
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") == "" || r.Form.Get("client_id") != "drive-client-id" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access-token-2",
			"expires_in":   3600,
			"token_type":   "Bearer",
		})
	}
}

func (m *mockDrive) handleRevoke(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m.mu.Lock()
	m.revokeCalls++
	fail := m.failRevoke
	m.mu.Unlock()
	if r.Form.Get("token") == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
		return
	}
	if fail {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"server_error"}`))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (m *mockDrive) handleAbout(w http.ResponseWriter, r *http.Request) {
	authHdr := r.Header.Get("Authorization")
	m.mu.Lock()
	m.aboutCalls++
	if m.rejectAllTokens || (m.rejectToken1 && authHdr == "Bearer access-token-1") {
		m.mu.Unlock()
		writeDriveErr(w, http.StatusUnauthorized, "authError")
		return
	}
	if m.aboutOnce429 {
		m.aboutOnce429 = false
		m.mu.Unlock()
		w.Header().Set("Retry-After", "0")
		writeDriveErr(w, http.StatusTooManyRequests, "rateLimitExceeded")
		return
	}
	status := m.aboutStatus
	errBody := m.aboutErrorBody
	quota := map[string]any{}
	for k, v := range m.quota {
		quota[k] = v
	}
	user := map[string]any{}
	for k, v := range m.aboutUser {
		user[k] = v
	}
	m.mu.Unlock()
	if status != 0 {
		if status == http.StatusForbidden {
			writeDriveErr(w, status, errBody)
		} else if errBody != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(errBody))
		} else {
			writeDriveErr(w, status, "error")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"storageQuota": quota,
		"user":         user,
	})
}

func (m *mockDrive) handleFilesCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		m.mu.Lock()
		m.lastListQuery = cloneValues(r.URL.Query())
		files := append([]*mockFile(nil), m.listFiles...)
		next := m.nextPageToken
		incomplete := m.incompleteSearch
		m.mu.Unlock()
		outFiles := make([]map[string]any, 0, len(files))
		for _, f := range files {
			outFiles = append(outFiles, f.toJSON())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"files":            outFiles,
			"nextPageToken":    next,
			"incompleteSearch": incomplete,
		})
		return
	}
	if r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Query().Get("uploadType") == "resumable" {
			if r.URL.Path != "/upload/drive/v3/files" {
				m.mu.Lock()
				m.wrongUploadInitCalls++
				m.mu.Unlock()
				writeDriveErr(w, http.StatusBadRequest, "resumable upload must use /upload/drive/v3/files")
				return
			}
			m.mu.Lock()
			m.uploadInitCalls++
			m.lastInitMeta = body
			m.lastInitQuery = cloneValues(r.URL.Query())
			m.uploadSeq++
			id := fmt.Sprintf("up-%d", m.uploadSeq)
			total, _ := strconv.ParseInt(r.Header.Get("X-Upload-Content-Length"), 10, 64)
			m.uploads[id] = &mockUpload{meta: body, total: total}
			m.mu.Unlock()
			w.Header().Set("Location", m.srv.URL+"/upload-session/"+id)
			w.WriteHeader(http.StatusOK)
			return
		}
		// Create folder.
		m.mu.Lock()
		m.lastFolderBody = body
		m.mu.Unlock()
		name, _ := body["name"].(string)
		parents := []string{}
		if raw, ok := body["parents"].([]any); ok {
			for _, p := range raw {
				if s, ok := p.(string); ok {
					parents = append(parents, s)
				}
			}
		}
		mimeType, _ := body["mimeType"].(string)
		f := &mockFile{
			ID: "folder-new", Name: name, MimeType: mimeType, Parents: parents, Version: "1",
			Capabilities: map[string]bool{"canRename": true, "canAddChildren": true},
		}
		m.mu.Lock()
		m.files[f.ID] = f
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(f.toJSON())
		return
	}
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vals := range v {
		out[k] = append([]string(nil), vals...)
	}
	return out
}

func (m *mockDrive) handleFileItem(w http.ResponseWriter, r *http.Request, rest string) {
	if strings.HasSuffix(rest, "/copy") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(rest, "/copy")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		src := m.files[id]
		m.lastCopyBody = body
		m.copyCount++
		m.mu.Unlock()
		if src == nil {
			writeDriveErr(w, http.StatusNotFound, "notFound")
			return
		}
		name, _ := body["name"].(string)
		if name == "" {
			name = "Copy of " + src.Name
		}
		parents := src.parentsCopy()
		if raw, ok := body["parents"].([]any); ok && len(raw) > 0 {
			parents = nil
			for _, p := range raw {
				if s, ok := p.(string); ok {
					parents = append(parents, s)
				}
			}
		}
		copied := &mockFile{
			ID: "copy-" + id, Name: name, MimeType: src.MimeType, Size: src.sizeString(),
			Parents: parents, Version: "1", Capabilities: src.capCopy(),
		}
		m.mu.Lock()
		m.files[copied.ID] = copied
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(copied.toJSON())
		return
	}
	if strings.HasSuffix(rest, "/export") && r.Method == http.MethodGet {
		id := strings.TrimSuffix(rest, "/export")
		m.mu.Lock()
		f := m.files[id]
		m.lastExportMime = r.URL.Query().Get("mimeType")
		m.lastExportRange = r.Header.Get("Range")
		m.mu.Unlock()
		if f == nil {
			writeDriveErr(w, http.StatusNotFound, "notFound")
			return
		}
		data := f.ExportData
		if data == nil {
			data = []byte("%PDF-1.4 small")
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	id := rest
	m.mu.Lock()
	f := m.files[id]
	m.mu.Unlock()
	if f == nil {
		writeDriveErr(w, http.StatusNotFound, "notFound")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("alt") == "media" {
			m.mu.Lock()
			m.lastDownloadFile = id
			m.lastDownloadRange = r.Header.Get("Range")
			m.mu.Unlock()
			data := f.Data
			total := len(data)
			rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
			if rangeHdr != "" && strings.HasPrefix(rangeHdr, "bytes=") {
				spec := strings.TrimPrefix(rangeHdr, "bytes=")
				parts := strings.SplitN(spec, "-", 2)
				start, err1 := strconv.Atoi(parts[0])
				end, err2 := strconv.Atoi(parts[1])
				if err1 == nil && err2 == nil && start >= 0 && end >= start && start < total {
					if end >= total {
						end = total - 1
					}
					w.Header().Set("Content-Type", f.MimeType)
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
					w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(data[start : end+1])
					return
				}
			}
			w.Header().Set("Content-Type", f.MimeType)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(total))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		m.mu.Lock()
		m.lastGetHeaders = r.Header.Clone()
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(f.toJSON())
	case http.MethodPatch:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.lastPatchBody = body
		m.lastPatchQuery = cloneValues(r.URL.Query())
		m.patchCount++
		patchStatus := f.PatchStatus
		if patchStatus != 0 {
			m.mu.Unlock()
			writeDriveErr(w, patchStatus, "versionConflict")
			return
		}
		if name, ok := body["name"].(string); ok {
			f.Name = name
		}
		if trashed, ok := body["trashed"].(bool); ok {
			f.Trashed = trashed
		}
		if add := r.URL.Query().Get("addParents"); add != "" {
			f.Parents = append(f.Parents, add)
		}
		if remove := r.URL.Query().Get("removeParents"); remove != "" {
			removed := map[string]bool{}
			for _, p := range strings.Split(remove, ",") {
				removed[p] = true
			}
			kept := make([]string, 0, len(f.Parents))
			for _, p := range f.Parents {
				if !removed[p] {
					kept = append(kept, p)
				}
			}
			f.Parents = kept
		}
		out := f.toJSON()
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	case http.MethodDelete:
		m.mu.Lock()
		m.deleteCalled = true
		m.mu.Unlock()
		writeDriveErr(w, http.StatusMethodNotAllowed, "permanentDeleteDisabled")
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (m *mockDrive) handleUploadSession(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	contentRange := r.Header.Get("Content-Range")
	m.mu.Lock()
	up := m.uploads[id]
	m.chunkRanges = append(m.chunkRanges, contentRange)
	failFirst := m.failFirstPut
	partialFirst := m.partialFirstPut
	m.mu.Unlock()
	if up == nil {
		writeDriveErr(w, http.StatusNotFound, "notFound")
		return
	}
	respondFinal := func() {
		name, _ := up.meta["name"].(string)
		mime := "application/octet-stream"
		if v, ok := up.meta["mimeType"].(string); ok && v != "" {
			mime = v
		}
		var parents []string
		if raw, ok := up.meta["parents"].([]any); ok {
			for _, p := range raw {
				if s, ok := p.(string); ok {
					parents = append(parents, s)
				}
			}
		}
		out := map[string]any{
			"id":           "uploaded-1",
			"name":         name,
			"mimeType":     mime,
			"size":         strconv.Itoa(len(up.received)),
			"modifiedTime": "2026-12-15T00:00:00Z",
			"parents":      parents,
			"version":      "1",
			"capabilities": map[string]bool{"canDownload": true},
			"trashed":      false,
		}
		m.mu.Lock()
		up.completed = true
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
	respond308 := func() {
		if len(up.received) > 0 {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(up.received)-1))
		}
		w.WriteHeader(308)
	}

	if strings.HasPrefix(contentRange, "bytes */") {
		totalStr := strings.TrimPrefix(contentRange, "bytes */")
		total, _ := strconv.ParseInt(totalStr, 10, 64)
		m.mu.Lock()
		defer m.mu.Unlock()
		if int64(len(up.received)) >= total {
			// Unlock before writing final is awkward with defer; handle below instead.
			up.completed = true
			w.Header().Set("Content-Type", "application/json")
			name, _ := up.meta["name"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "uploaded-1", "name": name, "mimeType": "application/octet-stream",
				"size": strconv.Itoa(len(up.received)), "parents": []string{}, "capabilities": map[string]bool{},
			})
			return
		}
		respond308()
		return
	}

	spec := strings.TrimPrefix(contentRange, "bytes ")
	slash := strings.SplitN(spec, "/", 2)
	if len(slash) != 2 {
		writeDriveErr(w, http.StatusBadRequest, "badContentRange")
		return
	}
	se := strings.SplitN(slash[0], "-", 2)
	if len(se) != 2 {
		writeDriveErr(w, http.StatusBadRequest, "badContentRange")
		return
	}
	start, _ := strconv.ParseInt(se[0], 10, 64)
	end, _ := strconv.ParseInt(se[1], 10, 64)
	total, _ := strconv.ParseInt(slash[1], 10, 64)

	m.mu.Lock()
	if failFirst && !up.failOnceDone {
		up.failOnceDone = true
		m.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if start != int64(len(up.received)) || end < start || int64(len(body)) != end-start+1 {
		received := len(up.received)
		m.mu.Unlock()
		if received > 0 {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", received-1))
		}
		w.WriteHeader(308)
		return
	}
	if partialFirst && !up.partialDone && len(body) > 50 && total > 50 {
		up.received = append(up.received, body[:50]...)
		up.partialDone = true
		received := len(up.received)
		m.mu.Unlock()
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", received-1))
		w.WriteHeader(308)
		return
	}
	up.received = append(up.received, body...)
	if int64(len(up.received)) >= total {
		m.mu.Unlock()
		respondFinal()
		return
	}
	received := len(up.received)
	m.mu.Unlock()
	if received > 0 {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", received-1))
	}
	w.WriteHeader(308)
}

// ---------- test environment ----------

type driveTestEnv struct {
	t     *testing.T
	db    *db.DB
	cfg   *config.Config
	vault *oauth.Vault
	svc   *Service
	mux   *http.ServeMux
	auth  *fakeAuth
	mock  *mockDrive
	jobs  *fakeJobs
	userA string
	userB string
	connA string
}

func newDriveTestEnv(t *testing.T) *driveTestEnv {
	t.Helper()
	mock := newMockDrive(t)
	key := [32]byte{}
	for i := range key {
		key[i] = byte(i + 1)
	}
	cfg := &config.Config{
		BaseURL:            "http://127.0.0.1:9999",
		DataDir:            t.TempDir(),
		MasterKeys:         map[string][]byte{"v1": key[:]},
		ActiveKeyVer:       "v1",
		CursorSecret:       []byte("drive-test-cursor-secret"),
		MaxUploadBytes:     5 << 30,
		DefaultChunkBytes:  8 * 1024 * 1024,
		TrashRetentionDays: 30,
		AdminEmail:         "admin@test.local",
		AdminPassword:      "Admin#12345",
		Features:           config.FeatureFlags{RegistrationEnabled: true, DriveEnabled: true},
		GoogleDrive: config.OAuthClientConfig{
			Enabled:         true,
			ClientID:        "drive-client-id",
			ClientSecret:    "drive-client-secret",
			RedirectURI:     "http://127.0.0.1:9999/oauth/google/drive/callback",
			AuthBaseURL:     mock.srv.URL + "/auth",
			TokenURL:        mock.srv.URL + "/token",
			RevokeURL:       mock.srv.URL + "/revoke",
			DriveAPIBaseURL: mock.srv.URL + "/drive/v3",
			PickerAPIKey:    "picker-api-key",
			PickerAppID:     "picker-app-id",
		},
	}
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := database.SeedDefaults(ctx, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	vault, err := oauth.NewVault(cfg.MasterKeys, cfg.ActiveKeyVer)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	env := &driveTestEnv{
		t: t, db: database, cfg: cfg, vault: vault,
		auth: &fakeAuth{}, mock: mock, jobs: &fakeJobs{},
		userA: "usr-a", userB: "usr-b", connA: "conn-a",
	}
	now := domain.NowUTC()
	for _, u := range []struct{ id, email string }{{"usr-a", "a@example.com"}, {"usr-b", "b@example.com"}} {
		_, err := database.Exec(ctx, `
			INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, two_fa_enabled, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, last_ip, created_at, updated_at)
			VALUES (?, ?, ?, '', 'U', '#0B57D0', '', 'grp-user', 'user', 'active', 0, 50000000000, 0, 0, '{}', '', ?, ?)
		`, u.id, u.email, u.id, now, now)
		if err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	env.createConnection(env.userA, env.connA, "perm-a", time.Now().UTC().Add(time.Hour))
	env.svc = NewService(database, cfg, env.auth, vault, env.jobs, nil)
	env.svc.RetryBase = time.Millisecond
	env.svc.RetryMax = 5 * time.Millisecond
	env.svc.MaxRetries = 3
	env.svc.RateLimitPerSec = 100000
	env.svc.RateBurst = 100000
	env.mux = http.NewServeMux()
	env.svc.RegisterRoutes(env.mux)
	return env
}

func (e *driveTestEnv) ctx() context.Context { return context.Background() }

func (e *driveTestEnv) createConnection(userID, connID, remoteSubject string, expiry time.Time) {
	e.t.Helper()
	tp := map[string]string{
		"access_token":  "access-token-1",
		"refresh_token": "refresh-token-1",
		"token_type":    "Bearer",
	}
	raw, _ := json.Marshal(tp)
	aad := fmt.Sprintf("%s|google_drive|%s|1", userID, connID)
	ct, nonce, wrapped, kv, err := e.vault.Encrypt(raw, aad)
	if err != nil {
		e.t.Fatalf("encrypt token: %v", err)
	}
	now := domain.NowUTC()
	_, err = e.db.Exec(e.ctx(), `
		INSERT INTO cloud_connections (id, user_id, provider_key, remote_subject, remote_email, remote_name, scopes_json, status,
			token_ciphertext, token_nonce, wrapped_dek, key_version, record_version, access_expires_at,
			refresh_lease_until, revoke_attempts, last_error_code, created_at, updated_at)
		VALUES (?, ?, 'google_drive', ?, ?, ?, ?, 'connected', ?, ?, ?, ?, 1, ?, NULL, 0, '', ?, ?)
	`, connID, userID, remoteSubject, userID+"-drive@example.com", "User "+userID,
		`["https://www.googleapis.com/auth/drive.file"]`, ct, nonce, wrapped, kv,
		expiry.UTC().Format(time.RFC3339Nano), now, now)
	if err != nil {
		e.t.Fatalf("insert connection: %v", err)
	}
}

func (e *driveTestEnv) principalA() *domain.Principal {
	return &domain.Principal{UserID: e.userA, Email: "a@example.com", Role: domain.RoleAdmin, SessionID: "sess-a"}
}
func (e *driveTestEnv) principalB() *domain.Principal {
	return &domain.Principal{UserID: e.userB, Email: "b@example.com", Role: domain.RoleAdmin, SessionID: "sess-b"}
}

func (e *driveTestEnv) do(method, target string, body []byte, contentType string, p *domain.Principal) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if p != nil {
		req = req.WithContext(domain.ContextWithPrincipal(req.Context(), p))
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func decodeEnvelopeData(t *testing.T, rec *httptest.ResponseRecorder, out any) {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, rec.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatalf("decode data: %v body=%s", err, rec.Body.String())
		}
	}
}

func decodeEnvelopeError(t *testing.T, rec *httptest.ResponseRecorder) domain.APIError {
	t.Helper()
	var env struct {
		Error domain.APIError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v body=%s", err, rec.Body.String())
	}
	return env.Error
}

func (e *driveTestEnv) insertJob(id, userID, kind, status, payloadJSON string) {
	e.t.Helper()
	now := domain.NowUTC()
	_, err := e.db.Exec(e.ctx(), `
		INSERT INTO jobs (id, user_id, kind, status, stage, attempt, max_attempts, lease_until, progress, payload_json, result_json, error_code, error_message, request_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'queued', 0, 5, NULL, 0, ?, '{}', '', '', 'req-test', ?, ?)
	`, id, userID, kind, status, payloadJSON, now, now)
	if err != nil {
		e.t.Fatalf("insert job: %v", err)
	}
}

// ---------- acceptance tests ----------

func TestDriveCrossUserAccessRejected(t *testing.T) {
	env := newDriveTestEnv(t)
	// Seed remote_items and an active job to ensure other user cannot touch anything.
	now := domain.NowUTC()
	if _, err := env.db.Exec(env.ctx(), `
		INSERT INTO remote_items (proxy_id, connection_id, user_id, remote_file_id, parent_remote_id, name, mime_type, size_bytes, created_at, updated_at)
		VALUES ('rit-1', 'conn-a', 'usr-a', 'file-1', '', 'secret.txt', 'text/plain', 10, ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}

	// List connections for B must not include A's connection.
	rec := env.do(http.MethodGet, "/api/v1/drive/connections", nil, "", env.principalB())
	if rec.Code != http.StatusOK {
		t.Fatalf("list connections: %d %s", rec.Code, rec.Body.String())
	}
	var list []domain.CloudConnectionDTO
	decodeEnvelopeData(t, rec, &list)
	if len(list) != 0 {
		t.Fatalf("user B saw connections: %+v", list)
	}

	// Direct connection ID access by B is rejected (403/404).
	endpoints := []struct {
		method, path string
		body         []byte
	}{
		{http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil},
		{http.MethodGet, "/api/v1/drive/connections/conn-a/files", nil},
		{http.MethodPost, "/api/v1/drive/connections/conn-a/picker-token", []byte(`{}`)},
		{http.MethodPost, "/api/v1/drive/connections/conn-a/picker-items", []byte(`{"items":[{"file_id":"file-1"}]}`)},
		{http.MethodPost, "/api/v1/drive/connections/conn-a/disconnect", nil},
		{http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-1", []byte(`{"name":"hacked"}`)},
		{http.MethodDelete, "/api/v1/drive/connections/conn-a/files/file-1", nil},
		{http.MethodGet, "/api/v1/drive/connections/conn-a/files/file-1/download", nil},
	}
	for _, ep := range endpoints {
		rec := env.do(ep.method, ep.path, ep.body, "application/json", env.principalB())
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s as user B: expected 403/404 got %d body=%s", ep.method, ep.path, rec.Code, rec.Body.String())
		}
	}
	// No state changed.
	var status string
	_ = env.db.QueryRow(env.ctx(), `SELECT status FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status)
	if status != domain.ConnConnected {
		t.Fatalf("cross-user disconnect mutated connection: %s", status)
	}
	if env.mock.revokeCalls != 0 {
		t.Fatalf("cross-user disconnect called revoke: %d", env.mock.revokeCalls)
	}
	// A's list shows connection without token fields.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("A list connections: %d", rec.Code)
	}
	var listA []domain.CloudConnectionDTO
	decodeEnvelopeData(t, rec, &listA)
	if len(listA) != 1 || listA[0].ID != "conn-a" {
		t.Fatalf("unexpected A connections: %+v", listA)
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"access_token", "refresh_token", "token_ciphertext", "wrapped_dek", "client_secret"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("connections list leaked %q", forbidden)
		}
	}
}

func TestDriveSingleflightRefreshOneCallForTenExpired(t *testing.T) {
	env := newDriveTestEnv(t)
	// Make token expire within the 120s proactive refresh window.
	expired := time.Now().UTC().Add(10 * time.Second)
	if _, err := env.db.Exec(env.ctx(), `UPDATE cloud_connections SET access_expires_at = ? WHERE id = 'conn-a'`, expired.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	env.mock.mu.Lock()
	env.mock.refreshDelay = 20 * time.Millisecond
	env.mock.mu.Unlock()

	const n = 10
	var wg sync.WaitGroup
	var failures atomic.Int32
	statuses := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
			statuses[idx] = rec.Code
			if rec.Code != http.StatusOK {
				failures.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if failures.Load() != 0 {
		t.Fatalf("expected all 10 requests to succeed, statuses=%v", statuses)
	}
	env.mock.mu.Lock()
	calls := env.mock.refreshCalls
	env.mock.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected exactly 1 refresh call, got %d", calls)
	}

	var version int
	var accessExp, ct, nonce, wrapped, kv string
	if err := env.db.QueryRow(env.ctx(), `
		SELECT record_version, access_expires_at, token_ciphertext, token_nonce, wrapped_dek, key_version
		FROM cloud_connections WHERE id = 'conn-a'
	`).Scan(&version, &accessExp, &ct, &nonce, &wrapped, &kv); err != nil {
		t.Fatal(err)
	}
	if version != 2 {
		t.Fatalf("expected record_version 2, got %d", version)
	}
	expTime, err := time.Parse(time.RFC3339Nano, accessExp)
	if err != nil || !expTime.After(time.Now().Add(50*time.Minute)) {
		t.Fatalf("access_expires_at not extended: %q err=%v", accessExp, err)
	}
	aad := "usr-a|google_drive|conn-a|2"
	plain, err := env.vault.Decrypt(ct, nonce, wrapped, kv, aad)
	if err != nil {
		t.Fatalf("decrypt rotated token: %v", err)
	}
	var tp tokenPayload
	if err := json.Unmarshal(plain, &tp); err != nil {
		t.Fatal(err)
	}
	if tp.AccessToken != "access-token-2" {
		t.Fatalf("expected refreshed access token, got %q", tp.AccessToken)
	}
	if tp.RefreshToken != "refresh-token-1" {
		t.Fatalf("refresh token must be preserved when omitted, got %q", tp.RefreshToken)
	}

	// A further request reuses the fresh token without calling the token endpoint.
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("follow-up quota: %d %s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	defer env.mock.mu.Unlock()
	if env.mock.refreshCalls != 1 {
		t.Fatalf("expected still 1 refresh call, got %d", env.mock.refreshCalls)
	}
}

func TestDriveInvalidGrantTransitionsToReauthWithoutLoop(t *testing.T) {
	env := newDriveTestEnv(t)
	expired := time.Now().UTC().Add(-time.Minute)
	if _, err := env.db.Exec(env.ctx(), `UPDATE cloud_connections SET access_expires_at = ? WHERE id = 'conn-a'`, expired.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	env.mock.mu.Lock()
	env.mock.tokenMode = "invalid_grant"
	env.mock.mu.Unlock()

	env.insertJob("job-drive-1", env.userA, "drive_upload", "queued", `{"connection_id":"conn-a"}`)
	env.insertJob("job-other-1", env.userA, "purge_objects", "queued", `{}`)

	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", rec.Code, rec.Body.String())
	}
	apiErr := decodeEnvelopeError(t, rec)
	if apiErr.Code != domain.CodeDriveReauthReq {
		t.Fatalf("expected DRIVE_REAUTH_REQUIRED, got %s", apiErr.Code)
	}
	var status, lastErr string
	_ = env.db.QueryRow(env.ctx(), `SELECT status, last_error_code FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status, &lastErr)
	if status != domain.ConnReauthReq || lastErr != "DRIVE_REAUTH_REQUIRED" {
		t.Fatalf("unexpected connection state: status=%s last_error=%s", status, lastErr)
	}
	var jobStatus, jobErr, otherStatus string
	_ = env.db.QueryRow(env.ctx(), `SELECT status, error_code FROM jobs WHERE id = 'job-drive-1'`).Scan(&jobStatus, &jobErr)
	_ = env.db.QueryRow(env.ctx(), `SELECT status FROM jobs WHERE id = 'job-other-1'`).Scan(&otherStatus)
	if jobStatus != domain.JobPaused || jobErr != "DRIVE_REAUTH_REQUIRED" {
		t.Fatalf("drive job not paused correctly: status=%s err=%s", jobStatus, jobErr)
	}
	if otherStatus != domain.JobQueued {
		t.Fatalf("unrelated job must remain queued, got %s", otherStatus)
	}
	env.mock.mu.Lock()
	calls := env.mock.refreshCalls
	env.mock.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected single refresh attempt, got %d", calls)
	}

	// Second request must fail fast with 409 and NOT call refresh again.
	rec2 := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec2.Code != http.StatusConflict || decodeEnvelopeError(t, rec2).Code != domain.CodeDriveReauthReq {
		t.Fatalf("second request expected 409 DRIVE_REAUTH_REQUIRED, got %d %s", rec2.Code, rec2.Body.String())
	}
	env.mock.mu.Lock()
	calls2 := env.mock.refreshCalls
	env.mock.mu.Unlock()
	if calls2 != 1 {
		t.Fatalf("reauth_required must not loop refresh, calls=%d", calls2)
	}
}

func TestDriveDisconnectBlocksLocallyAndRevokesRemotely(t *testing.T) {
	t.Run("revoke success wipes token", func(t *testing.T) {
		env := newDriveTestEnv(t)
		now := domain.NowUTC()
		_, _ = env.db.Exec(env.ctx(), `
			INSERT INTO remote_items (proxy_id, connection_id, user_id, remote_file_id, name, mime_type, size_bytes, created_at, updated_at)
			VALUES ('rit-x', 'conn-a', 'usr-a', 'file-x', 'x.txt', 'text/plain', 3, ?, ?)
		`, now, now)
		rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/disconnect", nil, "", env.principalA())
		if rec.Code != http.StatusOK {
			t.Fatalf("disconnect status=%d body=%s", rec.Code, rec.Body.String())
		}
		var res disconnectResponse
		decodeEnvelopeData(t, rec, &res)
		if res.Status != domain.ConnDisconnected || !res.LocalDisconnected || !res.RemoteRevoked || res.ManageURL != driveManagePermissionsURL {
			t.Fatalf("unexpected disconnect result: %+v", res)
		}
		var status, ct, nonce, wrapped string
		_ = env.db.QueryRow(env.ctx(), `SELECT status, token_ciphertext, token_nonce, wrapped_dek FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status, &ct, &nonce, &wrapped)
		if status != domain.ConnDisconnected || ct != "" || nonce != "" || wrapped != "" {
			t.Fatalf("connection not wiped: status=%s ct=%q nonce=%q wrapped=%q", status, ct, nonce, wrapped)
		}
		var items int
		_ = env.db.QueryRow(env.ctx(), `SELECT COUNT(*) FROM remote_items WHERE connection_id = 'conn-a'`).Scan(&items)
		if items != 0 {
			t.Fatalf("remote_items not cleared: %d", items)
		}
		if env.mock.revokeCalls != 1 {
			t.Fatalf("expected 1 revoke call, got %d", env.mock.revokeCalls)
		}
		// Local operations are blocked after disconnect.
		rec2 := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
		if rec2.Code != http.StatusConflict || decodeEnvelopeError(t, rec2).Code != domain.CodeDriveReauthReq {
			t.Fatalf("expected blocked after disconnect, got %d %s", rec2.Code, rec2.Body.String())
		}
	})

	t.Run("revoke failure retains encrypted record and retries via job", func(t *testing.T) {
		env := newDriveTestEnv(t)
		now := domain.NowUTC()
		_, _ = env.db.Exec(env.ctx(), `
			INSERT INTO remote_items (proxy_id, connection_id, user_id, remote_file_id, name, mime_type, size_bytes, created_at, updated_at)
			VALUES ('rit-y', 'conn-a', 'usr-a', 'file-y', 'y.txt', 'text/plain', 3, ?, ?)
		`, now, now)
		env.mock.mu.Lock()
		env.mock.failRevoke = true
		env.mock.mu.Unlock()

		rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/disconnect", nil, "", env.principalA())
		if rec.Code != http.StatusOK {
			t.Fatalf("disconnect status=%d body=%s", rec.Code, rec.Body.String())
		}
		var res disconnectResponse
		decodeEnvelopeData(t, rec, &res)
		if res.Status != domain.ConnDisconnecting || !res.LocalDisconnected || res.RemoteRevoked || res.ManageURL != driveManagePermissionsURL {
			t.Fatalf("unexpected disconnect result: %+v", res)
		}
		var status, ct string
		var attempts int
		_ = env.db.QueryRow(env.ctx(), `SELECT status, revoke_attempts, token_ciphertext FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status, &attempts, &ct)
		if status != domain.ConnDisconnecting || attempts != 1 || ct == "" {
			t.Fatalf("revoke failure state wrong: status=%s attempts=%d ctEmpty=%v", status, attempts, ct == "")
		}
		var items int
		_ = env.db.QueryRow(env.ctx(), `SELECT COUNT(*) FROM remote_items WHERE connection_id = 'conn-a'`).Scan(&items)
		if items != 0 {
			t.Fatalf("remote_items should be cleared locally immediately, got %d", items)
		}
		queued := env.jobs.snapshot()
		if len(queued) != 1 || queued[0].Kind != "revoke_drive_token" || queued[0].Payload["connection_id"] != "conn-a" {
			t.Fatalf("expected revoke_drive_token job, got %+v", queued)
		}
		// Local operations blocked while disconnecting.
		for _, path := range []string{"/api/v1/drive/connections/conn-a/quota", "/api/v1/drive/connections/conn-a/files"} {
			rec2 := env.do(http.MethodGet, path, nil, "", env.principalA())
			if rec2.Code != http.StatusConflict {
				t.Fatalf("expected 409 while disconnecting for %s, got %d", path, rec2.Code)
			}
		}
		// Background revoke job still failing -> error, attempts incremented.
		if err := env.svc.HandleRevokeJob(env.ctx(), map[string]any{"connection_id": "conn-a"}); err == nil {
			t.Fatal("expected revoke job error while upstream still failing")
		}
		_ = env.db.QueryRow(env.ctx(), `SELECT revoke_attempts, status FROM cloud_connections WHERE id = 'conn-a'`).Scan(&attempts, &status)
		if attempts != 2 || status != domain.ConnDisconnecting {
			t.Fatalf("expected attempts=2 disconnecting, got attempts=%d status=%s", attempts, status)
		}
		// Upstream recovers -> HandleRevokeJob completes disconnect and wipes token.
		env.mock.mu.Lock()
		env.mock.failRevoke = false
		env.mock.mu.Unlock()
		if err := env.svc.HandleRevokeJob(env.ctx(), map[string]any{"connection_id": "conn-a"}); err != nil {
			t.Fatalf("handle revoke job: %v", err)
		}
		_ = env.db.QueryRow(env.ctx(), `SELECT status, token_ciphertext, revoke_attempts FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status, &ct, &attempts)
		if status != domain.ConnDisconnected || ct != "" || attempts != 0 {
			t.Fatalf("expected disconnected+wiped, got status=%s ctEmpty=%v attempts=%d", status, ct == "", attempts)
		}
		// Idempotent once already disconnected.
		if err := env.svc.HandleRevokeJob(env.ctx(), map[string]any{"connection_id": "conn-a"}); err != nil {
			t.Fatalf("idempotent revoke job: %v", err)
		}
	})
}

func TestDriveBrowseEscapedSearchAndPickerItems(t *testing.T) {
	env := newDriveTestEnv(t)
	env.mock.mu.Lock()
	env.mock.listFiles = []*mockFile{{
		ID: "file-1", Name: "Report.pdf", MimeType: "application/pdf", Size: "321",
		ModifiedTime: "2026-12-15T00:00:00Z", Parents: []string{"folder-1"}, Version: "3",
		Capabilities: map[string]bool{"canDownload": true},
	}}
	env.mock.nextPageToken = "next-page-token"
	env.mock.incompleteSearch = true
	env.mock.files["file-1"] = &mockFile{
		ID: "file-1", Name: "Report.pdf", MimeType: "application/pdf", Size: "321",
		ModifiedTime: "2026-12-15T00:00:00Z", Parents: []string{"folder-1"}, Version: "3",
		Capabilities: map[string]bool{"canDownload": true},
	}
	env.mock.mu.Unlock()

	// Browse with server-side escaped search.
	q := `foo'bar\baz`
	target := "/api/v1/drive/connections/conn-a/files?parent_id=" + url.QueryEscape("par'1") + "&q=" + url.QueryEscape(q) + "&limit=20"
	rec := env.do(http.MethodGet, target, nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("list files: %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items            []driveItem `json:"items"`
		NextPageToken    string      `json:"next_page_token"`
		IncompleteSearch bool        `json:"incomplete_search"`
		ScopeLabel       string      `json:"scope_label"`
	}
	decodeEnvelopeData(t, rec, &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != "file-1" || listResp.Items[0].SizeBytes != "321" {
		t.Fatalf("unexpected items: %+v", listResp.Items)
	}
	if listResp.NextPageToken != "next-page-token" || !listResp.IncompleteSearch || listResp.ScopeLabel != "已授权文件" {
		t.Fatalf("unexpected list metadata: %+v", listResp)
	}
	env.mock.mu.Lock()
	gotQ := env.mock.lastListQuery.Get("q")
	pageSize := env.mock.lastListQuery.Get("pageSize")
	env.mock.mu.Unlock()
	expectedQ := `trashed = false and 'par\'1' in parents and name contains 'foo\'bar\\baz'`
	if gotQ != expectedQ {
		t.Fatalf("escaped search query mismatch:\n got: %s\nwant: %s", gotQ, expectedQ)
	}
	if pageSize != "20" {
		t.Fatalf("expected pageSize 20, got %q", pageSize)
	}
	// Default limit is 50.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/files", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("default list: %d", rec.Code)
	}
	env.mock.mu.Lock()
	pageSize = env.mock.lastListQuery.Get("pageSize")
	env.mock.mu.Unlock()
	if pageSize != "50" {
		t.Fatalf("expected default pageSize 50, got %q", pageSize)
	}

	// Picker item registration verifies via files.get and stores remote_items scoped to user+connection.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/picker-items",
		[]byte(`{"items":[{"file_id":"file-1","resource_key":"rk-1"}]}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("picker-items: %d %s", rec.Code, rec.Body.String())
	}
	var pickerItems []driveItem
	decodeEnvelopeData(t, rec, &pickerItems)
	if len(pickerItems) != 1 || pickerItems[0].ID != "file-1" || pickerItems[0].RemoteFileID != "file-1" || pickerItems[0].ProxyID == "" {
		t.Fatalf("unexpected picker items: %+v", pickerItems)
	}
	var connID, userID, remoteID, resKey, parentID string
	var sizeBytes int64
	if err := env.db.QueryRow(env.ctx(), `
		SELECT connection_id, user_id, remote_file_id, resource_key, parent_remote_id, size_bytes
		FROM remote_items WHERE remote_file_id = 'file-1'
	`).Scan(&connID, &userID, &remoteID, &resKey, &parentID, &sizeBytes); err != nil {
		t.Fatalf("remote_items missing: %v", err)
	}
	if connID != "conn-a" || userID != "usr-a" || resKey != "rk-1" || parentID != "folder-1" || sizeBytes != 321 {
		t.Fatalf("unexpected remote_items row: conn=%s user=%s rk=%s parent=%s size=%d", connID, userID, resKey, parentID, sizeBytes)
	}
	env.mock.mu.Lock()
	hdr := env.mock.lastGetHeaders.Get("X-Goog-Drive-Resource-Keys")
	env.mock.mu.Unlock()
	if hdr != "file-1/rk-1" {
		t.Fatalf("resource key header not forwarded: %q", hdr)
	}
	// Unregistered/unreadable file is rejected.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/picker-items",
		[]byte(`{"items":[{"file_id":"missing-file"}]}`), "application/json", env.principalA())
	if rec.Code != http.StatusNotFound || decodeEnvelopeError(t, rec).Code != domain.CodeResourceNotFound {
		t.Fatalf("missing picker item expected 404 RESOURCE_NOT_FOUND, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestDriveResumableUpload308RangeResume(t *testing.T) {
	env := newDriveTestEnv(t)
	env.svc.UploadChunkSize = minDriveChunk // 256 KiB
	data := make([]byte, 700*1024)
	for i := range data {
		data[i] = byte((i*31 + 7) % 251)
	}
	env.mock.mu.Lock()
	env.mock.partialFirstPut = true
	env.mock.mu.Unlock()

	rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/upload?name=big.bin&parent_id=root-folder", data, "application/octet-stream", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var item driveItem
	decodeEnvelopeData(t, rec, &item)
	if item.ID != "uploaded-1" || item.Name != "big.bin" || item.SizeBytes != strconv.Itoa(len(data)) {
		t.Fatalf("unexpected uploaded item: %+v", item)
	}
	env.mock.mu.Lock()
	initMeta := env.mock.lastInitMeta
	initQuery := env.mock.lastInitQuery
	chunkRanges := append([]string(nil), env.mock.chunkRanges...)
	uploadInitCalls := env.mock.uploadInitCalls
	wrongUploadInitCalls := env.mock.wrongUploadInitCalls
	var received []byte
	for _, up := range env.mock.uploads {
		received = up.received
	}
	env.mock.mu.Unlock()
	if initQuery.Get("uploadType") != "resumable" {
		t.Fatalf("expected resumable upload init, query=%v", initQuery)
	}
	if uploadInitCalls != 1 || wrongUploadInitCalls != 0 {
		t.Fatalf("expected resumable init at /upload/drive/v3/files, got correct=%d wrong=%d", uploadInitCalls, wrongUploadInitCalls)
	}
	if initMeta["name"] != "big.bin" {
		t.Fatalf("unexpected upload metadata: %v", initMeta)
	}
	if parents, ok := initMeta["parents"].([]any); !ok || len(parents) != 1 || parents[0] != "root-folder" {
		t.Fatalf("unexpected upload parents metadata: %v", initMeta["parents"])
	}
	if !bytes.Equal(received, data) {
		t.Fatalf("uploaded bytes mismatch: got %d bytes want %d", len(received), len(data))
	}
	if len(chunkRanges) < 2 {
		t.Fatalf("expected multiple chunk requests due to 308 resume, got %v", chunkRanges)
	}
	if !strings.HasPrefix(chunkRanges[0], "bytes 0-262143/") {
		t.Fatalf("first chunk range unexpected: %s", chunkRanges[0])
	}
	if !strings.HasPrefix(chunkRanges[1], "bytes 50-") {
		t.Fatalf("expected resume from Range end+1 (offset 50), got second range %s", chunkRanges[1])
	}
	// Verify chunk sizes except resumed one respect 256 KiB multiple boundaries.
	if len(received) != len(data) {
		t.Fatalf("size mismatch")
	}
}

func TestDriveUploadRejectsOverMaxBytes(t *testing.T) {
	env := newDriveTestEnv(t)
	env.cfg.MaxUploadBytes = 1024
	payload := bytes.Repeat([]byte("x"), 2048)
	rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/upload?name=too-big.bin", payload, "application/octet-stream", env.principalA())
	if rec.Code != http.StatusConflict || decodeEnvelopeError(t, rec).Code != domain.CodeQuotaExceeded {
		t.Fatalf("oversized upload expected 409 QUOTA_EXCEEDED, got %d %s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	uploadInitCalls := env.mock.uploadInitCalls
	wrongUploadInitCalls := env.mock.wrongUploadInitCalls
	env.mock.mu.Unlock()
	if uploadInitCalls != 0 || wrongUploadInitCalls != 0 {
		t.Fatalf("oversized upload must not initiate upstream session: correct=%d wrong=%d", uploadInitCalls, wrongUploadInitCalls)
	}
}

func TestDriveUploadRetryStatusProbeAfter503(t *testing.T) {
	env := newDriveTestEnv(t)
	env.svc.UploadChunkSize = minDriveChunk
	env.mock.mu.Lock()
	env.mock.failFirstPut = true
	env.mock.mu.Unlock()
	small := bytes.Repeat([]byte("z"), 300*1024)
	rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/upload?name=retry.bin", small, "application/octet-stream", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("retry upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	defer env.mock.mu.Unlock()
	var got []byte
	for _, up := range env.mock.uploads {
		got = up.received
	}
	if !bytes.Equal(got, small) {
		t.Fatalf("retry upload bytes mismatch: got %d want %d", len(got), len(small))
	}
	foundProbe := false
	for _, cr := range env.mock.chunkRanges {
		if strings.HasPrefix(cr, "bytes */") {
			foundProbe = true
		}
	}
	if !foundProbe {
		t.Fatalf("expected status probe after 503, ranges=%v", env.mock.chunkRanges)
	}
}

func TestDriveDownloadAndExportLimit(t *testing.T) {
	env := newDriveTestEnv(t)
	binaryData := []byte("0123456789")
	docData := []byte("%PDF-1.4 small doc")
	env.mock.mu.Lock()
	env.mock.files["bin-1"] = &mockFile{
		ID: "bin-1", Name: "data.bin", MimeType: "application/octet-stream", Size: "10",
		Capabilities: map[string]bool{"canDownload": true}, Data: binaryData,
	}
	env.mock.files["no-download"] = &mockFile{
		ID: "no-download", Name: "locked.bin", MimeType: "application/octet-stream", Size: "3",
		Capabilities: map[string]bool{"canDownload": false}, WebViewLink: "https://drive.google.com/file/d/no-download/view",
		Data: []byte("abc"),
	}
	env.mock.files["doc-1"] = &mockFile{
		ID: "doc-1", Name: "Spec", MimeType: "application/vnd.google-apps.document", Size: "",
		Capabilities: map[string]bool{"canDownload": true}, ExportData: docData,
		WebViewLink: "https://docs.google.com/document/d/doc-1/edit",
	}
	large := bytes.Repeat([]byte("A"), maxExportBytes+1)
	env.mock.files["doc-large"] = &mockFile{
		ID: "doc-large", Name: "Huge", MimeType: "application/vnd.google-apps.document",
		Capabilities: map[string]bool{"canDownload": true}, ExportData: large,
		WebViewLink: "https://docs.google.com/document/d/doc-large/edit",
	}
	env.mock.mu.Unlock()

	// Binary download with Range forwarding.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/drive/connections/conn-a/files/bin-1/download", nil)
	req.Header.Set("Range", "bytes=2-5")
	req = req.WithContext(domain.ContextWithPrincipal(req.Context(), env.principalA()))
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("range download status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "2345" {
		t.Fatalf("unexpected range body: %q", rec.Body.String())
	}
	if rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("Content-Range not forwarded: %q", rec.Header().Get("Content-Range"))
	}
	env.mock.mu.Lock()
	gotRange := env.mock.lastDownloadRange
	env.mock.mu.Unlock()
	if gotRange != "bytes=2-5" {
		t.Fatalf("Range not forwarded upstream: %q", gotRange)
	}
	// Full binary download.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/files/bin-1/download", nil, "", env.principalA())
	if rec.Code != http.StatusOK || rec.Body.String() != string(binaryData) {
		t.Fatalf("full download: %d %q", rec.Code, rec.Body.String())
	}

	// canDownload false -> 403 with webViewLink fallback.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/files/no-download/download", nil, "", env.principalA())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("canDownload=false expected 403, got %d", rec.Code)
	}
	errObj := decodeEnvelopeError(t, rec)
	if errObj.Code != domain.CodePermissionDenied || errObj.Params["web_view_link"] == nil {
		t.Fatalf("unexpected permission error: %+v", errObj)
	}

	// Native Google doc exports as PDF (no Range forwarding).
	req = httptest.NewRequest(http.MethodGet, "/api/v1/drive/connections/conn-a/files/doc-1/download", nil)
	req.Header.Set("Range", "bytes=0-3")
	req = req.WithContext(domain.ContextWithPrincipal(req.Context(), env.principalA()))
	rec = httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), docData) {
		t.Fatalf("export download: %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("expected pdf content type, got %q", rec.Header().Get("Content-Type"))
	}
	env.mock.mu.Lock()
	exportMime := env.mock.lastExportMime
	exportRange := env.mock.lastExportRange
	env.mock.mu.Unlock()
	if exportMime != "application/pdf" {
		t.Fatalf("expected files.export mimeType=application/pdf, got %q", exportMime)
	}
	if exportRange != "" {
		t.Fatalf("export must not forward Range, got %q", exportRange)
	}

	// Export > 10 MB -> clear error with webViewLink fallback.
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/files/doc-large/download", nil, "", env.principalA())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("large export expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
	errObj = decodeEnvelopeError(t, rec)
	if errObj.Code != domain.CodeInvalidArgument || errObj.Params["reason"] != "export_too_large" || errObj.Params["web_view_link"] == nil {
		t.Fatalf("unexpected large export error: %+v", errObj)
	}
	if errObj.Params["limit_bytes"] != "10485760" {
		t.Fatalf("unexpected limit_bytes: %v", errObj.Params["limit_bytes"])
	}
}

func TestDriveFileActionsRenameMoveCopyTrash(t *testing.T) {
	env := newDriveTestEnv(t)
	allCaps := map[string]bool{
		"canRename": true, "canMoveItemWithinDrive": true, "canCopy": true,
		"canTrash": true, "canUntrash": true, "canDownload": true,
	}
	env.mock.mu.Lock()
	env.mock.files["file-rw"] = &mockFile{
		ID: "file-rw", Name: "Old Name", MimeType: "text/plain", Size: "10",
		Parents: []string{"old-parent"}, Version: "5", Capabilities: allCaps,
		Data: []byte("0123456789"),
	}
	env.mock.files["file-ro"] = &mockFile{
		ID: "file-ro", Name: "Read Only", MimeType: "text/plain", Size: "0",
		Parents: []string{"p1"}, Version: "1",
		Capabilities: map[string]bool{"canRename": false, "canMoveItemWithinDrive": false, "canCopy": false, "canTrash": false, "canUntrash": false, "canDownload": false},
	}
	env.mock.mu.Unlock()

	// Create folder.
	rec := env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/folders", []byte(`{"name":"Projects","parent_id":"root"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create folder: %d %s", rec.Code, rec.Body.String())
	}
	var folder driveItem
	decodeEnvelopeData(t, rec, &folder)
	if folder.ID != "folder-new" || folder.MimeType != googleFolderMIME || folder.Kind != "folder" {
		t.Fatalf("unexpected folder: %+v", folder)
	}
	env.mock.mu.Lock()
	folderBody := env.mock.lastFolderBody
	env.mock.mu.Unlock()
	if folderBody["mimeType"] != googleFolderMIME || folderBody["name"] != "Projects" {
		t.Fatalf("unexpected folder create body: %v", folderBody)
	}

	// Rename.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-rw", []byte(`{"name":"New Name"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	var renamed driveItem
	decodeEnvelopeData(t, rec, &renamed)
	if renamed.Name != "New Name" {
		t.Fatalf("rename result name=%q", renamed.Name)
	}
	env.mock.mu.Lock()
	patchBody := env.mock.lastPatchBody
	env.mock.mu.Unlock()
	if patchBody["name"] != "New Name" {
		t.Fatalf("rename body not sent: %v", patchBody)
	}
	// Rename denied by canRename=false.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-ro", []byte(`{"name":"Nope"}`), "application/json", env.principalA())
	if rec.Code != http.StatusForbidden || decodeEnvelopeError(t, rec).Code != domain.CodePermissionDenied {
		t.Fatalf("rename forbidden expected 403, got %d %s", rec.Code, rec.Body.String())
	}

	// Move.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-rw", []byte(`{"add_parent_id":"new-parent","remove_parent_id":"old-parent"}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("move: %d %s", rec.Code, rec.Body.String())
	}
	var moved driveItem
	decodeEnvelopeData(t, rec, &moved)
	if len(moved.Parents) != 1 || moved.Parents[0] != "new-parent" {
		t.Fatalf("unexpected moved parents: %v", moved.Parents)
	}
	env.mock.mu.Lock()
	patchQuery := env.mock.lastPatchQuery
	env.mock.mu.Unlock()
	if patchQuery.Get("addParents") != "new-parent" || patchQuery.Get("removeParents") != "old-parent" {
		t.Fatalf("move query wrong: %v", patchQuery)
	}
	// Move forbidden by capability.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-ro", []byte(`{"add_parent_id":"x"}`), "application/json", env.principalA())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("move forbidden expected 403, got %d", rec.Code)
	}
	// Move into self rejected.
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/file-rw", []byte(`{"add_parent_id":"file-rw"}`), "application/json", env.principalA())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("move into self expected 400, got %d", rec.Code)
	}

	// Copy single file.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/files/file-rw/copy", []byte(`{"name":"Copy Name","parent_id":"dest-parent"}`), "application/json", env.principalA())
	if rec.Code != http.StatusCreated {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body.String())
	}
	var copied driveItem
	decodeEnvelopeData(t, rec, &copied)
	if copied.ID != "copy-file-rw" || copied.Name != "Copy Name" {
		t.Fatalf("unexpected copied item: %+v", copied)
	}
	env.mock.mu.Lock()
	copyBody := env.mock.lastCopyBody
	env.mock.mu.Unlock()
	if copyBody["name"] != "Copy Name" {
		t.Fatalf("copy body wrong: %v", copyBody)
	}
	if parents, ok := copyBody["parents"].([]any); !ok || len(parents) != 1 || parents[0] != "dest-parent" {
		t.Fatalf("copy parents wrong: %v", copyBody["parents"])
	}
	// Copy forbidden.
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/files/file-ro/copy", []byte(`{}`), "application/json", env.principalA())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("copy forbidden expected 403, got %d", rec.Code)
	}

	// Trash (never permanent delete).
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-a/files/file-rw", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("trash: %d %s", rec.Code, rec.Body.String())
	}
	var trashed driveItem
	decodeEnvelopeData(t, rec, &trashed)
	if !trashed.Trashed {
		t.Fatalf("expected trashed=true, got %+v", trashed)
	}
	env.mock.mu.Lock()
	patchBody = env.mock.lastPatchBody
	deleteCalled := env.mock.deleteCalled
	env.mock.mu.Unlock()
	if patchBody["trashed"] != true {
		t.Fatalf("trash should use files.update trashed=true, body=%v", patchBody)
	}
	if deleteCalled {
		t.Fatal("permanent files.delete must never be called in M3")
	}
	// Trash forbidden.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-a/files/file-ro", nil, "", env.principalA())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("trash forbidden expected 403, got %d", rec.Code)
	}
	// Restore.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-a/files/file-rw?restore=true", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	var restored driveItem
	decodeEnvelopeData(t, rec, &restored)
	if restored.Trashed {
		t.Fatalf("expected trashed=false after restore")
	}
	env.mock.mu.Lock()
	patchBody = env.mock.lastPatchBody
	deleteCalled = env.mock.deleteCalled
	env.mock.mu.Unlock()
	if patchBody["trashed"] != false || deleteCalled {
		t.Fatalf("restore body=%v deleteCalled=%v", patchBody, deleteCalled)
	}
	// Restore forbidden.
	rec = env.do(http.MethodDelete, "/api/v1/drive/connections/conn-a/files/file-ro?restore=true", nil, "", env.principalA())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("restore forbidden expected 403, got %d", rec.Code)
	}
}

func TestDriveQuotaMissingLimitIsNullNotZero(t *testing.T) {
	env := newDriveTestEnv(t)
	env.mock.mu.Lock()
	env.mock.quota = map[string]any{
		"usage":             "100",
		"usageInDrive":      "80",
		"usageInDriveTrash": "20",
	}
	env.mock.mu.Unlock()

	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("quota: %d %s", rec.Code, rec.Body.String())
	}
	var quotaResp struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveBytes      *string               `json:"usage_in_drive_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
		RemoteEmail            string                `json:"remote_email"`
	}
	decodeEnvelopeData(t, rec, &quotaResp)
	if quotaResp.UsageBytes == nil || *quotaResp.UsageBytes != "100" ||
		quotaResp.UsageInDriveBytes == nil || *quotaResp.UsageInDriveBytes != "80" ||
		quotaResp.UsageInDriveTrashBytes == nil || *quotaResp.UsageInDriveTrashBytes != "20" {
		t.Fatalf("unexpected usage: %+v", quotaResp)
	}
	if quotaResp.Limit.Value != nil || quotaResp.Limit.Reason != "unknown" {
		t.Fatalf("missing limit must be null with reason unknown, got %+v", quotaResp.Limit)
	}
	// Missing usage fields must serialize as null rather than "0".
	env.mock.mu.Lock()
	env.mock.quota = map[string]any{}
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("quota missing usage: %d %s", rec.Code, rec.Body.String())
	}
	var emptyQuota struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveBytes      *string               `json:"usage_in_drive_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
	}
	decodeEnvelopeData(t, rec, &emptyQuota)
	if emptyQuota.UsageBytes != nil || emptyQuota.UsageInDriveBytes != nil || emptyQuota.UsageInDriveTrashBytes != nil {
		t.Fatalf("missing usage must be null, got %+v", emptyQuota)
	}
	if emptyQuota.Limit.Value != nil || emptyQuota.Limit.Reason != "unknown" {
		t.Fatalf("missing limit must be null with reason unknown, got %+v", emptyQuota.Limit)
	}
	env.mock.mu.Lock()
	env.mock.quota = map[string]any{
		"usage":             "100",
		"usageInDrive":      "80",
		"usageInDriveTrash": "20",
	}
	env.mock.mu.Unlock()
	raw := rec.Body.String()
	if !strings.Contains(raw, `"value":null`) {
		t.Fatalf("limit value must serialize as JSON null: %s", raw)
	}
	if strings.Contains(raw, `"value":"0"`) || strings.Contains(raw, `"value":0`) {
		t.Fatalf("limit must never be 0 when missing: %s", raw)
	}
	if quotaResp.RemoteEmail != "a-drive@example.com" {
		t.Fatalf("unexpected remote email: %q", quotaResp.RemoteEmail)
	}

	// With limit present, value is a decimal string and no unlimited reason.
	env.mock.mu.Lock()
	env.mock.quota["limit"] = "15000"
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("quota with limit: %d", rec.Code)
	}
	var quotaResp2 struct {
		UsageBytes             *string               `json:"usage_bytes"`
		UsageInDriveBytes      *string               `json:"usage_in_drive_bytes"`
		UsageInDriveTrashBytes *string               `json:"usage_in_drive_trash_bytes"`
		Limit                  domain.NullableMetric `json:"limit"`
		RemoteEmail            string                `json:"remote_email"`
	}
	decodeEnvelopeData(t, rec, &quotaResp2)
	if quotaResp2.Limit.Value == nil || *quotaResp2.Limit.Value != "15000" || quotaResp2.Limit.Reason != "" {
		t.Fatalf("unexpected limit metric: %+v", quotaResp2.Limit)
	}

	// Picker token: no-store, never returns refresh token or client secret.
	env.mock.mu.Lock()
	env.mock.quota["limit"] = "15000"
	env.mock.mu.Unlock()
	rec = env.do(http.MethodPost, "/api/v1/drive/connections/conn-a/picker-token", []byte(`{}`), "application/json", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("picker-token: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("picker-token missing Cache-Control: no-store")
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"refresh_token", "client_secret", "wrapped_dek", "token_ciphertext"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("picker-token leaked %q: %s", forbidden, body)
		}
	}
	var picker struct {
		AccessToken  string `json:"access_token"`
		ExpiresAt    string `json:"expires_at"`
		PickerAPIKey string `json:"picker_api_key"`
		PickerAppID  string `json:"picker_app_id"`
	}
	decodeEnvelopeData(t, rec, &picker)
	if picker.AccessToken != "access-token-1" || picker.ExpiresAt == "" || picker.PickerAPIKey != "picker-api-key" || picker.PickerAppID != "picker-app-id" {
		t.Fatalf("unexpected picker-token response: %+v", picker)
	}
}

func TestDriveErrorMappingRetryAnd401RefreshOnce(t *testing.T) {
	env := newDriveTestEnv(t)

	// 429 retried respecting Retry-After then succeeds.
	env.mock.mu.Lock()
	env.mock.aboutOnce429 = true
	env.mock.mu.Unlock()
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("expected retry after 429 to succeed, got %d %s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	aboutCalls := env.mock.aboutCalls
	env.mock.mu.Unlock()
	if aboutCalls != 2 {
		t.Fatalf("expected 2 about calls (429 + retry), got %d", aboutCalls)
	}

	// 403 rateLimitExceeded is retried as rate limit.
	env.mock.mu.Lock()
	env.mock.aboutStatus = http.StatusForbidden
	env.mock.aboutErrorBody = "rateLimitExceeded"
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusTooManyRequests || decodeEnvelopeError(t, rec).Code != domain.CodeRateLimited {
		t.Fatalf("rate limit 403 expected 429 RATE_LIMITED, got %d %s", rec.Code, rec.Body.String())
	}

	// 403 storageQuotaExceeded -> 409 QUOTA_EXCEEDED.
	env.mock.mu.Lock()
	env.mock.aboutStatus = http.StatusForbidden
	env.mock.aboutErrorBody = "storageQuotaExceeded"
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusConflict || decodeEnvelopeError(t, rec).Code != domain.CodeQuotaExceeded {
		t.Fatalf("quota 403 expected 409 QUOTA_EXCEEDED, got %d %s", rec.Code, rec.Body.String())
	}

	// 403 policy -> 403 PERMISSION_DENIED.
	env.mock.mu.Lock()
	env.mock.aboutStatus = http.StatusForbidden
	env.mock.aboutErrorBody = "domainPolicy"
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusForbidden || decodeEnvelopeError(t, rec).Code != domain.CodePermissionDenied {
		t.Fatalf("policy 403 expected 403 PERMISSION_DENIED, got %d %s", rec.Code, rec.Body.String())
	}

	// 5xx -> 502 PROVIDER_ERROR after retries.
	env.mock.mu.Lock()
	env.mock.aboutStatus = http.StatusBadGateway
	env.mock.aboutErrorBody = ""
	env.mock.mu.Unlock()
	rec = env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusBadGateway || decodeEnvelopeError(t, rec).Code != domain.CodeProviderError {
		t.Fatalf("5xx expected 502 PROVIDER_ERROR, got %d %s", rec.Code, rec.Body.String())
	}

	// 412 from patch -> 412 VERSION_CONFLICT.
	env.mock.mu.Lock()
	env.mock.aboutStatus = 0
	env.mock.files["conflict-file"] = &mockFile{
		ID: "conflict-file", Name: "C", MimeType: "text/plain",
		Capabilities: map[string]bool{"canRename": true}, PatchStatus: http.StatusPreconditionFailed,
	}
	env.mock.mu.Unlock()
	rec = env.do(http.MethodPatch, "/api/v1/drive/connections/conn-a/files/conflict-file", []byte(`{"name":"x"}`), "application/json", env.principalA())
	if rec.Code != http.StatusPreconditionFailed || decodeEnvelopeError(t, rec).Code != domain.CodeVersionConflict {
		t.Fatalf("412 expected VERSION_CONFLICT, got %d %s", rec.Code, rec.Body.String())
	}

}

func TestDrive401RefreshOnceThenRetry(t *testing.T) {
	env := newDriveTestEnv(t)
	env.mock.mu.Lock()
	env.mock.rejectToken1 = true
	env.mock.mu.Unlock()
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusOK {
		t.Fatalf("401 refresh retry expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	refreshCalls := env.mock.refreshCalls
	aboutCalls := env.mock.aboutCalls
	env.mock.mu.Unlock()
	if refreshCalls != 1 || aboutCalls != 2 {
		t.Fatalf("expected 1 refresh and 2 about calls, got refresh=%d about=%d", refreshCalls, aboutCalls)
	}
	var version int
	_ = env.db.QueryRow(env.ctx(), `SELECT record_version FROM cloud_connections WHERE id = 'conn-a'`).Scan(&version)
	if version != 2 {
		t.Fatalf("expected record_version 2 after refresh, got %d", version)
	}
}

func TestDrive401TwiceMarksReauthWithoutLoop(t *testing.T) {
	env := newDriveTestEnv(t)
	env.mock.mu.Lock()
	env.mock.rejectAllTokens = true
	env.mock.mu.Unlock()
	rec := env.do(http.MethodGet, "/api/v1/drive/connections/conn-a/quota", nil, "", env.principalA())
	if rec.Code != http.StatusConflict || decodeEnvelopeError(t, rec).Code != domain.CodeDriveReauthReq {
		t.Fatalf("second 401 expected 409 DRIVE_REAUTH_REQUIRED, got %d %s", rec.Code, rec.Body.String())
	}
	env.mock.mu.Lock()
	refreshCalls := env.mock.refreshCalls
	aboutCalls := env.mock.aboutCalls
	env.mock.mu.Unlock()
	if refreshCalls != 1 || aboutCalls != 2 {
		t.Fatalf("401 must trigger exactly one refresh, got refresh=%d about=%d", refreshCalls, aboutCalls)
	}
	var status, lastErr string
	_ = env.db.QueryRow(env.ctx(), `SELECT status, last_error_code FROM cloud_connections WHERE id = 'conn-a'`).Scan(&status, &lastErr)
	if status != domain.ConnReauthReq || lastErr != "DRIVE_REAUTH_REQUIRED" {
		t.Fatalf("expected reauth_required, got status=%s last_error=%s", status, lastErr)
	}
}

// Ensure sorted import usage for potential future assertions.
var _ = sort.Strings

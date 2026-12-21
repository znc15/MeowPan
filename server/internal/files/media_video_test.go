package files_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/files"
	"github.com/meowpan/server/internal/jobs"
	"github.com/meowpan/server/internal/storage"
)

const mockFFmpegSource = `package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type invocation struct {
	Args           []string ` + "`json:\"args\"`" + `
	Seek           string   ` + "`json:\"seek\"`" + `
	Input          string   ` + "`json:\"input\"`" + `
	HeadStatus     int      ` + "`json:\"head_status,omitempty\"`" + `
	AcceptRanges   string   ` + "`json:\"accept_ranges,omitempty\"`" + `
	RangeStatuses  []int    ` + "`json:\"range_statuses,omitempty\"`" + `
	RangeLengths   []int    ` + "`json:\"range_lengths,omitempty\"`" + `
	BadPathStatus  int      ` + "`json:\"bad_path_status,omitempty\"`" + `
	PostStatus     int      ` + "`json:\"post_status,omitempty\"`" + `
	LocalReadBytes int      ` + "`json:\"local_read_bytes,omitempty\"`" + `
}

func makePNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*7 + y*3) % 256),
				G: uint8((x*5 + y*11) % 256),
				B: uint8((x*13 + y*17) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func appendLog(path string, inv invocation) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(inv)
	_, _ = f.Write(append(b, '\n'))
}

func main() {
	args := os.Args[1:]
	inv := invocation{Args: args}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-ss" {
			inv.Seek = args[i+1]
		}
		if args[i] == "-i" {
			inv.Input = args[i+1]
		}
	}

	mode := os.Getenv("FAKE_FFMPEG_MODE")
	logPath := os.Getenv("FAKE_FFMPEG_LOG")

	if strings.HasPrefix(inv.Input, "http://") {
		client := &http.Client{Timeout: 5 * time.Second}
		if req, err := http.NewRequest(http.MethodHead, inv.Input, nil); err == nil {
			if resp, err := client.Do(req); err == nil {
				inv.HeadStatus = resp.StatusCode
				inv.AcceptRanges = resp.Header.Get("Accept-Ranges")
				_ = resp.Body.Close()
			}
		}
		for _, rng := range []string{"bytes=0-63", "bytes=1024-2047"} {
			req, err := http.NewRequest(http.MethodGet, inv.Input, nil)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				appendLog(logPath, inv)
				os.Exit(2)
			}
			req.Header.Set("Range", rng)
			resp, err := client.Do(req)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				appendLog(logPath, inv)
				os.Exit(2)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			inv.RangeStatuses = append(inv.RangeStatuses, resp.StatusCode)
			inv.RangeLengths = append(inv.RangeLengths, len(body))
		}
		// Verify proxy rejects unauthorized path and non-GET/HEAD method.
		if idx := strings.LastIndex(inv.Input, "/"); idx > 0 {
			if resp, err := client.Get(inv.Input[:idx] + "/wrong-path"); err == nil {
				inv.BadPathStatus = resp.StatusCode
				_ = resp.Body.Close()
			}
		}
		if req, err := http.NewRequest(http.MethodPost, inv.Input, nil); err == nil {
			if resp, err := client.Do(req); err == nil {
				inv.PostStatus = resp.StatusCode
				_ = resp.Body.Close()
			}
		}
	} else if inv.Input != "" {
		f, err := os.Open(inv.Input)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			appendLog(logPath, inv)
			os.Exit(2)
		}
		var buf [128]byte
		n, _ := f.Read(buf[:])
		_ = f.Close()
		inv.LocalReadBytes = n
	}

	appendLog(logPath, inv)

	switch mode {
	case "fail_all":
		os.Exit(1)
	case "fallback_ss0":
		if inv.Seek != "0" {
			// Produce no output for non-zero seek so caller must retry -ss 0.
			os.Exit(0)
		}
	}

	_, _ = os.Stdout.Write(makePNG(640, 360))
}
`

type mockFFmpegInvocation struct {
	Args           []string `json:"args"`
	Seek           string   `json:"seek"`
	Input          string   `json:"input"`
	HeadStatus     int      `json:"head_status"`
	AcceptRanges   string   `json:"accept_ranges"`
	RangeStatuses  []int    `json:"range_statuses"`
	RangeLengths   []int    `json:"range_lengths"`
	BadPathStatus  int      `json:"bad_path_status"`
	PostStatus     int      `json:"post_status"`
	LocalReadBytes int      `json:"local_read_bytes"`
}

var (
	mockFFmpegOnce sync.Once
	mockFFmpegDir  string
	mockFFmpegPath string
	mockFFmpegErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if mockFFmpegDir != "" {
		_ = os.RemoveAll(mockFFmpegDir)
	}
	os.Exit(code)
}

func buildMockFFmpegBinary(t *testing.T) string {
	t.Helper()
	mockFFmpegOnce.Do(func() {
		dir, err := os.MkdirTemp("", "meowpan-mock-ffmpeg-*")
		if err != nil {
			mockFFmpegErr = err
			return
		}
		mockFFmpegDir = dir
		srcPath := filepath.Join(dir, "main.go")
		if err := os.WriteFile(srcPath, []byte(mockFFmpegSource), 0o600); err != nil {
			mockFFmpegErr = err
			return
		}
		binName := "mock-ffmpeg"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		binPath := filepath.Join(dir, binName)
		cmd := exec.Command("go", "build", "-o", binPath, srcPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			mockFFmpegErr = fmt.Errorf("build mock ffmpeg: %w: %s", err, string(out))
			return
		}
		mockFFmpegPath = binPath
	})
	if mockFFmpegErr != nil {
		t.Fatalf("prepare mock ffmpeg binary: %v", mockFFmpegErr)
	}
	return mockFFmpegPath
}

func readMockInvocations(t *testing.T, logPath string) []mockFFmpegInvocation {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read mock ffmpeg log: %v", err)
	}
	var out []mockFFmpegInvocation
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var inv mockFFmpegInvocation
		if err := json.Unmarshal([]byte(line), &inv); err != nil {
			t.Fatalf("unmarshal invocation %q: %v", line, err)
		}
		out = append(out, inv)
	}
	return out
}

type videoTestEnv struct {
	t    *testing.T
	cfg  *config.Config
	d    *db.DB
	s    *files.Service
	mux  *http.ServeMux
	auth *auth.Service
}

func newVideoTestEnv(t *testing.T, ffmpegPath string, wrapReg func(*storage.Registry) domain.StorageRegistry) *videoTestEnv {
	t.Helper()
	cfg := &config.Config{
		DataDir:        t.TempDir(),
		BaseURL:        "http://host.test",
		MaxUploadBytes: 1 << 30,
		SessionSecret:  []byte("video-thumb-test-secret"),
		FFmpegPath:     ffmpegPath,
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.SeedDefaults(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err := d.Exec(ctx, `INSERT INTO users(id,email,name,group_id,created_at,updated_at,quota_limit_bytes) VALUES('alice','alice@example.test','alice','grp-user',?,?,?)`, now, now, 1<<30); err != nil {
		t.Fatal(err)
	}
	a := auth.NewService(d, cfg)
	baseReg := storage.NewRegistry(d, cfg)
	var reg domain.StorageRegistry = baseReg
	if wrapReg != nil {
		reg = wrapReg(baseReg)
	}
	runner := jobs.NewRunner(d, reg, nil)
	s := files.NewService(d, cfg, a, reg, runner)
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	return &videoTestEnv{t: t, cfg: cfg, d: d, s: s, mux: mux, auth: a}
}

func (e *videoTestEnv) put(name, mime string, data []byte) string {
	e.t.Helper()
	id, err := e.s.StoreStream(e.t.Context(), files.StreamWrite{
		User:   "alice",
		Parent: "root",
		Name:   name,
		Mime:   mime,
		Source: "upload",
		Size:   int64(len(data)),
	}, bytes.NewReader(data))
	if err != nil {
		e.t.Fatalf("StoreStream(%s): %v", name, err)
	}
	return id
}

func (e *videoTestEnv) call(method, endpoint string, wantStatus int, headers ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+endpoint, nil)
	login := httptest.NewRecorder()
	_, csrf, err := e.auth.CreateSessionForUser(e.t.Context(), login, r, "alice", false)
	if err != nil {
		e.t.Fatal(err)
	}
	r.Header.Set("X-CSRF-Token", csrf)
	for _, c := range login.Result().Cookies() {
		r.AddCookie(c)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != wantStatus {
		e.t.Fatalf("%s %s: status=%d want=%d body=%s", method, endpoint, w.Code, wantStatus, w.Body.String())
	}
	return w
}

func buildSyntheticVideoMP4(width, height int, durationMs uint32, cover []byte) []byte {
	atom := func(kind string, payload []byte) []byte {
		hdr := make([]byte, 8)
		binary.BigEndian.PutUint32(hdr[0:4], uint32(8+len(payload)))
		copy(hdr[4:8], kind)
		return append(hdr, payload...)
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000)
	binary.BigEndian.PutUint32(mvhd[16:20], durationMs)

	tkhd := make([]byte, 84)
	binary.BigEndian.PutUint16(tkhd[76:78], uint16(width))
	binary.BigEndian.PutUint16(tkhd[80:82], uint16(height))

	var moovBody bytes.Buffer
	moovBody.Write(atom("mvhd", mvhd))
	moovBody.Write(atom("trak", atom("tkhd", tkhd)))
	if len(cover) > 0 {
		dataPayload := make([]byte, 8+len(cover))
		binary.BigEndian.PutUint32(dataPayload[0:4], 13)
		copy(dataPayload[8:], cover)
		ilst := atom("covr", atom("data", dataPayload))
		meta := append([]byte{0, 0, 0, 0}, atom("ilst", ilst)...)
		moovBody.Write(atom("udta", atom("meta", meta)))
	}

	var out bytes.Buffer
	out.Write(atom("ftyp", []byte("isom0000")))
	out.Write(atom("mdat", bytes.Repeat([]byte{0x5A}, 4096)))
	out.Write(atom("moov", moovBody.Bytes()))
	return out.Bytes()
}

type rangeCall struct {
	Key    string
	Offset int64
	Length int64
}

// memoryRangeDriver implements domain.StorageDriver without LocalObjectPath so
// video thumbnail generation exercises the loopback HTTP Range proxy path.
type memoryRangeDriver struct {
	mu      sync.Mutex
	objects map[string][]byte
	ranges  []rangeCall
}

func newMemoryRangeDriver() *memoryRangeDriver {
	return &memoryRangeDriver{objects: make(map[string][]byte)}
}

func (d *memoryRangeDriver) Kind() string { return "s3" }

func (d *memoryRangeDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Range: true, StreamRead: true, Delete: true, Probe: true}
}

func (d *memoryRangeDriver) InitMultipart(context.Context, string, string) (string, error) {
	return "", errors.New("not implemented")
}

func (d *memoryRangeDriver) PutPart(context.Context, string, string, int, io.Reader, int64) (string, string, int64, error) {
	return "", "", 0, errors.New("not implemented")
}

func (d *memoryRangeDriver) CompleteMultipart(context.Context, string, string, []domain.CompletedPart) (*domain.ObjectMeta, error) {
	return nil, errors.New("not implemented")
}

func (d *memoryRangeDriver) AbortMultipart(context.Context, string, string) error { return nil }

func (d *memoryRangeDriver) PutObject(_ context.Context, key, _ string, r io.Reader, _ int64) (*domain.ObjectMeta, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])
	d.mu.Lock()
	d.objects[key] = raw
	d.mu.Unlock()
	return &domain.ObjectMeta{
		StorageKey: key,
		SizeBytes:  int64(len(raw)),
		ETag:       `"` + shaHex[:32] + `"`,
		SHA256:     shaHex,
	}, nil
}

func (d *memoryRangeDriver) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
	}
	d.mu.Lock()
	data, ok := d.objects[key]
	if ok {
		d.ranges = append(d.ranges, rangeCall{Key: key, Offset: offset, Length: length})
	}
	d.mu.Unlock()
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	total := int64(len(data))
	if offset < 0 || offset > total {
		return nil, 0, errors.New("range out of bounds")
	}
	end := total
	if length > 0 && offset+length < end {
		end = offset + length
	}
	return io.NopCloser(bytes.NewReader(data[offset:end])), total, nil
}

func (d *memoryRangeDriver) CopyObject(context.Context, string, string) (*domain.ObjectMeta, error) {
	return nil, errors.New("not implemented")
}

func (d *memoryRangeDriver) DeleteObject(_ context.Context, key string) error {
	d.mu.Lock()
	delete(d.objects, key)
	d.mu.Unlock()
	return nil
}

func (d *memoryRangeDriver) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", errors.New("not supported")
}

func (d *memoryRangeDriver) Probe(context.Context) (int64, error) { return 1, nil }

func (d *memoryRangeDriver) recordedRanges() []rangeCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]rangeCall(nil), d.ranges...)
}

type overrideRegistry struct {
	*storage.Registry
	driver domain.StorageDriver
}

func (r *overrideRegistry) DriverForIO(context.Context, string) (domain.StorageDriver, *domain.APIError) {
	return r.driver, nil
}

func (r *overrideRegistry) DriverForPolicy(ctx context.Context, policyID string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	_, info, ae := r.Registry.DriverForPolicy(ctx, policyID)
	if ae != nil {
		return nil, nil, ae
	}
	return r.driver, info, nil
}

func TestVideoThumbnailLocalFastPathAndCaching(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	logPath := filepath.Join(t.TempDir(), "invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "normal")

	env := newVideoTestEnv(t, ffmpegBin, nil)
	if _, err := env.d.Exec(t.Context(), `UPDATE storage_policies SET options_json=?`, `{"thumb_enabled":true,"thumb_max_size":200,"thumb_quality":72}`); err != nil {
		t.Fatal(err)
	}

	// 1. Local MP4 uses direct filesystem path, honors policy thumb_max_size/thumb_quality, caches & serves 304.
	mp4Bytes := buildSyntheticVideoMP4(1920, 1080, 45000, nil)
	id := env.put("demo.mp4", "video/mp4", mp4Bytes)

	first := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusOK)
	if ct := first.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("Content-Type = %q, want image/jpeg", ct)
	}
	etag := first.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"thumb-`) {
		t.Fatalf("unexpected ETag = %q", etag)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(first.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumbnail jpeg: %v", err)
	}
	if cfg.Width != 200 || cfg.Height != 112 {
		t.Fatalf("thumbnail dims = %dx%d, want 200x112 (from 640x360 with thumb_max_size=200)", cfg.Width, cfg.Height)
	}

	invs := readMockInvocations(t, logPath)
	if len(invs) != 1 {
		t.Fatalf("expected 1 ffmpeg invocation, got %d", len(invs))
	}
	if strings.HasPrefix(invs[0].Input, "http://") || !filepath.IsAbs(invs[0].Input) {
		t.Fatalf("expected direct local absolute path, got %q", invs[0].Input)
	}
	if invs[0].LocalReadBytes == 0 {
		t.Fatalf("mock ffmpeg failed to read local object file %q", invs[0].Input)
	}
	if invs[0].Seek != "3" {
		t.Fatalf("expected smart seek -ss 3 for 45s video, got %q", invs[0].Seek)
	}
	joinedArgs := strings.Join(invs[0].Args, " ")
	for _, want := range []string{"-hide_banner", "-loglevel error", "-nostdin", "-protocol_whitelist file,http,tcp,pipe", "-frames:v 1", "-an", "-sn", "-dn"} {
		if !strings.Contains(joinedArgs, want) {
			t.Fatalf("ffmpeg args missing %q: %v", want, invs[0].Args)
		}
	}

	// Persisted in file_media with non-empty thumbnail and has_cover=true.
	var cachedMeta string
	var cachedThumb []byte
	if err := env.d.QueryRow(t.Context(), `SELECT fm.metadata_json, fm.thumbnail FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, id).Scan(&cachedMeta, &cachedThumb); err != nil {
		t.Fatalf("query file_media: %v", err)
	}
	if len(cachedThumb) == 0 || !strings.Contains(cachedMeta, `"has_cover":true`) {
		t.Fatalf("unexpected cached row: thumbLen=%d meta=%s", len(cachedThumb), cachedMeta)
	}

	// Second request with matching ETag returns 304 without spawning ffmpeg again.
	notMod := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusNotModified, "If-None-Match", etag)
	if notMod.Body.Len() != 0 {
		t.Fatalf("304 body len = %d, want 0", notMod.Body.Len())
	}
	if len(readMockInvocations(t, logPath)) != 1 {
		t.Fatalf("cached thumbnail request should not re-run ffmpeg")
	}

	// 2. Verify policy thumb_quality visibly affects encoded JPEG size.
	if _, err := env.d.Exec(t.Context(), `UPDATE storage_policies SET options_json=?`, `{"thumb_enabled":true,"thumb_max_size":200,"thumb_quality":95}`); err != nil {
		t.Fatal(err)
	}
	highQID := env.put("highq.mp4", "video/mp4", buildSyntheticVideoMP4(1920, 1080, 45000, nil))
	highQ := env.call(http.MethodGet, "files/"+highQID+"/thumbnail", http.StatusOK)
	if _, err := env.d.Exec(t.Context(), `UPDATE storage_policies SET options_json=?`, `{"thumb_enabled":true,"thumb_max_size":200,"thumb_quality":45}`); err != nil {
		t.Fatal(err)
	}
	lowQID := env.put("lowq.mp4", "video/mp4", buildSyntheticVideoMP4(1920, 1080, 45000, nil))
	lowQ := env.call(http.MethodGet, "files/"+lowQID+"/thumbnail", http.StatusOK)
	if lowQ.Body.Len() >= highQ.Body.Len() {
		t.Fatalf("expected lower thumb_quality to produce smaller JPEG: q45=%d q95=%d", lowQ.Body.Len(), highQ.Body.Len())
	}

	// 3. Format not covered by pure-Go probeMedia (MKV) still generates thumbnail without probe blocking.
	mkvID := env.put("movie.mkv", "video/x-matroska", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	mkvResp := env.call(http.MethodGet, "files/"+mkvID+"/thumbnail", http.StatusOK)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(mkvResp.Body.Bytes())); err != nil {
		t.Fatalf("decode mkv thumbnail: %v", err)
	}
	var mkvMeta string
	if err := env.d.QueryRow(t.Context(), `SELECT fm.metadata_json FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, mkvID).Scan(&mkvMeta); err != nil {
		t.Fatalf("query mkv file_media: %v", err)
	}
	if !strings.Contains(mkvMeta, `"format":"mkv"`) || !strings.Contains(mkvMeta, `"width":640`) || !strings.Contains(mkvMeta, `"height":360`) {
		t.Fatalf("unexpected mkv cached metadata: %s", mkvMeta)
	}
}

func TestVideoThumbnailRemoteDriverHTTPScopeRangeProxy(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	logPath := filepath.Join(t.TempDir(), "remote-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "normal")

	memDrv := newMemoryRangeDriver()
	env := newVideoTestEnv(t, ffmpegBin, func(base *storage.Registry) domain.StorageRegistry {
		return &overrideRegistry{Registry: base, driver: memDrv}
	})

	mp4Bytes := buildSyntheticVideoMP4(1280, 720, 20000, nil)
	id := env.put("cloud-clip.mp4", "video/mp4", mp4Bytes)

	resp := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusOK)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(resp.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode remote thumbnail jpeg: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 180 {
		t.Fatalf("remote thumbnail dims = %dx%d, want 320x180", cfg.Width, cfg.Height)
	}

	invs := readMockInvocations(t, logPath)
	if len(invs) != 1 {
		t.Fatalf("expected 1 ffmpeg invocation, got %d", len(invs))
	}
	inv := invs[0]
	if !strings.HasPrefix(inv.Input, "http://127.0.0.1:") || !strings.HasSuffix(inv.Input, "/video.mp4") {
		t.Fatalf("expected loopback HTTP Range proxy URL, got %q", inv.Input)
	}
	if inv.HeadStatus != http.StatusOK || inv.AcceptRanges != "bytes" {
		t.Fatalf("unexpected HEAD response: status=%d Accept-Ranges=%q", inv.HeadStatus, inv.AcceptRanges)
	}
	if len(inv.RangeStatuses) != 2 || inv.RangeStatuses[0] != http.StatusPartialContent || inv.RangeStatuses[1] != http.StatusPartialContent {
		t.Fatalf("expected two 206 Partial Content responses, got %v", inv.RangeStatuses)
	}
	if inv.RangeLengths[0] != 64 || inv.RangeLengths[1] != 1024 {
		t.Fatalf("unexpected range body lengths: %v, want [64 1024]", inv.RangeLengths)
	}
	if inv.BadPathStatus != http.StatusNotFound || inv.PostStatus != http.StatusMethodNotAllowed {
		t.Fatalf("proxy security check failed: badPath=%d post=%d", inv.BadPathStatus, inv.PostStatus)
	}

	// Verify the non-local driver actually received targeted OpenRange calls.
	ranges := memDrv.recordedRanges()
	foundSecondRange := false
	for _, rc := range ranges {
		if rc.Offset == 1024 && rc.Length == 1024 {
			foundSecondRange = true
			break
		}
	}
	if !foundSecondRange {
		t.Fatalf("expected OpenRange(offset=1024, length=1024) on remote driver, got %+v", ranges)
	}

	// Verify the temporary loopback HTTP server is closed immediately after returning.
	client := &http.Client{Timeout: time.Second}
	if r, err := client.Get(inv.Input); err == nil {
		_ = r.Body.Close()
		t.Fatalf("expected loopback range proxy %s to be closed after extraction", inv.Input)
	}

	// Verify thumbnail persisted to file_media.
	var thumbBytes []byte
	if err := env.d.QueryRow(t.Context(), `SELECT fm.thumbnail FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, id).Scan(&thumbBytes); err != nil || len(thumbBytes) == 0 {
		t.Fatalf("expected persisted remote video thumbnail, len=%d err=%v", len(thumbBytes), err)
	}
}

func TestVideoThumbnailBackfillsEmptyCacheRowFromMedia(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	logPath := filepath.Join(t.TempDir(), "backfill-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "normal")

	env := newVideoTestEnv(t, ffmpegBin, nil)
	mp4Bytes := buildSyntheticVideoMP4(1920, 1080, 30000, nil)
	id := env.put("recorded.mp4", "video/mp4", mp4Bytes)

	// Step 1: /media writes metadata with empty thumbnail and must NOT invoke ffmpeg.
	mediaResp := env.call(http.MethodGet, "files/"+id+"/media", http.StatusOK)
	if !strings.Contains(mediaResp.Body.String(), `"duration_seconds":30`) {
		t.Fatalf("unexpected /media body: %s", mediaResp.Body.String())
	}
	if invs := readMockInvocations(t, logPath); len(invs) != 0 {
		t.Fatalf("/media must not invoke ffmpeg, got %d invocations", len(invs))
	}
	var thumbBefore []byte
	if err := env.d.QueryRow(t.Context(), `SELECT fm.thumbnail FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, id).Scan(&thumbBefore); err != nil {
		t.Fatalf("query file_media after /media: %v", err)
	}
	if len(thumbBefore) != 0 {
		t.Fatalf("expected empty thumbnail after /media, got %d bytes", len(thumbBefore))
	}

	// Step 2: /thumbnail backfills the empty thumbnail row using existing metadata.
	thumbResp := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusOK)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(thumbResp.Body.Bytes())); err != nil {
		t.Fatalf("decode backfilled thumbnail: %v", err)
	}
	invs := readMockInvocations(t, logPath)
	if len(invs) != 1 || invs[0].Seek != "3" {
		t.Fatalf("expected 1 ffmpeg backfill invocation with -ss 3, got %+v", invs)
	}

	var metaAfter string
	var thumbAfter []byte
	if err := env.d.QueryRow(t.Context(), `SELECT fm.metadata_json, fm.thumbnail FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, id).Scan(&metaAfter, &thumbAfter); err != nil {
		t.Fatalf("query file_media after backfill: %v", err)
	}
	if len(thumbAfter) == 0 || !strings.Contains(metaAfter, `"has_cover":true`) || !strings.Contains(metaAfter, `"width":1920`) {
		t.Fatalf("unexpected backfilled row: thumbLen=%d meta=%s", len(thumbAfter), metaAfter)
	}

	// Step 3: Subsequent /thumbnail serves directly from DB cache.
	env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusOK)
	if len(readMockInvocations(t, logPath)) != 1 {
		t.Fatal("expected subsequent /thumbnail to hit cache without re-running ffmpeg")
	}
}

func TestVideoThumbnailRetryFallbackToZeroSeek(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	logPath := filepath.Join(t.TempDir(), "retry-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "fallback_ss0")

	env := newVideoTestEnv(t, ffmpegBin, nil)
	// WebM without probed duration first tries -ss 1, gets no frame, then falls back to -ss 0.
	id := env.put("short.webm", "video/webm", bytes.Repeat([]byte{0x1A, 0x45, 0xDF, 0xA3}, 64))

	resp := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusOK)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(resp.Body.Bytes())); err != nil {
		t.Fatalf("decode fallback thumbnail: %v", err)
	}
	invs := readMockInvocations(t, logPath)
	if len(invs) != 2 {
		t.Fatalf("expected 2 ffmpeg invocations (-ss 1 then -ss 0), got %d: %+v", len(invs), invs)
	}
	if invs[0].Seek != "1" || invs[1].Seek != "0" {
		t.Fatalf("unexpected seek sequence: [%q, %q], want [\"1\", \"0\"]", invs[0].Seek, invs[1].Seek)
	}
}

func TestVideoThumbnailMissingFFmpegFallbackAndRecovery(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	missingFFmpeg := filepath.Join(t.TempDir(), "definitely-missing-ffmpeg")
	env := newVideoTestEnv(t, missingFFmpeg, nil)

	// 1. Missing ffmpeg falls back to pure-Go MP4 covr extraction when present.
	covrJPEG := syntheticCoverJPEG(t, 480, 270)
	mp4WithCover := buildSyntheticVideoMP4(1280, 720, 12000, covrJPEG)
	withCoverID := env.put("with-cover.mp4", "video/mp4", mp4WithCover)

	resp := env.call(http.MethodGet, "files/"+withCoverID+"/thumbnail", http.StatusOK)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(resp.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode MP4 covr fallback thumbnail: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 180 {
		t.Fatalf("covr fallback dims = %dx%d, want 320x180", cfg.Width, cfg.Height)
	}

	// 2. Missing ffmpeg + no embedded covr returns 404 and MUST NOT set cover_attempted=true.
	plainMP4 := buildSyntheticVideoMP4(1280, 720, 15000, nil)
	plainID := env.put("plain.mp4", "video/mp4", plainMP4)

	// Pre-populate file_media via /media to also verify existing cache rows aren't poisoned.
	env.call(http.MethodGet, "files/"+plainID+"/media", http.StatusOK)
	missResp := env.call(http.MethodGet, "files/"+plainID+"/thumbnail", http.StatusNotFound)
	if !strings.Contains(missResp.Body.String(), "当前环境未安装 ffmpeg") {
		t.Fatalf("unexpected missing ffmpeg error body: %s", missResp.Body.String())
	}
	var cachedMeta string
	if err := env.d.QueryRow(t.Context(), `SELECT fm.metadata_json FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, plainID).Scan(&cachedMeta); err != nil {
		t.Fatalf("query plain.mp4 file_media: %v", err)
	}
	if strings.Contains(cachedMeta, `"cover_attempted":true`) {
		t.Fatalf("missing ffmpeg must not mark cover_attempted=true: %s", cachedMeta)
	}

	// 2b. Missing ffmpeg on uncached MKV (no prior /media row) also returns 404 without poisoning cache.
	uncachedMKV := env.put("uncached.mkv", "video/x-matroska", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	missMKV := env.call(http.MethodGet, "files/"+uncachedMKV+"/thumbnail", http.StatusNotFound)
	if !strings.Contains(missMKV.Body.String(), "当前环境未安装 ffmpeg") {
		t.Fatalf("unexpected missing ffmpeg error for uncached mkv: %s", missMKV.Body.String())
	}
	var mkvRowCount int
	if err := env.d.QueryRow(t.Context(), `SELECT COUNT(*) FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, uncachedMKV).Scan(&mkvRowCount); err != nil || mkvRowCount != 0 {
		t.Fatalf("expected no poisoned file_media row for uncached mkv when ffmpeg missing, count=%d err=%v", mkvRowCount, err)
	}

	// 3. Once ffmpeg becomes available, refreshing immediately generates and caches the cover.
	logPath := filepath.Join(t.TempDir(), "recovery-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "normal")
	env.cfg.FFmpegPath = ffmpegBin

	recovered := env.call(http.MethodGet, "files/"+plainID+"/thumbnail", http.StatusOK)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(recovered.Body.Bytes())); err != nil {
		t.Fatalf("decode recovered video thumbnail: %v", err)
	}
	recoveredMKV := env.call(http.MethodGet, "files/"+uncachedMKV+"/thumbnail", http.StatusOK)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(recoveredMKV.Body.Bytes())); err != nil {
		t.Fatalf("decode recovered mkv thumbnail: %v", err)
	}
	if len(readMockInvocations(t, logPath)) != 2 {
		t.Fatalf("expected 2 ffmpeg invocations after recovery (mp4 + mkv)")
	}

	// 4. When ffmpeg IS available but fails to decode any frame, mark cover_attempted=true and avoid re-running.
	failLog := filepath.Join(t.TempDir(), "fail-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", failLog)
	t.Setenv("FAKE_FFMPEG_MODE", "fail_all")
	brokenID := env.put("audio-only.mp4", "video/mp4", buildSyntheticVideoMP4(0, 0, 5000, nil))

	fail1 := env.call(http.MethodGet, "files/"+brokenID+"/thumbnail", http.StatusNotFound)
	if !strings.Contains(fail1.Body.String(), "视频暂无法生成封面") {
		t.Fatalf("unexpected failed video thumbnail body: %s", fail1.Body.String())
	}
	var brokenMeta string
	if err := env.d.QueryRow(t.Context(), `SELECT fm.metadata_json FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, brokenID).Scan(&brokenMeta); err != nil {
		t.Fatalf("query broken video file_media: %v", err)
	}
	if !strings.Contains(brokenMeta, `"cover_attempted":true`) {
		t.Fatalf("expected cover_attempted=true after ffmpeg failure, got %s", brokenMeta)
	}
	attemptsAfterFirst := len(readMockInvocations(t, failLog))
	if attemptsAfterFirst == 0 {
		t.Fatal("expected ffmpeg to have run on first broken video request")
	}
	env.call(http.MethodGet, "files/"+brokenID+"/thumbnail", http.StatusNotFound)
	if got := len(readMockInvocations(t, failLog)); got != attemptsAfterFirst {
		t.Fatalf("second request for cover_attempted=true video must not re-run ffmpeg: before=%d after=%d", attemptsAfterFirst, got)
	}
}

func TestVideoThumbnailDisabledByPolicy(t *testing.T) {
	ffmpegBin := buildMockFFmpegBinary(t)
	logPath := filepath.Join(t.TempDir(), "disabled-invocations.jsonl")
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_MODE", "normal")

	env := newVideoTestEnv(t, ffmpegBin, nil)
	if _, err := env.d.Exec(t.Context(), `UPDATE storage_policies SET options_json=?`, `{"thumb_enabled":false}`); err != nil {
		t.Fatal(err)
	}
	id := env.put("disabled.mp4", "video/mp4", buildSyntheticVideoMP4(1280, 720, 10000, nil))

	resp := env.call(http.MethodGet, "files/"+id+"/thumbnail", http.StatusNotFound)
	if !strings.Contains(resp.Body.String(), "缩略图") {
		t.Fatalf("unexpected disabled policy response: %s", resp.Body.String())
	}
	if len(readMockInvocations(t, logPath)) != 0 {
		t.Fatal("ffmpeg must not run when policy thumb_enabled=false")
	}
}

package files

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meowpan/server/internal/cache"
	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func referenceScaleInto(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	for y := range h {
		sy0, sy1 := y*sh/h, (y+1)*sh/h
		if sy1 == sy0 {
			sy1 = min(sy0+1, sh)
		}
		for x := range w {
			sx0, sx1 := x*sw/w, (x+1)*sw/w
			if sx1 == sx0 {
				sx1 = min(sx0+1, sw)
			}
			var r, g, bb, count uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					rr, gg, bbb, aa := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r += uint64(rr + 65535 - aa)
					g += uint64(gg + 65535 - aa)
					bb += uint64(bbb + 65535 - aa)
					count += 257
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(min(r/count, 255)), G: uint8(min(g/count, 255)), B: uint8(min(bb/count, 255)), A: 255})
		}
	}
	return dst
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func assertImagesClose(t *testing.T, name string, got, want *image.RGBA, maxDelta uint8) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s: bounds %v != %v", name, got.Bounds(), want.Bounds())
	}
	b := want.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g := got.RGBAAt(x, y)
			w := want.RGBAAt(x, y)
			if absDiffU8(g.R, w.R) > maxDelta || absDiffU8(g.G, w.G) > maxDelta || absDiffU8(g.B, w.B) > maxDelta || g.A != 255 {
				t.Fatalf("%s (%d,%d): got=%+v want=%+v (maxDelta=%d)", name, x, y, g, w, maxDelta)
			}
		}
	}
}

func TestScaleIntoAllColorModelsAccuracy(t *testing.T) {
	const sw, sh = 40, 30
	const dw, dh = 13, 10

	// 1. Premultiplied *image.RGBA with opaque, translucent, and transparent pixels.
	rgba := image.NewRGBA(image.Rect(3, 5, 3+sw, 5+sh))
	for y := range sh {
		for x := range sw {
			a := uint8((x*7 + y*11) % 256)
			r := uint8(int((x*5)%256) * int(a) / 255)
			g := uint8(int((y*9)%256) * int(a) / 255)
			b := uint8(int(((x+y)*3)%256) * int(a) / 255)
			rgba.SetRGBA(3+x, 5+y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	gotRGBA := image.NewRGBA(image.Rect(0, 0, dw, dh))
	scaleInto(gotRGBA, rgba, dw, dh)
	assertImagesClose(t, "RGBA", gotRGBA, referenceScaleInto(rgba, dw, dh), 1)

	// 2. Straight-alpha *image.NRGBA with opaque, translucent, and fully transparent pixels.
	nrgba := image.NewNRGBA(image.Rect(2, 4, 2+sw, 4+sh))
	for y := range sh {
		for x := range sw {
			a := uint8((x*13 + y*5) % 256)
			if x%5 == 0 {
				a = 0
			}
			nrgba.SetNRGBA(2+x, 4+y, color.NRGBA{
				R: uint8((x * 17) % 256),
				G: uint8((y * 19) % 256),
				B: uint8(((x + y) * 23) % 256),
				A: a,
			})
		}
	}
	gotNRGBA := image.NewRGBA(image.Rect(0, 0, dw, dh))
	scaleInto(gotNRGBA, nrgba, dw, dh)
	assertImagesClose(t, "NRGBA", gotNRGBA, referenceScaleInto(nrgba, dw, dh), 1)

	// 3. *image.YCbCr for both 4:4:4 and 4:2:0 subsampling (with non-zero origin).
	for _, tc := range []struct {
		name  string
		ratio image.YCbCrSubsampleRatio
	}{
		{"YCbCr-444", image.YCbCrSubsampleRatio444},
		{"YCbCr-420", image.YCbCrSubsampleRatio420},
	} {
		ycc := image.NewYCbCr(image.Rect(4, 6, 4+sw, 6+sh), tc.ratio)
		for y := range sh {
			for x := range sw {
				px, py := 4+x, 6+y
				yy, cb, cr := color.RGBToYCbCr(uint8((x*6)%256), uint8((y*8)%256), uint8(((x+y)*4)%256))
				ycc.Y[ycc.YOffset(px, py)] = yy
				ci := ycc.COffset(px, py)
				ycc.Cb[ci] = cb
				ycc.Cr[ci] = cr
			}
		}
		gotYCC := image.NewRGBA(image.Rect(0, 0, dw, dh))
		scaleInto(gotYCC, ycc, dw, dh)
		assertImagesClose(t, tc.name, gotYCC, referenceScaleInto(ycc, dw, dh), 1)
	}

	// 4. Generic fallback (*image.Paletted with transparent entry + *image.Gray).
	pal := color.Palette{
		color.RGBA{R: 0, G: 0, B: 0, A: 0},
		color.RGBA{R: 200, G: 40, B: 20, A: 255},
		color.NRGBA{R: 20, G: 180, B: 220, A: 128},
	}
	palImg := image.NewPaletted(image.Rect(0, 0, sw, sh), pal)
	for y := range sh {
		for x := range sw {
			palImg.SetColorIndex(x, y, uint8((x+y)%len(pal)))
		}
	}
	gotPal := image.NewRGBA(image.Rect(0, 0, dw, dh))
	scaleInto(gotPal, palImg, dw, dh)
	assertImagesClose(t, "Paletted", gotPal, referenceScaleInto(palImg, dw, dh), 0)

	gray := image.NewGray(image.Rect(0, 0, sw, sh))
	for y := range sh {
		for x := range sw {
			gray.SetGray(x, y, color.Gray{Y: uint8((x*5 + y*7) % 256)})
		}
	}
	gotGray := image.NewRGBA(image.Rect(0, 0, dw, dh))
	scaleInto(gotGray, gray, dw, dh)
	assertImagesClose(t, "Gray", gotGray, referenceScaleInto(gray, dw, dh), 0)
}

func TestETagMatches(t *testing.T) {
	const tag = `"thumb-obj-123"`
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"thumb-other"`, false},
		{tag, true},
		{`W/` + tag, true},
		{`"a", ` + tag + `, "b"`, true},
		{`*`, true},
		{` "a" , W/` + tag, true},
	}
	for _, tc := range cases {
		if got := etagMatches(tc.header, tag); got != tc.want {
			t.Errorf("etagMatches(%q, %q) = %v, want %v", tc.header, tag, got, tc.want)
		}
	}
	if etagMatches(`*`, "") {
		t.Fatal("empty etag must not match")
	}
}

type stubSliceDriver struct {
	data []byte
}

func (d *stubSliceDriver) Kind() string { return "s3" }
func (d *stubSliceDriver) Capabilities() domain.DriverCapabilities {
	return domain.DriverCapabilities{Range: true}
}
func (d *stubSliceDriver) InitMultipart(context.Context, string, string) (string, error) {
	return "", errors.New("unsupported")
}
func (d *stubSliceDriver) PutPart(context.Context, string, string, int, io.Reader, int64) (string, string, int64, error) {
	return "", "", 0, errors.New("unsupported")
}
func (d *stubSliceDriver) CompleteMultipart(context.Context, string, string, []domain.CompletedPart) (*domain.ObjectMeta, error) {
	return nil, errors.New("unsupported")
}
func (d *stubSliceDriver) AbortMultipart(context.Context, string, string) error { return nil }
func (d *stubSliceDriver) PutObject(context.Context, string, string, io.Reader, int64) (*domain.ObjectMeta, error) {
	return nil, errors.New("unsupported")
}
func (d *stubSliceDriver) OpenRange(_ context.Context, _ string, offset, length int64) (io.ReadCloser, int64, error) {
	end := int64(len(d.data))
	if length > 0 && offset+length < end {
		end = offset + length
	}
	return io.NopCloser(bytes.NewReader(d.data[offset:end])), int64(len(d.data)), nil
}
func (d *stubSliceDriver) CopyObject(context.Context, string, string) (*domain.ObjectMeta, error) {
	return nil, errors.New("unsupported")
}
func (d *stubSliceDriver) DeleteObject(context.Context, string) error { return nil }
func (d *stubSliceDriver) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", errors.New("unsupported")
}
func (d *stubSliceDriver) Probe(context.Context) (int64, error) { return 0, nil }

func TestRangeProxyReadSeekerBudgetAndHelpers(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefgh"), 128) // 1024 bytes
	var budget atomic.Int64
	budget.Store(100)
	var upstreamErr atomic.Bool
	rs := &rangeProxyReadSeeker{
		ctx:         t.Context(),
		obj:         &appObject{driver: &stubSliceDriver{data: data}, key: "k", size: int64(len(data))},
		size:        int64(len(data)),
		budgetLeft:  &budget,
		upstreamErr: &upstreamErr,
	}
	defer rs.Close()

	buf := make([]byte, 60)
	n, err := rs.Read(buf)
	if err != nil || n != 60 || string(buf) != string(data[:60]) {
		t.Fatalf("first read = (%d, %v)", n, err)
	}
	n, err = rs.Read(buf)
	if err != nil || n != 40 || string(buf[:n]) != string(data[60:100]) {
		t.Fatalf("second read capped by budget = (%d, %v)", n, err)
	}
	if _, err := rs.Read(buf); !errors.Is(err, errVideoThumbBudgetExceeded) {
		t.Fatalf("expected budget exceeded error, got %v", err)
	}
	if upstreamErr.Load() {
		t.Fatal("budget cap should not flag upstreamErr")
	}

	if got := sanitizeVideoExt("Clip.MP4"); got != ".mp4" {
		t.Fatalf("sanitizeVideoExt = %q, want .mp4", got)
	}
	if got := sanitizeVideoExt("bad.m-p4"); got != "" {
		t.Fatalf("sanitizeVideoExt should reject non-alnum ext, got %q", got)
	}
	dur := 15.0
	if got := videoSeekTargets(&mediaMetadata{Duration: &dur}); len(got) != 2 || got[0] != "1.5" || got[1] != "0" {
		t.Fatalf("videoSeekTargets(15s) = %v, want [1.5 0]", got)
	}
	short := 1.2
	if got := videoSeekTargets(&mediaMetadata{Duration: &short}); len(got) != 1 || got[0] != "0" {
		t.Fatalf("videoSeekTargets(1.2s) = %v, want [0]", got)
	}
	if got := videoSeekTargets(nil); len(got) != 2 || got[0] != "1" || got[1] != "0" {
		t.Fatalf("videoSeekTargets(nil) = %v, want [1 0]", got)
	}
}

type countingImageDriver struct {
	stubSliceDriver
	reads atomic.Int32
	gate  chan struct{}
}

func (d *countingImageDriver) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	d.reads.Add(1)
	if d.gate != nil {
		<-d.gate
	}
	return d.stubSliceDriver.OpenRange(ctx, key, offset, length)
}

type staticRegistry struct {
	driver domain.StorageDriver
}

func (r *staticRegistry) DriverForPolicy(context.Context, string) (domain.StorageDriver, *domain.StoragePolicyInfo, *domain.APIError) {
	return r.driver, &domain.StoragePolicyInfo{ID: "pol-local", Driver: "local", Enabled: true}, nil
}
func (r *staticRegistry) ListPolicies(context.Context) ([]domain.StoragePolicyInfo, *domain.APIError) {
	return nil, nil
}
func (r *staticRegistry) ProbePolicy(context.Context, string) (*domain.ProbeResult, *domain.APIError) {
	return nil, nil
}

func TestThumbnailSingleflightAndTwoTierCache(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 3), B: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open("file::memory:?cache=private&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	if err := database.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := database.SeedDefaults(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	now := domain.NowUTC()
	if _, err := database.Exec(t.Context(), `
		INSERT INTO users (id, email, name, bio, avatar_text, avatar_bg, password_hash, group_id, role, status, quota_limit_bytes, quota_used_bytes, quota_reserved_bytes, preferences_json, created_at, updated_at)
		VALUES ('usr-thumb', 'thumb@example.com', 'T', '', 'T', '#000', '', 'grp-user', 'user', 'active', 1000000, 0, 0, '{}', ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(t.Context(), `
		INSERT INTO objects (id, policy_id, storage_key, size_bytes, sha256, etag, mime_type, ref_count, created_at)
		VALUES ('obj-thumb-1', 'pol-local', 'img/photo.png', ?, 'sha', 'etag', 'image/png', 1, ?)
	`, pngBuf.Len(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(t.Context(), `
		INSERT INTO nodes (id, space_id, owner_id, parent_id, display_name, normalized_name, kind, file_type, media_kind, version, object_id, policy_id, size_bytes, sha256, etag, mime_type, tags_json, custom_meta_json, starred, locked, created_at, updated_at)
		VALUES ('nod-thumb-1', 'space-thumb', 'usr-thumb', 'root', 'photo.png', 'photo.png', 'file', 'image', '', 1, 'obj-thumb-1', 'pol-local', ?, 'sha', 'etag', 'image/png', '[]', '{}', 0, 0, ?, ?)
	`, pngBuf.Len(), now, now); err != nil {
		t.Fatal(err)
	}

	gate := make(chan struct{})
	drv := &countingImageDriver{stubSliceDriver: stubSliceDriver{data: pngBuf.Bytes()}, gate: gate}
	svc := NewService(database, cfg, nil, &staticRegistry{driver: drv}, nil)
	c, err := cache.New(cache.Options{L1MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	svc.UseCache(c)

	const concurrency = 20
	var wg sync.WaitGroup
	statuses := make([]int, concurrency)
	bodies := make([][]byte, concurrency)
	for i := range concurrency {
		idx := i
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/files/nod-thumb-1/thumbnail", nil)
			req.SetPathValue("id", "nod-thumb-1")
			req = req.WithContext(domain.ContextWithPrincipal(t.Context(), &domain.Principal{UserID: "usr-thumb", Role: domain.RoleUser}))
			rec := httptest.NewRecorder()
			svc.thumbnail(rec, req)
			statuses[idx] = rec.Code
			bodies[idx] = rec.Body.Bytes()
		})
	}
	time.Sleep(40 * time.Millisecond)
	close(gate)
	wg.Wait()

	if drv.reads.Load() != 1 {
		t.Fatalf("storage OpenRange called %d times across %d concurrent requests, want 1", drv.reads.Load(), concurrency)
	}
	for i := range concurrency {
		if statuses[i] != http.StatusOK || len(bodies[i]) == 0 {
			t.Fatalf("req %d failed: status=%d len=%d", i, statuses[i], len(bodies[i]))
		}
	}

	// Next request hits L1 cache directly (even if DB file_media row is untouched and storage isn't read).
	hitsBefore := c.L1Hits.Load()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/nod-thumb-1/thumbnail", nil)
	req.SetPathValue("id", "nod-thumb-1")
	req = req.WithContext(domain.ContextWithPrincipal(t.Context(), &domain.Principal{UserID: "usr-thumb", Role: domain.RoleUser}))
	rec := httptest.NewRecorder()
	svc.thumbnail(rec, req)
	if rec.Code != http.StatusOK || c.L1Hits.Load() <= hitsBefore || drv.reads.Load() != 1 {
		t.Fatalf("expected L1 cache hit: status=%d hits=%d->%d reads=%d", rec.Code, hitsBefore, c.L1Hits.Load(), drv.reads.Load())
	}
}

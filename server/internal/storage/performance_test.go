package storage

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func TestEffectiveParallelParts(t *testing.T) {
	cases := []struct {
		policy int
		site   int
		want   int
	}{
		{0, 0, 10},
		{0, -1, 10},
		{-2, 0, 10},
		{0, 16, 16},
		{0, 32, 32},
		{0, 64, 32},
		{1, 16, 1},
		{8, 16, 8},
		{32, 10, 32},
		{48, 10, 32},
		{-5, 12, 12},
	}
	for _, tc := range cases {
		if got := EffectiveParallelParts(tc.policy, tc.site); got != tc.want {
			t.Errorf("EffectiveParallelParts(%d, %d) = %d, want %d", tc.policy, tc.site, got, tc.want)
		}
	}
}

func TestRegistrySharedTransportClientAndDriverCache(t *testing.T) {
	ctx := t.Context()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DataDir:      t.TempDir(),
		MasterKeys:   map[string][]byte{"v1": make([]byte, 32)},
		ActiveKeyVer: "v1",
	}
	if err := d.SeedDefaults(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(d, cfg)

	// Verify upgraded transport parameters.
	tr := reg.httpTransport()
	if tr.MaxIdleConns != 256 || tr.MaxIdleConnsPerHost != 64 || tr.IdleConnTimeout != 90*time.Second ||
		tr.WriteBufferSize != 256<<10 || tr.ReadBufferSize != 256<<10 || !tr.ForceAttemptHTTP2 {
		t.Fatalf("unexpected transport tuning: %+v", tr)
	}
	sharedClient := reg.httpClient()
	if sharedClient == nil || sharedClient != reg.httpClient() || sharedClient.Transport != tr || sharedClient.Timeout != 5*time.Minute {
		t.Fatalf("expected cached 5m http.Client backed by registry transport")
	}

	// All HTTP-backed drivers built by the registry share the cached client,
	// and nil-client direct constructors fall back to defaultCloudClient.
	if s3d := NewS3Driver(config.S3Config{}, nil); s3d.client != defaultCloudClient {
		t.Fatal("NewS3Driver(nil) did not use defaultCloudClient")
	}
	if up := NewUpyunDriver(UpyunConfig{}); up.client != defaultCloudClient {
		t.Fatal("NewUpyunDriver(nil) did not use defaultCloudClient")
	}
	if rm := NewRemoteDriver(RemoteConfig{}); rm.client != defaultCloudClient {
		t.Fatal("NewRemoteDriver(nil) did not use defaultCloudClient")
	}
	if wd := NewWebDAVDriver(WebDAVConfig{}); wd.client != defaultCloudClient {
		t.Fatal("NewWebDAVDriver(nil) did not use defaultCloudClient")
	}
	if od := NewOneDriveStorageDriver(OneDriveConfig{}); od.client != defaultCloudClient {
		t.Fatal("NewOneDriveStorageDriver(nil) did not use defaultCloudClient")
	}

	drivers := []struct {
		row *policyRow
		get func(domain.StorageDriver) any
	}{
		{&policyRow{ID: "p-s3", Driver: "s3", Endpoint: "https://s3.example.test", Bucket: "b"}, func(drv domain.StorageDriver) any { return drv.(*S3Driver).client }},
		{&policyRow{ID: "p-r2", Driver: "r2", Endpoint: "https://r2.example.test", Bucket: "b"}, func(drv domain.StorageDriver) any { return drv.(*S3Driver).client }},
		{&policyRow{ID: "p-up", Driver: "upyun", Endpoint: "https://up.example.test", Bucket: "b"}, func(drv domain.StorageDriver) any { return drv.(*UpyunDriver).client }},
		{&policyRow{ID: "p-rm", Driver: "remote", Endpoint: "https://rm.example.test"}, func(drv domain.StorageDriver) any { return drv.(*RemoteDriver).client }},
		{&policyRow{ID: "p-wd", Driver: "webdav", Endpoint: "https://wd.example.test"}, func(drv domain.StorageDriver) any { return drv.(*WebDAVDriver).client }},
		{&policyRow{ID: "p-od", Driver: "onedrive", Endpoint: "https://od.example.test"}, func(drv domain.StorageDriver) any { return drv.(*OneDriveStorageDriver).client }},
	}
	for _, tc := range drivers {
		drv, ae := reg.buildDriver(tc.row)
		if ae != nil {
			t.Fatalf("buildDriver(%s): %v", tc.row.Driver, ae)
		}
		if tc.get(drv) != sharedClient {
			t.Fatalf("driver %s did not receive registry shared client", tc.row.Driver)
		}
	}

	// Driver cache hit across DriverForIO and DriverForPolicy, plus concurrency safety.
	d1, ae := reg.DriverForIO(ctx, "pol-local")
	if ae != nil {
		t.Fatalf("DriverForIO 1: %v", ae)
	}
	d2, _, ae := reg.DriverForPolicy(ctx, "pol-local")
	if ae != nil {
		t.Fatalf("DriverForPolicy: %v", ae)
	}
	if d1 != d2 {
		t.Fatalf("expected DriverForIO and DriverForPolicy to hit the same cache entry")
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			got, err := reg.DriverForIO(ctx, "pol-local")
			if err != nil || got != d1 {
				t.Errorf("concurrent DriverForIO got=%p err=%v, want %p", got, err, d1)
			}
		})
	}
	wg.Wait()

	// Direct SQL change to any policy field invalidates the cache immediately.
	newRoot := filepath.Join(t.TempDir(), "objects")
	if _, err := d.Exec(ctx, `UPDATE storage_policies SET endpoint=? WHERE id='pol-local'`, newRoot); err != nil {
		t.Fatal(err)
	}
	d3, ae := reg.DriverForIO(ctx, "pol-local")
	if ae != nil {
		t.Fatalf("DriverForIO after SQL update: %v", ae)
	}
	if d3 == d1 {
		t.Fatal("expected SQL field update to bypass stale cached driver")
	}

	// ProbeDraft does not pollute driverCache.
	beforeCount := len(reg.driverCache)
	_ = reg.ProbeDraft(ctx, domain.StoragePolicyInfo{Driver: "local", Endpoint: t.TempDir()}, "", nil)
	if len(reg.driverCache) != beforeCount {
		t.Fatalf("ProbeDraft polluted driverCache: before=%d after=%d", beforeCount, len(reg.driverCache))
	}
}

func TestLocalDriverSinglePartZeroCopyAndConcurrent10Parts(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	drv := NewLocalDriver(root)

	// Single-part fast path (rename without copy).
	uploadID, err := drv.InitMultipart(ctx, "single/fast.bin", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitMultipart single: %v", err)
	}
	payload := bytes.Repeat([]byte("meowpan-fast-path-"), 4096)
	etag, sha, written, err := drv.PutPart(ctx, "single/fast.bin", uploadID, 1, bytes.NewReader(payload), int64(len(payload)))
	if err != nil || written != int64(len(payload)) {
		t.Fatalf("PutPart single: written=%d err=%v", written, err)
	}
	stageDir, err := drv.stagingDirFor(uploadID)
	if err != nil {
		t.Fatal(err)
	}
	partInfo, err := os.Stat(filepath.Join(stageDir, "part-1"))
	if err != nil {
		t.Fatalf("stat staged part: %v", err)
	}
	// Populate the OS file identifier lazily loaded by os.SameFile on Windows
	// while the staged file is still at its original path.
	if !os.SameFile(partInfo, partInfo) {
		t.Fatal("failed to load staged part file identity")
	}

	meta, err := drv.CompleteMultipart(ctx, "single/fast.bin", uploadID, []domain.CompletedPart{
		{PartNo: 1, SizeBytes: written, ETag: etag, SHA256: sha},
	})
	if err != nil {
		t.Fatalf("CompleteMultipart single: %v", err)
	}
	if meta.SizeBytes != written || meta.SHA256 != sha || meta.ETag != etag {
		t.Fatalf("single meta = %+v, want size=%d sha=%s", meta, written, sha)
	}
	finalPath := filepath.Join(root, "objects", "single", "fast.bin")
	finalInfo, err := os.Stat(finalPath)
	if err != nil {
		t.Fatalf("stat final: %v", err)
	}
	if !os.SameFile(partInfo, finalInfo) {
		t.Fatalf("expected single-part fast path to promote staged file via rename")
	}
	if _, statErr := os.Stat(stageDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected staging dir removed, err=%v", statErr)
	}

	// Single-part fallback when SHA256 is empty or SizeBytes mismatches.
	fbID, err := drv.InitMultipart(ctx, "single/fallback.bin", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	fbData := []byte("fallback-rehash-payload")
	fbETag, fbSHA, fbWritten, err := drv.PutPart(ctx, "single/fallback.bin", fbID, 1, bytes.NewReader(fbData), int64(len(fbData)))
	if err != nil {
		t.Fatal(err)
	}
	fbMeta, err := drv.CompleteMultipart(ctx, "single/fallback.bin", fbID, []domain.CompletedPart{
		{PartNo: 1, SizeBytes: fbWritten + 1, ETag: fbETag, SHA256: mustSHA256Hex([]byte("wrong"))},
	})
	if err != nil {
		t.Fatalf("CompleteMultipart fallback: %v", err)
	}
	if fbMeta.SizeBytes != fbWritten || fbMeta.SHA256 != fbSHA {
		t.Fatalf("fallback meta = %+v, want size=%d sha=%s", fbMeta, fbWritten, fbSHA)
	}

	// 10-part concurrent multipart upload.
	mpID, err := drv.InitMultipart(ctx, "multi/ten.bin", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	const numParts = 10
	parts := make([]domain.CompletedPart, numParts)
	var expected bytes.Buffer
	chunkPayloads := make([][]byte, numParts)
	for i := range numParts {
		chunkPayloads[i] = bytes.Repeat([]byte{byte('0' + i)}, 300<<10) // > 256 KiB pool chunk
		expected.Write(chunkPayloads[i])
	}
	var wg sync.WaitGroup
	errs := make(chan error, numParts)
	for i := range numParts {
		idx := i
		wg.Go(func() {
			pe, ps, pw, perr := drv.PutPart(ctx, "multi/ten.bin", mpID, idx+1, bytes.NewReader(chunkPayloads[idx]), int64(len(chunkPayloads[idx])))
			if perr != nil {
				errs <- fmt.Errorf("part %d: %w", idx+1, perr)
				return
			}
			parts[idx] = domain.CompletedPart{PartNo: idx + 1, SizeBytes: pw, ETag: pe, SHA256: ps}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	mpMeta, err := drv.CompleteMultipart(ctx, "multi/ten.bin", mpID, parts)
	if err != nil {
		t.Fatalf("CompleteMultipart 10 parts: %v", err)
	}
	if mpMeta.SizeBytes != int64(expected.Len()) || mpMeta.SHA256 != mustSHA256Hex(expected.Bytes()) {
		t.Fatalf("10-part meta mismatch: got size=%d sha=%s", mpMeta.SizeBytes, mpMeta.SHA256)
	}
}

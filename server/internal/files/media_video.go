package files

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/meowpan/server/internal/domain"
)

const (
	videoThumbTimeout      = 25 * time.Second
	maxVideoThumbReadBytes = 64 << 20 // 64 MiB read budget per video thumbnail attempt
	videoRangeChunkSize    = 2 << 20  // 2 MiB streaming window per OpenRange call
	maxVideoFrameBytes     = 16 << 20 // 16 MiB cap on raw ffmpeg stdout frame
)

var (
	videoThumbSlots             = make(chan struct{}, 2)
	errVideoThumbBudgetExceeded = errors.New("video thumbnail read budget exceeded")
)

type localObjectPathProvider interface {
	LocalObjectPath(storageKey string) (string, bool)
}

type videoThumbResult struct {
	data          []byte
	width         int
	height        int
	attempted     bool
	ffmpegMissing bool
}

func videoThumbSlot(ctx context.Context) error {
	select {
	case videoThumbSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) resolveFFmpegPath() (string, error) {
	candidate := ""
	if s != nil && s.cfg != nil {
		candidate = strings.TrimSpace(s.cfg.FFmpegPath)
	}
	if candidate == "" {
		candidate = "ffmpeg"
	}
	return exec.LookPath(candidate)
}

func sanitizeVideoExt(name string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	if len(ext) < 2 || len(ext) > 12 || ext[0] != '.' {
		return ""
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return ext
}

func looksLikeMP4Container(o *appObject, meta *mediaMetadata) bool {
	if meta != nil && meta.Format == "mp4" {
		return true
	}
	switch sanitizeVideoExt(o.node.DisplayName) {
	case ".mp4", ".mov", ".m4v", ".3gp", ".f4v":
		return true
	}
	mt := strings.ToLower(o.node.MimeType)
	return strings.Contains(mt, "mp4") || strings.Contains(mt, "quicktime")
}

func videoSeekTargets(meta *mediaMetadata) []string {
	if meta != nil && meta.Duration != nil {
		dur := *meta.Duration
		if dur > 2 {
			sec := min(3.0, dur*0.1)
			sec = math.Round(sec*1000) / 1000
			return []string{strconv.FormatFloat(sec, 'f', -1, 64), "0"}
		}
		if dur > 0 {
			return []string{"0"}
		}
	}
	return []string{"1", "0"}
}

func applyVideoThumbMeta(meta *mediaMetadata, res videoThumbResult) {
	meta.HasCover = true
	meta.CoverAttempted = false
	if meta.Width == 0 && meta.Height == 0 && res.width > 0 && res.height > 0 {
		meta.Width = res.width
		meta.Height = res.height
	}
}

func encodeThumbnailWithSlot(ctx context.Context, raw []byte, allowWebP bool, thumbMaxSize, thumbQuality int) (mediaMetadata, []byte, error) {
	if len(raw) == 0 {
		return mediaMetadata{}, nil, errors.New("empty cover image")
	}
	if err := imageSlot(ctx); err != nil {
		return mediaMetadata{}, nil, err
	}
	defer func() { <-imageSlots }()
	if allowWebP && isWebP(raw) {
		if len(raw) <= 4<<20 {
			return mediaMetadata{Format: "webp"}, append([]byte(nil), raw...), nil
		}
		return mediaMetadata{}, nil, errors.New("webp cover exceeds 4 MiB limit")
	}
	return makeThumbnailWithOptions(raw, thumbMaxSize, thumbQuality)
}

func (s *Service) backfillAudioThumbnail(ctx context.Context, o *appObject, obj string, meta mediaMetadata, thumbMaxSize, thumbQuality int) (mediaMetadata, []byte, string, error) {
	if meta.CoverAttempted {
		return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "音频未包含封面", false)
	}
	coverBytes, tags := extractAudioCover(newObjectReadSeeker(ctx, o), o.size, o.node.DisplayName, o.node.MimeType)
	if meta.Title == "" && tags.Title != "" {
		meta.Title = tags.Title
	}
	if meta.Artist == "" && tags.Artist != "" {
		meta.Artist = tags.Artist
	}
	if meta.Album == "" && tags.Album != "" {
		meta.Album = tags.Album
	}
	if len(coverBytes) > 0 {
		_, thumbData, err := encodeThumbnailWithSlot(ctx, coverBytes, true, thumbMaxSize, thumbQuality)
		if err != nil {
			if ctx.Err() != nil {
				return meta, nil, "", ctx.Err()
			}
		} else if len(thumbData) > 0 {
			meta.HasCover = true
			meta.CoverAttempted = false
			encoded, err := json.Marshal(meta)
			if err != nil {
				return meta, nil, "", err
			}
			if _, err = s.database.Exec(ctx, `UPDATE file_media SET metadata_json=?,thumbnail=? WHERE object_id=?`, string(encoded), thumbData, obj); err != nil {
				return meta, nil, "", err
			}
			return meta, thumbData, obj, nil
		}
	}
	meta.CoverAttempted = true
	encoded, err := json.Marshal(meta)
	if err != nil {
		return meta, nil, "", err
	}
	if _, err = s.database.Exec(ctx, `UPDATE file_media SET metadata_json=? WHERE object_id=? AND (thumbnail IS NULL OR length(thumbnail)=0)`, string(encoded), obj); err != nil {
		return meta, nil, "", err
	}
	return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "音频未包含封面", false)
}

func (s *Service) backfillVideoThumbnail(ctx context.Context, o *appObject, obj string, meta mediaMetadata, thumbMaxSize, thumbQuality int) (mediaMetadata, []byte, string, error) {
	if meta.CoverAttempted {
		return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "视频暂无法生成封面", false)
	}
	res, err := s.extractVideoThumbnail(ctx, o, &meta, thumbMaxSize, thumbQuality)
	if err != nil {
		return meta, nil, "", err
	}
	if len(res.data) > 0 {
		applyVideoThumbMeta(&meta, res)
		encoded, err := json.Marshal(meta)
		if err != nil {
			return meta, nil, "", err
		}
		if _, err = s.database.Exec(ctx, `UPDATE file_media SET metadata_json=?,thumbnail=? WHERE object_id=?`, string(encoded), res.data, obj); err != nil {
			return meta, nil, "", err
		}
		return meta, res.data, obj, nil
	}
	if res.ffmpegMissing {
		return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "当前环境未安装 ffmpeg，暂无法生成视频封面", false)
	}
	if res.attempted {
		meta.CoverAttempted = true
		encoded, err := json.Marshal(meta)
		if err != nil {
			return meta, nil, "", err
		}
		if _, err = s.database.Exec(ctx, `UPDATE file_media SET metadata_json=? WHERE object_id=? AND (thumbnail IS NULL OR length(thumbnail)=0)`, string(encoded), obj); err != nil {
			return meta, nil, "", err
		}
	}
	return meta, nil, "", statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "视频暂无法生成封面", false)
}

func (s *Service) extractVideoThumbnail(ctx context.Context, o *appObject, meta *mediaMetadata, thumbMaxSize, thumbQuality int) (videoThumbResult, error) {
	ffmpegBin, lookErr := s.resolveFFmpegPath()
	if lookErr != nil {
		// Without ffmpeg, fall back to pure-Go MP4/MOV embedded covr extraction.
		if o.size >= 12 && looksLikeMP4Container(o, meta) {
			coverBytes, _ := extractMP4Cover(newObjectReadSeeker(ctx, o), o.size)
			if len(coverBytes) > 0 {
				_, thumbData, err := encodeThumbnailWithSlot(ctx, coverBytes, true, thumbMaxSize, thumbQuality)
				if err != nil {
					if ctx.Err() != nil {
						return videoThumbResult{}, ctx.Err()
					}
				} else if len(thumbData) > 0 {
					return videoThumbResult{data: thumbData}, nil
				}
			}
		}
		return videoThumbResult{ffmpegMissing: true}, nil
	}

	if o.size <= 0 {
		return videoThumbResult{attempted: true}, nil
	}

	rawFrame, upstreamErr, timedOut, err := s.runFFmpegFrameExtract(ctx, ffmpegBin, o, meta, thumbMaxSize)
	if err != nil {
		return videoThumbResult{}, err
	}
	if len(rawFrame) > 0 {
		frameMeta, thumbData, thumbErr := encodeThumbnailWithSlot(ctx, rawFrame, false, thumbMaxSize, thumbQuality)
		if thumbErr != nil {
			if ctx.Err() != nil {
				return videoThumbResult{}, ctx.Err()
			}
			return videoThumbResult{attempted: true}, nil
		}
		return videoThumbResult{
			data:   thumbData,
			width:  frameMeta.Width,
			height: frameMeta.Height,
		}, nil
	}
	if upstreamErr || timedOut {
		return videoThumbResult{attempted: false}, nil
	}
	return videoThumbResult{attempted: true}, nil
}

func (s *Service) runFFmpegFrameExtract(ctx context.Context, ffmpegBin string, o *appObject, meta *mediaMetadata, thumbMaxSize int) (rawFrame []byte, upstreamErr bool, timedOut bool, err error) {
	if err = videoThumbSlot(ctx); err != nil {
		return nil, false, false, err
	}
	defer func() { <-videoThumbSlots }()

	runCtx, cancel := context.WithTimeout(ctx, videoThumbTimeout)
	defer cancel()

	inputArg := ""
	var proxy *videoRangeProxy
	if localProvider, ok := o.driver.(localObjectPathProvider); ok {
		if localPath, found := localProvider.LocalObjectPath(o.key); found {
			inputArg = localPath
		}
	}
	if inputArg == "" {
		proxy, err = startVideoRangeProxy(runCtx, o)
		if err != nil {
			return nil, false, false, err
		}
		defer proxy.Close()
		inputArg = proxy.url
	}

	scaleCap := max(1280, thumbMaxSize)
	for _, seekArg := range videoSeekTargets(meta) {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		if runCtx.Err() != nil {
			return nil, proxy != nil && proxy.upstreamErr.Load(), true, nil
		}
		raw, runErr := invokeFFmpegFrame(runCtx, ffmpegBin, seekArg, inputArg, scaleCap)
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		if runErr == nil && len(raw) > 0 {
			if _, _, hdrErr := imageHeader(raw); hdrErr == nil {
				return raw, false, false, nil
			}
		}
		if runCtx.Err() != nil {
			return nil, proxy != nil && proxy.upstreamErr.Load(), true, nil
		}
	}
	return nil, proxy != nil && proxy.upstreamErr.Load(), false, nil
}

func invokeFFmpegFrame(ctx context.Context, ffmpegBin, seekArg, inputArg string, scaleCap int) ([]byte, error) {
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if scaleCap < 320 {
		scaleCap = 1280
	}
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", scaleCap, scaleCap)
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-protocol_whitelist", "file,http,tcp,pipe",
		"-ss", seekArg,
		"-i", inputArg,
		"-frames:v", "1",
		"-vf", scaleFilter,
		"-an", "-sn", "-dn",
		"-f", "image2pipe",
		"-vcodec", "png",
		"pipe:1",
	}
	cmd := exec.CommandContext(attemptCtx, ffmpegBin, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(stdout, maxVideoFrameBytes+1))
	if len(raw) > maxVideoFrameBytes {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("video thumbnail frame exceeds 16 MiB limit")
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, waitErr
	}
	return raw, nil
}

// videoRangeProxy exposes a single remote object over a short-lived loopback
// HTTP endpoint supporting RFC 9110 Range requests so ffmpeg can probe headers
// and decode a single keyframe without downloading multi-gigabyte videos.
type videoRangeProxy struct {
	url         string
	srv         *http.Server
	cancel      context.CancelFunc
	done        chan struct{}
	budgetLeft  atomic.Int64
	upstreamErr atomic.Bool
}

func startVideoRangeProxy(parentCtx context.Context, o *appObject) (*videoRangeProxy, error) {
	var rawTok [32]byte
	if _, err := rand.Read(rawTok[:]); err != nil {
		return nil, fmt.Errorf("generate video proxy token: %w", err)
	}
	token := hex.EncodeToString(rawTok[:])
	ext := sanitizeVideoExt(o.node.DisplayName)
	expectedPath := "/" + token + "/video" + ext

	contentType := strings.TrimSpace(o.node.MimeType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen video range proxy: %w", err)
	}
	proxyCtx, cancel := context.WithCancel(parentCtx)
	p := &videoRangeProxy{
		url:    "http://" + ln.Addr().String() + expectedPath,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	p.budgetLeft.Store(maxVideoThumbReadBytes)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(expectedPath)) != 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet && p.budgetLeft.Load() <= 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		rs := &rangeProxyReadSeeker{
			ctx:         r.Context(),
			obj:         o,
			size:        o.size,
			budgetLeft:  &p.budgetLeft,
			upstreamErr: &p.upstreamErr,
		}
		if rangeHdr := strings.TrimSpace(r.Header.Get("Range")); rangeHdr != "" && !strings.Contains(rangeHdr, ",") {
			if start, end, isRange, invalid := parseRangeHeader(rangeHdr, o.size); isRange && !invalid && end >= start {
				rs.hintStart = start
				rs.hintLen = end - start + 1
			}
		}
		defer rs.Close()

		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "video"+ext, time.Time{}, rs)
	})

	p.srv = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       10 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return proxyCtx },
	}

	go func() {
		defer close(p.done)
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

func (p *videoRangeProxy) Close() {
	if p == nil {
		return
	}
	p.cancel()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = p.srv.Shutdown(shutdownCtx)
	_ = p.srv.Close()
	<-p.done
}

type rangeProxyReadSeeker struct {
	ctx         context.Context
	obj         *appObject
	size        int64
	budgetLeft  *atomic.Int64
	upstreamErr *atomic.Bool

	pos         int64
	rc          io.ReadCloser
	rcRemaining int64
	hintStart   int64
	hintLen     int64
}

func (r *rangeProxyReadSeeker) Close() {
	if r.rc != nil {
		_ = r.rc.Close()
		r.rc = nil
		r.rcRemaining = 0
	}
}

func claimBudget(left *atomic.Int64, want int64) int64 {
	if want <= 0 {
		return 0
	}
	for {
		cur := left.Load()
		if cur <= 0 {
			return 0
		}
		take := min(cur, want)
		if left.CompareAndSwap(cur, cur-take) {
			return take
		}
	}
}

func (r *rangeProxyReadSeeker) openChunk() error {
	remaining := r.size - r.pos
	if remaining <= 0 {
		return io.EOF
	}
	budget := r.budgetLeft.Load()
	if budget <= 0 {
		return errVideoThumbBudgetExceeded
	}
	fetch := min(remaining, videoRangeChunkSize)
	if r.hintLen > 0 && r.pos == r.hintStart && r.hintLen < fetch {
		fetch = r.hintLen
	}
	if fetch > budget {
		fetch = budget
	}
	rc, _, err := r.obj.driver.OpenRange(r.ctx, r.obj.key, r.pos, fetch)
	if err != nil || rc == nil {
		if (r.ctx == nil || r.ctx.Err() == nil) && !errors.Is(err, context.Canceled) {
			r.upstreamErr.Store(true)
		}
		if err != nil {
			return err
		}
		return errors.New("storage driver returned nil reader")
	}
	r.rc = rc
	r.rcRemaining = fetch
	return nil
}

func (r *rangeProxyReadSeeker) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.pos >= r.size {
		return 0, io.EOF
	}
	for {
		if r.ctx != nil {
			if err := r.ctx.Err(); err != nil {
				return 0, err
			}
		}
		if r.rc == nil {
			if err := r.openChunk(); err != nil {
				return 0, err
			}
		}
		want := int64(len(p))
		if r.rcRemaining > 0 && want > r.rcRemaining {
			want = r.rcRemaining
		}
		take := claimBudget(r.budgetLeft, want)
		if take == 0 {
			r.Close()
			return 0, errVideoThumbBudgetExceeded
		}
		n, err := r.rc.Read(p[:take])
		if int64(n) < take {
			r.budgetLeft.Add(take - int64(n))
		}
		if n > 0 {
			r.pos += int64(n)
			r.rcRemaining -= int64(n)
			if r.rcRemaining <= 0 {
				r.Close()
			}
			if err == io.EOF {
				r.Close()
				if r.pos < r.size {
					return n, nil
				}
				return n, io.EOF
			}
			return n, err
		}
		if err == io.EOF {
			wasRemaining := r.rcRemaining
			r.Close()
			if r.pos >= r.size {
				return 0, io.EOF
			}
			if wasRemaining > 0 {
				return 0, io.ErrUnexpectedEOF
			}
			continue
		}
		if err != nil {
			if (r.ctx == nil || r.ctx.Err() == nil) && !errors.Is(err, context.Canceled) {
				r.upstreamErr.Store(true)
			}
			r.Close()
			return 0, err
		}
		return 0, nil
	}
}

func (r *rangeProxyReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = r.pos + offset
	case io.SeekEnd:
		target = r.size + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if target < 0 {
		return 0, errors.New("negative seek position")
	}
	if target != r.pos {
		r.Close()
		r.pos = target
	}
	return r.pos, nil
}

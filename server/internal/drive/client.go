package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meowpan/server/internal/domain"
)

type tokenBucket struct {
	mu     sync.Mutex
	tokens float64
	burst  float64
	rate   float64
	last   time.Time
}

func newTokenBucket(ratePerSec float64, burst int) *tokenBucket {
	if ratePerSec <= 0 {
		ratePerSec = 20
	}
	if burst <= 0 {
		burst = 50
	}
	return &tokenBucket{
		tokens: float64(burst),
		burst:  float64(burst),
		rate:   ratePerSec,
		last:   time.Now(),
	}
}

func (tb *tokenBucket) syncRate(ratePerSec float64, burst int) {
	if ratePerSec <= 0 {
		ratePerSec = 20
	}
	if burst <= 0 {
		burst = 50
	}
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if tb.rate != ratePerSec || int(tb.burst) != burst {
		tb.rate = ratePerSec
		tb.burst = float64(burst)
		if tb.tokens > tb.burst {
			tb.tokens = tb.burst
		}
	}
}

func (tb *tokenBucket) wait(ctx context.Context) error {
	for {
		tb.mu.Lock()
		now := time.Now()
		if elapsed := now.Sub(tb.last).Seconds(); elapsed > 0 {
			tb.tokens = math.Min(tb.burst, tb.tokens+elapsed*tb.rate)
			tb.last = now
		}
		if tb.tokens >= 1 {
			tb.tokens--
			tb.mu.Unlock()
			return nil
		}
		need := (1 - tb.tokens) / tb.rate
		tb.mu.Unlock()
		waitDur := time.Duration(need * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type releaseCloser struct {
	io.ReadCloser
	release func()
	once    sync.Once
}

func (rc *releaseCloser) Close() error {
	err := rc.ReadCloser.Close()
	rc.once.Do(rc.release)
	return err
}

func (s *Service) acquireConnSlot(ctx context.Context, connID string) (func(), *domain.APIError) {
	sem := s.connSemaphore(connID)
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		if secs < 0 {
			secs = 0
		}
		return time.Duration(secs * float64(time.Second)), true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func retryAfterSecondsPtr(v string) *int {
	d, ok := parseRetryAfter(v)
	if !ok {
		return nil
	}
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return &secs
}

func (s *Service) backoffDelay(attempt int, retryAfterHeader string) time.Duration {
	if d, ok := parseRetryAfter(retryAfterHeader); ok {
		return d
	}
	base := s.RetryBase
	if base <= 0 {
		base = time.Second
	}
	maxD := s.RetryMax
	if maxD <= 0 {
		maxD = 32 * time.Second
	}
	d := base
	for range attempt {
		if d >= maxD {
			d = maxD
			break
		}
		if d > maxD/2 {
			d = maxD
		} else {
			d *= 2
		}
	}
	if d > maxD {
		d = maxD
	}
	if d <= 0 {
		return 0
	}
	// Full jitter: random between 0 and d.
	return time.Duration(rand.Int64N(int64(d) + 1))
}

func (s *Service) doHTTPWithRetry(ctx context.Context, connID string, build func() (*http.Request, error)) (*http.Response, *domain.APIError) {
	return s.doHTTPWithRetryN(ctx, connID, s.MaxRetries, build)
}

func (s *Service) doHTTPWithRetryN(ctx context.Context, connID string, maxRetries int, build func() (*http.Request, error)) (*http.Response, *domain.APIError) {
	if maxRetries < 0 {
		maxRetries = 0
	}
	var netErr *domain.APIError
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := build()
		if err != nil {
			return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "构造 Google Drive 请求失败", false)
		}
		s.bucket.syncRate(s.RateLimitPerSec, s.RateBurst)
		if werr := s.bucket.wait(ctx); werr != nil {
			return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
		}
		release, apiErr := s.acquireConnSlot(ctx, connID)
		if apiErr != nil {
			return nil, apiErr
		}
		resp, doErr := s.httpClient.Do(req)
		if doErr != nil {
			release()
			netErr = domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 网络请求失败", true)
			if attempt < maxRetries && ctx.Err() == nil {
				if sleepCtx(ctx, s.backoffDelay(attempt, "")) != nil {
					return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
				}
				continue
			}
			return nil, netErr
		}
		resp.Body = &releaseCloser{ReadCloser: resp.Body, release: release}

		status := resp.StatusCode
		retryable := status == http.StatusTooManyRequests || status >= 500
		var bodyBytes []byte
		if status == http.StatusForbidden {
			bodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close() // releases slot
			resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			resp.ContentLength = int64(len(bodyBytes))
			if isRateLimit403Body(bodyBytes) {
				retryable = true
			}
		}
		if retryable && attempt < maxRetries {
			ra := resp.Header.Get("Retry-After")
			if status != http.StatusForbidden {
				_ = resp.Body.Close() // releases slot
			}
			if sleepCtx(ctx, s.backoffDelay(attempt, ra)) != nil {
				return nil, domain.NewAPIError(http.StatusServiceUnavailable, domain.CodeStorageUnavailable, "请求已取消或超时", true)
			}
			continue
		}
		return resp, nil
	}
	if netErr != nil {
		return nil, netErr
	}
	return nil, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 请求失败", true)
}

type driveErrorEnvelope struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

func parseDriveReasons(body []byte) ([]string, string) {
	var env driveErrorEnvelope
	if err := json.Unmarshal(bytes.TrimSpace(body), &env); err != nil {
		return nil, ""
	}
	reasons := make([]string, 0, len(env.Error.Errors))
	for _, e := range env.Error.Errors {
		if e.Reason != "" {
			reasons = append(reasons, strings.ToLower(e.Reason))
		}
	}
	return reasons, env.Error.Message
}

func reasonsMatch(reasons []string, targets ...string) bool {
	for _, r := range reasons {
		for _, t := range targets {
			if strings.Contains(r, t) {
				return true
			}
		}
	}
	return false
}

func isRateLimit403Body(body []byte) bool {
	reasons, _ := parseDriveReasons(body)
	return reasonsMatch(reasons, "ratelimit", "rate_limit")
}

func isQuota403Reason(reasons []string) bool {
	return reasonsMatch(reasons, "storagequota", "quotaexceeded", "teamdrivefilelimit", "dailylimit", "downloadquota", "quota")
}

func mapDriveHTTPError(status int, body []byte, header http.Header) *domain.APIError {
	reasons, _ := parseDriveReasons(body)
	retryAfter := ""
	if header != nil {
		retryAfter = header.Get("Retry-After")
	}
	switch status {
	case http.StatusUnauthorized:
		return domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "Google Drive 授权已失效，请重新连接", false)
	case http.StatusForbidden:
		if reasonsMatch(reasons, "ratelimit", "rate_limit") {
			apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "Google Drive 请求过于频繁，请稍后重试", true)
			apiErr.RetryAfterSeconds = retryAfterSecondsPtr(retryAfter)
			return apiErr
		}
		if isQuota403Reason(reasons) {
			return domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, "Google Drive 空间不足或已达配额上限", false)
		}
		return domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权执行该 Google Drive 操作", false)
	case http.StatusTooManyRequests:
		apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, "Google Drive 请求过于频繁，请稍后重试", true)
		apiErr.RetryAfterSeconds = retryAfterSecondsPtr(retryAfter)
		return apiErr
	case http.StatusNotFound:
		return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "Google Drive 文件不存在或无权访问", false)
	case http.StatusConflict, http.StatusPreconditionFailed:
		return domain.NewAPIError(http.StatusPreconditionFailed, domain.CodeVersionConflict, "Google Drive 资源版本冲突，请刷新后重试", false)
	case http.StatusBadRequest:
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "Google Drive 请求参数无效", false)
	default:
		if status >= 500 {
			return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 服务暂时不可用", true)
		}
		return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 请求失败", true)
	}
}

func mapDriveResponse(resp *http.Response) *domain.APIError {
	if resp == nil {
		return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "Google Drive 无响应", true)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	return mapDriveHTTPError(resp.StatusCode, body, resp.Header)
}

// doAuthed executes a Drive request with token injection, a single merged
// refresh retry on 401, rate limiting, and retry/backoff.
func (s *Service) doAuthed(ctx context.Context, connID string, build func(token string) (*http.Request, error)) (*http.Response, *connection, *domain.APIError) {
	return s.doAuthedN(ctx, connID, s.MaxRetries, build)
}

func (s *Service) doAuthedN(ctx context.Context, connID string, maxRetries int, build func(token string) (*http.Request, error)) (*http.Response, *connection, *domain.APIError) {
	token, conn, apiErr := s.ensureAccessToken(ctx, connID)
	if apiErr != nil {
		return nil, conn, apiErr
	}
	resp, apiErr := s.doHTTPWithRetryN(ctx, connID, maxRetries, func() (*http.Request, error) {
		return build(token)
	})
	if apiErr != nil {
		return nil, conn, apiErr
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, conn, nil
	}
	// 401: attempt exactly one merged refresh, then retry once.
	_ = resp.Body.Close()
	newToken, newConn, refreshErr := s.refreshAfterUnauthorized(ctx, conn)
	if refreshErr != nil {
		return nil, newConn, refreshErr
	}
	resp2, apiErr := s.doHTTPWithRetryN(ctx, connID, maxRetries, func() (*http.Request, error) {
		return build(newToken)
	})
	if apiErr != nil {
		return nil, newConn, apiErr
	}
	if resp2.StatusCode == http.StatusUnauthorized {
		_ = resp2.Body.Close()
		s.markReauthCAS(ctx, newConn)
		return nil, newConn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "Google Drive 授权已失效，请重新连接", false)
	}
	return resp2, newConn, nil
}

func (s *Service) driveJSON(ctx context.Context, conn *connection, method, path string, query url.Values, body any, out any) *domain.APIError {
	return s.driveJSONHeaders(ctx, conn, method, path, query, body, nil, out)
}

func (s *Service) driveJSONHeaders(ctx context.Context, conn *connection, method, path string, query url.Values, body any, headers map[string]string, out any) *domain.APIError {
	urlStr := s.driveBaseURL() + path
	if len(query) > 0 {
		urlStr += "?" + query.Encode()
	}
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "序列化请求失败", false)
		}
	}
	resp, _, apiErr := s.doAuthed(ctx, conn.ID, func(token string) (*http.Request, error) {
		var rdr io.Reader
		if bodyBytes != nil {
			rdr = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, urlStr, rdr)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	})
	if apiErr != nil {
		return apiErr
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapDriveResponse(resp)
	}
	if out != nil {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "读取 Google Drive 响应失败", true)
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "解析 Google Drive 响应失败", true)
			}
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	}
	return nil
}

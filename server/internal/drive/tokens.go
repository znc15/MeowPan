package drive

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type tokenPayload struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type,omitempty"`
	Scope        string `json:"scope,omitempty"`

	// WebDAV credentials (stored encrypted in the same vault envelope as OAuth tokens).
	EndpointURL string `json:"endpoint_url,omitempty"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"`
	RootPath    string `json:"root_path,omitempty"`
}

func (s *Service) decryptConnToken(conn *connection) (*tokenPayload, error) {
	if s.vault == nil || conn.TokenCiphertext == "" || conn.TokenNonce == "" || conn.WrappedDEK == "" {
		return nil, errors.New("missing encrypted token")
	}
	aad := fmtAAD(conn.UserID, conn.ProviderKey, conn.ID, conn.RecordVersion)
	pt, err := s.vault.Decrypt(conn.TokenCiphertext, conn.TokenNonce, conn.WrappedDEK, conn.KeyVersion, aad)
	if err != nil {
		return nil, err
	}
	var tp tokenPayload
	if err := json.Unmarshal(pt, &tp); err != nil {
		return nil, err
	}
	return &tp, nil
}

func (s *Service) encryptConnToken(conn *connection, version int, tp *tokenPayload) (ct, nonce, wrapped, kv string, err error) {
	if s.vault == nil {
		return "", "", "", "", errors.New("vault not configured")
	}
	raw, err := json.Marshal(tp)
	if err != nil {
		return "", "", "", "", err
	}
	aad := fmtAAD(conn.UserID, conn.ProviderKey, conn.ID, version)
	return s.vault.Encrypt(raw, aad)
}

func (s *Service) tokenExpiresAt(conn *connection) (time.Time, bool) {
	if !conn.AccessExpiresAt.Valid || strings.TrimSpace(conn.AccessExpiresAt.String) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, conn.AccessExpiresAt.String)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (s *Service) needsRefresh(conn *connection, now time.Time) bool {
	exp, ok := s.tokenExpiresAt(conn)
	if !ok {
		return true
	}
	skew := s.RefreshSkew
	if skew < 0 {
		skew = 0
	}
	return !exp.After(now.Add(skew))
}

// ensureAccessToken returns a usable access token for the connection,
// refreshing proactively when the token is within the skew window.
func (s *Service) ensureAccessToken(ctx context.Context, connID string) (string, *connection, *domain.APIError) {
	conn, err := s.loadConnectionByID(ctx, connID)
	if err == sql.ErrNoRows {
		return "", nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	if err != nil {
		return "", nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
	}
	if apiErr := connectionBlockedError(conn); apiErr != nil {
		return "", conn, apiErr
	}
	now := time.Now().UTC()
	label := providerDisplayName(conn.ProviderKey)
	if !s.needsRefresh(conn, now) {
		tp, err := s.decryptConnToken(conn)
		if err != nil {
			s.markReauthCAS(ctx, conn)
			return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
		}
		if tp.AccessToken != "" {
			return tp.AccessToken, conn, nil
		}
	}
	return s.refreshAccessToken(ctx, connID, false, 0)
}

// refreshSingleFlights refreshes one connection at a time using a per-connection
// mutex plus a DB refresh lease and record_version CAS. Concurrent callers that
// waited on the mutex re-read the connection and reuse the fresh token.
func (s *Service) refreshAccessToken(ctx context.Context, connID string, force bool, usedVersion int) (string, *connection, *domain.APIError) {
	lock := s.connMutex(connID)
	lock.Lock()
	defer lock.Unlock()

	conn, err := s.loadConnectionByID(ctx, connID)
	if err == sql.ErrNoRows {
		return "", nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	if err != nil {
		return "", nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
	}
	if apiErr := connectionBlockedError(conn); apiErr != nil {
		return "", conn, apiErr
	}
	now := time.Now().UTC()
	// Another caller already rotated the token after the 401 we observed.
	if force && usedVersion > 0 && conn.RecordVersion > usedVersion {
		tp, derr := s.decryptConnToken(conn)
		if derr == nil && tp.AccessToken != "" {
			return tp.AccessToken, conn, nil
		}
	}
	label := providerDisplayName(conn.ProviderKey)
	if !force && !s.needsRefresh(conn, now) {
		tp, derr := s.decryptConnToken(conn)
		if derr == nil && tp.AccessToken != "" {
			return tp.AccessToken, conn, nil
		}
		s.markReauthCAS(ctx, conn)
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
	}

	tp, err := s.decryptConnToken(conn)
	if err != nil {
		s.markReauthCAS(ctx, conn)
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
	}
	if strings.TrimSpace(tp.RefreshToken) == "" {
		if !force {
			if exp, ok := s.tokenExpiresAt(conn); ok && exp.After(now) && tp.AccessToken != "" {
				return tp.AccessToken, conn, nil
			}
		}
		s.markReauthCAS(ctx, conn)
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
	}

	// Acquire cross-instance DB lease with CAS on (record_version, lease).
	leaseUntil := now.Add(30 * time.Second).Format(time.RFC3339Nano)
	leaseAcquired := false
	expectedLease := ""
	if conn.RefreshLeaseUntil.Valid {
		expectedLease = conn.RefreshLeaseUntil.String
	}
	for range 100 {
		if conn.RefreshLeaseUntil.Valid && conn.RefreshLeaseUntil.String != "" {
			if leaseExp, ok := parseTime(conn.RefreshLeaseUntil.String); ok && leaseExp.After(time.Now().UTC()) {
				select {
				case <-ctx.Done():
					return "", conn, domain.NewAPIError(http.StatusRequestTimeout, domain.CodeInternalError, "刷新令牌等待超时", true)
				case <-time.After(50 * time.Millisecond):
				}
				conn, err = s.loadConnectionByID(ctx, connID)
				if err != nil {
					return "", nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
				}
				if apiErr := connectionBlockedError(conn); apiErr != nil {
					return "", conn, apiErr
				}
				continue
			}
		}
		res, uerr := s.db.Exec(ctx, `
			UPDATE cloud_connections SET refresh_lease_until = ?
			WHERE id = ? AND record_version = ? AND status = 'connected'
			  AND COALESCE(refresh_lease_until, '') = ?
		`, leaseUntil, conn.ID, conn.RecordVersion, expectedLease)
		if uerr != nil {
			return "", conn, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "获取刷新租约失败", true)
		}
		if n, _ := res.RowsAffected(); n == 1 {
			leaseAcquired = true
			break
		}
		// Another instance changed the lease/record; re-read and maybe reuse token.
		conn, err = s.loadConnectionByID(ctx, connID)
		if err != nil {
			return "", nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
		}
		if apiErr := connectionBlockedError(conn); apiErr != nil {
			return "", conn, apiErr
		}
		if !force && !s.needsRefresh(conn, time.Now().UTC()) {
			if tp2, derr := s.decryptConnToken(conn); derr == nil && tp2.AccessToken != "" {
				return tp2.AccessToken, conn, nil
			}
		}
		expectedLease = ""
		if conn.RefreshLeaseUntil.Valid {
			expectedLease = conn.RefreshLeaseUntil.String
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !leaseAcquired {
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeRateLimited, "令牌刷新竞争超时", true)
	}

	// Re-read the latest record after acquiring lease to ensure freshness.
	latest, err := s.loadConnectionByID(ctx, connID)
	if err != nil {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
	}
	conn = latest
	if apiErr := connectionBlockedError(conn); apiErr != nil {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", conn, apiErr
	}

	clientID, clientSecret, tokenURL, _ := s.providerKeyConfigFor(ctx, conn.ProviderKey)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", tp.RefreshToken)
	if clientID != "" {
		form.Set("client_id", clientID)
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if rerr != nil {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", conn, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "刷新 "+label+" 令牌失败", true)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, derr := s.httpClient.Do(req)
	if derr != nil {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", conn, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "刷新 "+label+" 令牌失败", true)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	var tokResp struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		_ = json.Unmarshal(trimmed, &tokResp)
	} else if vals, perr := url.ParseQuery(string(trimmed)); perr == nil && len(vals) > 0 {
		tokResp.AccessToken = vals.Get("access_token")
		tokResp.RefreshToken = vals.Get("refresh_token")
		tokResp.TokenType = vals.Get("token_type")
		tokResp.Scope = vals.Get("scope")
		tokResp.Error = vals.Get("error")
		if v := vals.Get("expires_in"); v != "" {
			_, _ = fmt.Sscan(v, &tokResp.ExpiresIn)
		}
	}

	isInvalidGrant := strings.EqualFold(tokResp.Error, "invalid_grant") ||
		((resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) && tokResp.Error == "")
	if isInvalidGrant {
		// Authorization revoked/expired: mark reauth exactly once and never loop.
		if s.markReauthCAS(ctx, conn) {
			return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
		}
		reloaded, lerr := s.loadConnectionByID(ctx, connID)
		if lerr == nil && reloaded.Status == domain.ConnConnected {
			if tp2, derr := s.decryptConnToken(reloaded); derr == nil && tp2.AccessToken != "" && !s.needsRefresh(reloaded, time.Now().UTC()) {
				return tp2.AccessToken, reloaded, nil
			}
		}
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
	}
	if resp.StatusCode >= 400 || tokResp.Error != "" {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		if resp.StatusCode == http.StatusTooManyRequests {
			apiErr := domain.NewAPIError(http.StatusTooManyRequests, domain.CodeRateLimited, label+" 令牌刷新被限流", true)
			ra := 1
			apiErr.RetryAfterSeconds = &ra
			return "", conn, apiErr
		}
		return "", conn, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "刷新 "+label+" 令牌失败", true)
	}
	if tokResp.AccessToken == "" {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", conn, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, label+" 令牌响应无效", true)
	}

	newVersion := conn.RecordVersion + 1
	updated := tokenPayload{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tp.RefreshToken,
		TokenType:    tp.TokenType,
		Scope:        tp.Scope,
	}
	if tokResp.RefreshToken != "" {
		updated.RefreshToken = tokResp.RefreshToken
	}
	if tokResp.TokenType != "" {
		updated.TokenType = tokResp.TokenType
	}
	if tokResp.Scope != "" {
		updated.Scope = tokResp.Scope
	}
	if updated.TokenType == "" {
		updated.TokenType = "Bearer"
	}
	ct, nonce, wrapped, kv, eerr := s.encryptConnToken(conn, newVersion, &updated)
	if eerr != nil {
		s.releaseRefreshLease(ctx, connID, conn.RecordVersion)
		return "", conn, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "加密刷新后的令牌失败", true)
	}
	expiresIn := tokResp.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	accessExp := time.Now().UTC().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339Nano)
	res, uerr := s.db.Exec(ctx, `
		UPDATE cloud_connections SET
			token_ciphertext = ?, token_nonce = ?, wrapped_dek = ?, key_version = ?, record_version = ?,
			access_expires_at = ?, status = 'connected', last_error_code = '', refresh_lease_until = NULL,
			revoke_attempts = 0, updated_at = ?
		WHERE id = ? AND record_version = ? AND status IN ('connected', 'reauth_required')
	`, ct, nonce, wrapped, kv, newVersion, accessExp, nowStr, conn.ID, conn.RecordVersion)
	if uerr != nil {
		return "", conn, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存刷新后的令牌失败", true)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Another instance/action changed the row. Re-read to fence against
		// disconnect and to reuse a winning refresh from another worker.
		reloaded, lerr := s.loadConnectionByID(ctx, connID)
		if lerr == nil {
			switch reloaded.Status {
			case domain.ConnDisconnecting, domain.ConnDisconnected:
				return "", reloaded, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, "该云盘连接已断开，请重新连接", false)
			case domain.ConnReauthReq:
				return "", reloaded, domain.NewAPIError(http.StatusConflict, domain.CodeDriveReauthReq, label+" 授权已失效，请重新连接", false)
			}
			if tp2, derr := s.decryptConnToken(reloaded); derr == nil && tp2.AccessToken != "" {
				return tp2.AccessToken, reloaded, nil
			}
		}
		return "", conn, domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "令牌刷新冲突，请重试", true)
	}
	updatedConn := *conn
	updatedConn.TokenCiphertext = ct
	updatedConn.TokenNonce = nonce
	updatedConn.WrappedDEK = wrapped
	updatedConn.KeyVersion = kv
	updatedConn.RecordVersion = newVersion
	updatedConn.AccessExpiresAt = sql.NullString{String: accessExp, Valid: true}
	updatedConn.RefreshLeaseUntil = sql.NullString{}
	updatedConn.LastErrorCode = ""
	updatedConn.Status = domain.ConnConnected
	updatedConn.UpdatedAt = nowStr
	return tokResp.AccessToken, &updatedConn, nil
}

func (s *Service) releaseRefreshLease(ctx context.Context, connID string, version int) {
	_, _ = s.db.Exec(ctx, `
		UPDATE cloud_connections SET refresh_lease_until = NULL
		WHERE id = ? AND record_version = ?
	`, connID, version)
}

// markReauthCAS atomically flips the connection to reauth_required (CAS on
// record_version) and pauses active Drive jobs for that user/connection.
func (s *Service) markReauthCAS(ctx context.Context, conn *connection) bool {
	marked := false
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_ = s.db.WithTx(ctx, func(tx *db.Tx) error {
		res, err := tx.Exec(ctx, `
			UPDATE cloud_connections SET
				status = 'reauth_required', last_error_code = 'DRIVE_REAUTH_REQUIRED',
				refresh_lease_until = NULL, updated_at = ?
			WHERE id = ? AND record_version = ? AND status = 'connected'
		`, now, conn.ID, conn.RecordVersion)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			marked = true
		}
		// Pause active Drive jobs strictly for this connection (queued/running).
		pattern := `%` + conn.ID + `%`
		_, err = tx.Exec(ctx, `
			UPDATE jobs SET status = 'paused', error_code = 'DRIVE_REAUTH_REQUIRED',
				error_message = ?, updated_at = ?
			WHERE user_id = ? AND status IN ('queued', 'running')
			  AND payload_json LIKE ?
		`, providerDisplayName(conn.ProviderKey)+" 授权已失效，请重新连接", now, conn.UserID, pattern)
		return err
	})
	return marked
}

// refreshAfterUnauthorized forces a single refresh after a 401 from Drive.
func (s *Service) refreshAfterUnauthorized(ctx context.Context, conn *connection) (string, *connection, *domain.APIError) {
	return s.refreshAccessToken(ctx, conn.ID, true, conn.RecordVersion)
}

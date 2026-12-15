package drive

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const driveManagePermissionsURL = "https://myaccount.google.com/permissions"

type disconnectResponse struct {
	Status            string `json:"status"`
	LocalDisconnected bool   `json:"local_disconnected"`
	RemoteRevoked     bool   `json:"remote_revoked"`
	ManageURL         string `json:"manage_url"`
}

func (s *Service) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	conn, apiErr := s.getOwnedConnection(r.Context(), r)
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	principal := domain.PrincipalFromContext(r.Context())
	res, apiErr := s.Disconnect(r.Context(), principal.UserID, conn.ID, httpwrap.RequestID(r.Context()))
	if apiErr != nil {
		httpwrap.WriteError(w, r, apiErr)
		return
	}
	s.audit(r.Context(), "drive.disconnect_request", principal.UserID, principal.Role, "cloud_connection", conn.ID, "", map[string]any{
		"status": res.Status, "local_disconnected": res.LocalDisconnected, "remote_revoked": res.RemoteRevoked,
	})
	httpwrap.WriteJSON(w, r, http.StatusOK, res)
}

// Disconnect immediately blocks the connection locally, clears cached remote
// items, and attempts to revoke the upstream token. If revocation fails the
// encrypted token record is retained for bounded background retry.
func (s *Service) Disconnect(ctx context.Context, userID, connID, reqID string) (*disconnectResponse, *domain.APIError) {
	conn, err := s.loadConnectionByID(ctx, connID)
	if err == sql.ErrNoRows || (err == nil && conn.UserID != userID) {
		return nil, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "连接不存在或无权访问", false)
	}
	if err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "读取云盘连接失败", true)
	}
	manageURL := providerManageURL(conn.ProviderKey)
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if conn.Status == domain.ConnDisconnected && conn.TokenCiphertext == "" {
		return &disconnectResponse{
			Status:            domain.ConnDisconnected,
			LocalDisconnected: true,
			RemoteRevoked:     true,
			ManageURL:         manageURL,
		}, nil
	}

	// Immediately fence the connection and wipe local cached remote items.
	err = s.db.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE cloud_connections SET status = 'disconnecting', refresh_lease_until = NULL, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, nowStr, connID, userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM remote_items WHERE connection_id = ? AND user_id = ?`, connID, userID)
		return err
	})
	if err != nil {
		return nil, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "更新云连接状态失败", true)
	}
	conn.Status = domain.ConnDisconnecting

	revokeRequired := providerHasRemoteRevoke(conn.ProviderKey)
	revokeToken := ""
	var tp *tokenPayload
	if conn.TokenCiphertext != "" {
		dec, derr := s.decryptConnToken(conn)
		if derr != nil {
			// Token is unrecoverable; wipe the unusable record and finish local disconnect.
			s.wipeDisconnected(ctx, connID, "REVOKE_UNCONFIRMED")
			return &disconnectResponse{
				Status:            domain.ConnDisconnected,
				LocalDisconnected: true,
				RemoteRevoked:     false,
				ManageURL:         manageURL,
			}, nil
		}
		tp = dec
		if revokeRequired {
			revokeToken = providerRevokeToken(conn.ProviderKey, tp)
		}
	}

	revoked := true
	if revokeRequired && revokeToken != "" {
		ok, _ := s.revokeUpstreamTokenFor(ctx, conn.ProviderKey, tp, revokeToken)
		revoked = ok
	}
	if revoked {
		s.wipeDisconnected(ctx, connID, "")
		s.audit(ctx, "drive.disconnect", userID, "", "cloud_connection", connID, "", map[string]any{
			"local_disconnected": true, "remote_revoked": true,
		})
		return &disconnectResponse{
			Status:            domain.ConnDisconnected,
			LocalDisconnected: true,
			RemoteRevoked:     true,
			ManageURL:         manageURL,
		}, nil
	}

	// Revoke failed: retain a revoke-only encrypted record (drop the access
	// token, keep only what is needed to revoke) for bounded background retry.
	newVersion := conn.RecordVersion + 1
	revokeOnly := &tokenPayload{TokenType: tp.TokenType}
	if tp.RefreshToken != "" {
		revokeOnly.RefreshToken = tp.RefreshToken
	} else {
		revokeOnly.AccessToken = tp.AccessToken
	}
	updateErr := error(nil)
	if ct, nonce, wrapped, kv, encErr := s.encryptConnToken(conn, newVersion, revokeOnly); encErr == nil {
		_, updateErr = s.db.Exec(ctx, `
			UPDATE cloud_connections SET
				status = 'disconnecting', last_error_code = 'DRIVE_REVOKE_PENDING',
				revoke_attempts = revoke_attempts + 1,
				token_ciphertext = ?, token_nonce = ?, wrapped_dek = ?, key_version = ?, record_version = ?,
				access_expires_at = NULL, refresh_lease_until = NULL, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, ct, nonce, wrapped, kv, newVersion, nowStr, connID, userID)
	} else {
		updateErr = encErr
		_, _ = s.db.Exec(ctx, `
			UPDATE cloud_connections SET
				status = 'disconnecting', last_error_code = 'DRIVE_REVOKE_PENDING',
				revoke_attempts = revoke_attempts + 1, refresh_lease_until = NULL, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, nowStr, connID, userID)
	}
	if updateErr != nil {
		s.audit(ctx, "drive.disconnect_persist_failed", userID, "", "cloud_connection", connID, "error", map[string]any{
			"local_disconnected": true,
		})
	}
	enqueued := false
	if s.jobs != nil {
		if _, jerr := s.jobs.Enqueue(ctx, userID, "revoke_drive_token", map[string]any{
			"connection_id": connID,
		}, reqID); jerr != nil {
			s.audit(ctx, "drive.disconnect_enqueue_failed", userID, "", "cloud_connection", connID, "error", map[string]any{
				"enqueue_failed": true,
			})
		} else {
			enqueued = true
		}
	}
	s.audit(ctx, "drive.disconnect_pending", userID, "", "cloud_connection", connID, "warn", map[string]any{
		"local_disconnected": true, "remote_revoked": false, "revoke_job_enqueued": enqueued, "manage_url": manageURL,
	})
	return &disconnectResponse{
		Status:            domain.ConnDisconnecting,
		LocalDisconnected: true,
		RemoteRevoked:     false,
		ManageURL:         manageURL,
	}, nil
}

func (s *Service) wipeDisconnected(ctx context.Context, connID, lastError string) {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_ = s.db.WithTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE cloud_connections SET
				status = 'disconnected', token_ciphertext = '', token_nonce = '', wrapped_dek = '',
				key_version = 'v1', access_expires_at = NULL, refresh_lease_until = NULL,
				revoke_attempts = 0, last_error_code = ?, updated_at = ?
			WHERE id = ?
		`, lastError, nowStr, connID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM remote_items WHERE connection_id = ?`, connID)
		return err
	})
}

func providerHasRemoteRevoke(providerKey string) bool {
	switch providerKey {
	case providerGoogleDrive, providerDropbox, providerBox:
		return true
	default:
		return false
	}
}

func providerRevokeToken(providerKey string, tp *tokenPayload) string {
	if tp == nil {
		return ""
	}
	if providerKey == providerDropbox {
		if tp.AccessToken != "" {
			return tp.AccessToken
		}
		return tp.RefreshToken
	}
	if tp.RefreshToken != "" {
		return tp.RefreshToken
	}
	return tp.AccessToken
}

func (s *Service) revokeUpstreamTokenFor(ctx context.Context, providerKey string, tp *tokenPayload, token string) (bool, error) {
	switch providerKey {
	case providerDropbox:
		return s.revokeDropboxToken(ctx, token)
	case providerBox:
		return s.revokeBoxToken(ctx, tp, token)
	case providerGoogleDrive:
		return s.revokeUpstreamToken(ctx, token)
	default:
		return true, nil
	}
}

func (s *Service) revokeDropboxToken(ctx context.Context, token string) (bool, error) {
	_, _, _, revokeURL := s.providerKeyConfigFor(ctx, providerDropbox)
	if revokeURL == "" {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, nil
	}
	lower := strings.ToLower(string(body))
	if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest) &&
		(strings.Contains(lower, "invalid_access_token") || strings.Contains(lower, "expired_access_token")) {
		return true, nil
	}
	return false, nil
}

func (s *Service) revokeBoxToken(ctx context.Context, tp *tokenPayload, token string) (bool, error) {
	clientID, clientSecret, _, revokeURL := s.providerKeyConfigFor(ctx, providerBox)
	if revokeURL == "" {
		return false, nil
	}
	form := url.Values{}
	form.Set("token", token)
	if tp != nil && tp.RefreshToken != "" {
		form.Set("refresh_token", tp.RefreshToken)
	}
	if clientID != "" {
		form.Set("client_id", clientID)
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	lower := strings.ToLower(string(body))
	if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) &&
		(strings.Contains(lower, "invalid_grant") || strings.Contains(lower, "invalid_token")) {
		return true, nil
	}
	return false, nil
}

func (s *Service) revokeUpstreamToken(ctx context.Context, token string) (bool, error) {
	_, _, _, revokeURL := s.providerKeyConfigFor(ctx, providerGoogleDrive)
	form := url.Values{}
	form.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, nil
	}
	// Google returns 400 invalid_token when the grant is already revoked/invalid.
	if resp.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(string(body)), "invalid_token") {
		return true, nil
	}
	return false, nil
}

// HandleRevokeJob executes bounded background retries for failed Drive token
// revocation. Register with jobs.Runner for kind "revoke_drive_token".
func (s *Service) HandleRevokeJob(ctx context.Context, payload map[string]any) error {
	connID := ""
	if v, ok := payload["connection_id"].(string); ok {
		connID = v
	}
	if connID == "" {
		if v, ok := payload["id"].(string); ok {
			connID = v
		}
	}
	if connID == "" {
		return nil
	}
	conn, err := s.loadConnectionByID(ctx, connID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if conn.Status == domain.ConnDisconnected {
		return nil
	}
	if conn.Status != domain.ConnDisconnecting {
		return nil
	}
	if conn.TokenCiphertext == "" {
		s.wipeDisconnected(ctx, connID, "")
		return nil
	}
	if !providerHasRemoteRevoke(conn.ProviderKey) {
		s.wipeDisconnected(ctx, connID, "")
		return nil
	}
	tp, derr := s.decryptConnToken(conn)
	if derr != nil {
		s.wipeDisconnected(ctx, connID, "REVOKE_UNCONFIRMED")
		return nil
	}
	token := providerRevokeToken(conn.ProviderKey, tp)
	revoked, rerr := s.revokeUpstreamTokenFor(ctx, conn.ProviderKey, tp, token)
	if revoked {
		s.wipeDisconnected(ctx, connID, "")
		s.audit(ctx, "drive.revoke", "system", "system", "cloud_connection", connID, "", map[string]any{
			"remote_revoked": true,
		})
		return nil
	}
	attempts := conn.RevokeAttempts + 1
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = s.db.Exec(ctx, `
		UPDATE cloud_connections SET revoke_attempts = ?, last_error_code = 'DRIVE_REVOKE_PENDING', updated_at = ?
		WHERE id = ?
	`, attempts, nowStr, connID)
	maxAttempts := s.MaxRevokeAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if attempts >= maxAttempts {
		// Bounded retry exhausted; keep pending record for operator visibility.
		return nil
	}
	if rerr != nil {
		return rerr
	}
	return &revokeRetryError{attempts: attempts}
}

type revokeRetryError struct {
	attempts int
}

func (e *revokeRetryError) Error() string {
	return "drive token revocation failed; will retry"
}

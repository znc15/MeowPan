package oauth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

const (
	defaultMIAOMCBaseURL       = "https://passport.miaomc.cn/api/v1"
	defaultMIAOMCAppIDHeader   = "x-miaomc-app-id"
	defaultMIAOMCNonceHeader   = "x-miaomc-app-nonce"
	defaultMIAOMCSigHeader     = "x-miaomc-signature"
	defaultMIAOMCExpiredHeader = "x-miaomc-signature-expired-at"
	defaultMIAOMCIntroHeader   = "x-miaomc-introspect"
)

type miaomcHeaderNames struct {
	appID      string
	nonce      string
	signature  string
	expiredAt  string
	introspect string
}

func (p *providerRow) miaomcHeaderNames() miaomcHeaderNames {
	h := miaomcHeaderNames{
		appID:      defaultMIAOMCAppIDHeader,
		nonce:      defaultMIAOMCNonceHeader,
		signature:  defaultMIAOMCSigHeader,
		expiredAt:  defaultMIAOMCExpiredHeader,
		introspect: defaultMIAOMCIntroHeader,
	}
	if p.MIAOMCHeaders != nil {
		if v := strings.TrimSpace(p.MIAOMCHeaders.AppID); v != "" {
			h.appID = v
		}
		if v := strings.TrimSpace(p.MIAOMCHeaders.Nonce); v != "" {
			h.nonce = v
		}
		if v := strings.TrimSpace(p.MIAOMCHeaders.Signature); v != "" {
			h.signature = v
		}
		if v := strings.TrimSpace(p.MIAOMCHeaders.ExpiredAt); v != "" {
			h.expiredAt = v
		}
		if v := strings.TrimSpace(p.MIAOMCHeaders.Introspect); v != "" {
			h.introspect = v
		}
	}
	return h
}

func (p *providerRow) miaomcBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"); base != "" {
		return base
	}
	if auth := strings.TrimSpace(p.AuthURL); auth != "" {
		if idx := strings.Index(auth, "/oauth/ticket/generate"); idx > 0 {
			return strings.TrimRight(auth[:idx], "/")
		}
	}
	return defaultMIAOMCBaseURL
}

func miaomcSign(appID, appSecret, nonce string, expiredAt int64, rawBody string) string {
	signStr := fmt.Sprintf("%s:%s:%d:%s", appID, nonce, expiredAt, rawBody)
	mac := hmac.New(sha256.New, []byte(appSecret))
	_, _ = mac.Write([]byte(signStr))
	return hex.EncodeToString(mac.Sum(nil))
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// flexString accepts JSON string or numeric values without failing decoding.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(string(trimmed))
	return nil
}

func miaomcStatusFailed(status any) bool {
	switch v := status.(type) {
	case bool:
		return !v
	case string:
		l := strings.ToLower(strings.TrimSpace(v))
		return l == "error" || l == "fail" || l == "failed" || l == "false"
	default:
		return false
	}
}

var (
	errMIAOMCCredentials = errors.New("miaomc credentials not configured")
	errMIAOMCEndpoint    = errors.New("invalid miaomc endpoint")
	errMIAOMCRequest     = errors.New("miaomc request failed")
	errMIAOMCRead        = errors.New("miaomc response read failed")
	errMIAOMCDecode      = errors.New("miaomc response decode failed")
)

type miaomcStatusError struct {
	code int
}

func (e *miaomcStatusError) Error() string {
	return fmt.Sprintf("miaomc status %d", e.code)
}

func (p *providerRow) miaomcRequiresEmail() bool {
	return p.RequireEmail != nil && *p.RequireEmail
}

func classifyMIAOMCReason(err error) string {
	if err == nil {
		return "unknown"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var st *miaomcStatusError
	if errors.As(err, &st) {
		switch {
		case st.code >= 500:
			return "status_5xx"
		case st.code == http.StatusUnauthorized || st.code == http.StatusForbidden:
			return "status_401_403"
		case st.code >= 400:
			return "status_4xx"
		default:
			return "status_unexpected"
		}
	}
	switch {
	case errors.Is(err, errMIAOMCCredentials):
		return "credentials_missing"
	case errors.Is(err, errMIAOMCEndpoint):
		return "invalid_endpoint"
	case errors.Is(err, errMIAOMCRead):
		return "read_failed"
	case errors.Is(err, errMIAOMCDecode):
		return "decode_failed"
	case errors.Is(err, errMIAOMCRequest):
		return "network_error"
	default:
		return "exchange_failed"
	}
}

func (s *Service) miaomcRequest(ctx context.Context, prov *providerRow, method, path, introspectToken string, payload any, out any) error {
	secret := s.resolveClientSecret(prov)
	if prov.ClientID == "" || secret == "" {
		return errMIAOMCCredentials
	}
	var rawBody []byte
	var bodyReader io.Reader
	if payload != nil {
		var err error
		rawBody, err = json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(rawBody)
	}
	endpoint := prov.miaomcBaseURL() + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return errMIAOMCEndpoint
	}
	headers := prov.miaomcHeaderNames()
	nonce := uuid.NewString()
	expiredAt := time.Now().Unix() + 30
	sig := miaomcSign(prov.ClientID, secret, nonce, expiredAt, string(rawBody))
	req.Header.Set(headers.appID, prov.ClientID)
	req.Header.Set(headers.nonce, nonce)
	req.Header.Set(headers.signature, sig)
	req.Header.Set(headers.expiredAt, strconv.FormatInt(expiredAt, 10))
	if introspectToken != "" {
		req.Header.Set(headers.introspect, introspectToken)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MeowPan")

	resp, err := s.identityClient(prov).Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", errMIAOMCRequest, context.DeadlineExceeded)
		}
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("%w: %w", errMIAOMCRequest, context.Canceled)
		}
		return errMIAOMCRequest
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errMIAOMCRead
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &miaomcStatusError{code: resp.StatusCode}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return errMIAOMCDecode
	}
	return nil
}

func (s *Service) startMIAOMC(w http.ResponseWriter, r *http.Request, prov *providerRow, purpose, sessionID, userID, returnTo string) {
	var resp struct {
		Status  any    `json:"status"`
		Code    any    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Ticket     string `json:"ticket"`
			RedirectTo string `json:"redirect_to"`
		} `json:"data"`
	}
	err := s.miaomcRequest(r.Context(), prov, http.MethodPost, "/oauth/ticket/generate", "", struct {
		RedirectURL string `json:"redirect_url"`
	}{RedirectURL: prov.RedirectURI}, &resp)
	if err != nil || miaomcStatusFailed(resp.Status) || strings.TrimSpace(resp.Data.Ticket) == "" || !isValidHTTPURL(resp.Data.RedirectTo) {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusBadGateway, domain.CodeProviderError, "无法创建 MIAOMC 授权票据", true))
		return
	}

	ticket := strings.TrimSpace(resp.Data.Ticket)
	stateHash := sha256Hex(ticket)
	now := time.Now().UTC()
	expiresAt := now.Add(oauthStateTTL)
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO oauth_states (state_hash, session_id, user_id, provider_key, purpose, redirect_uri, return_to, code_verifier_enc, nonce, expires_at, consumed_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', '', ?, NULL, ?)
	`, stateHash, sessionID, userID, prov.ProviderKey, purpose, prov.RedirectURI, returnTo, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusInternalServerError, domain.CodeInternalError, "保存授权状态失败", true))
		return
	}

	httpwrap.WriteJSON(w, r, http.StatusOK, struct {
		AuthorizeURL   string `json:"authorize_url"`
		StateExpiresAt string `json:"state_expires_at"`
	}{
		AuthorizeURL:   strings.TrimSpace(resp.Data.RedirectTo),
		StateExpiresAt: expiresAt.Format(time.RFC3339Nano),
	})
}

func (s *Service) completeMIAOMCCallback(ctx context.Context, prov *providerRow, ticket string) (*externalIdentity, error) {
	var redeemResp struct {
		Status  any    `json:"status"`
		Code    any    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			IntrospectToken string `json:"introspect_token"`
		} `json:"data"`
	}
	if err := s.miaomcRequest(ctx, prov, http.MethodPost, "/oauth/ticket/redeem", "", struct {
		Ticket string `json:"ticket"`
	}{Ticket: ticket}, &redeemResp); err != nil {
		return nil, &oauthExchangeError{stage: "ticket_redeem", reason: classifyMIAOMCReason(err), err: err}
	}
	token := strings.TrimSpace(redeemResp.Data.IntrospectToken)
	if miaomcStatusFailed(redeemResp.Status) || token == "" {
		return nil, &oauthExchangeError{stage: "ticket_redeem", reason: "status_failed", err: errors.New("miaomc ticket redeem failed")}
	}

	type miaomcRequiredData struct {
		DisplayName string `json:"display_name"`
		Username    string `json:"username"`
		Email       string `json:"email"`
		Player      *struct {
			UUID string `json:"uuid"`
			Name string `json:"name"`
		} `json:"player"`
	}
	var introspectResp struct {
		Status  any    `json:"status"`
		Code    any    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			IntrospectData struct {
				AppID        flexString          `json:"app_id"`
				AppScope     []string            `json:"app_scope"`
				SubjectType  string              `json:"subject_type"`
				SubjectID    flexString          `json:"subject_id"`
				SubjectName  string              `json:"subject_name"`
				RequiredData *miaomcRequiredData `json:"required_data"`
			} `json:"introspect_data"`
			RequiredData miaomcRequiredData `json:"required_data"`
		} `json:"data"`
	}
	if err := s.miaomcRequest(ctx, prov, http.MethodGet, "/oauth/introspect/redeem", token, nil, &introspectResp); err != nil {
		return nil, &oauthExchangeError{stage: "introspect_redeem", reason: classifyMIAOMCReason(err), err: err}
	}
	if miaomcStatusFailed(introspectResp.Status) {
		return nil, &oauthExchangeError{stage: "introspect_redeem", reason: "status_failed", err: errors.New("miaomc introspect redeem failed")}
	}
	info := introspectResp.Data.IntrospectData
	reqData := introspectResp.Data.RequiredData
	if info.RequiredData != nil {
		if strings.TrimSpace(reqData.DisplayName) == "" {
			reqData.DisplayName = info.RequiredData.DisplayName
		}
		if strings.TrimSpace(reqData.Username) == "" {
			reqData.Username = info.RequiredData.Username
		}
		if strings.TrimSpace(reqData.Email) == "" {
			reqData.Email = info.RequiredData.Email
		}
		if reqData.Player == nil {
			reqData.Player = info.RequiredData.Player
		}
	}
	if appID := strings.TrimSpace(string(info.AppID)); appID != "" && appID != prov.ClientID {
		return nil, &oauthExchangeError{stage: "introspect_redeem", reason: "app_id_mismatch", err: errors.New("miaomc app_id mismatch")}
	}
	subjectID := strings.TrimSpace(string(info.SubjectID))
	if subjectID == "" {
		return nil, &oauthExchangeError{stage: "introspect_redeem", reason: "missing_subject", err: errors.New("miaomc missing subject_id")}
	}
	subjectType := strings.TrimSpace(info.SubjectType)
	subject := subjectID
	if subjectType != "" {
		subject = subjectType + ":" + subjectID
	}

	email := strings.TrimSpace(reqData.Email)
	hasEmailScope := false
	for _, sc := range info.AppScope {
		if strings.TrimSpace(sc) == "passport:identity:email" {
			hasEmailScope = true
			break
		}
	}
	if email == "" && (hasEmailScope || (len(info.AppScope) == 0 && prov.miaomcRequiresEmail())) {
		// Best-effort request for optional email scope; ignore failures if app lacks email permission.
		var reqEmailResp struct {
			Status any `json:"status"`
			Data   struct {
				Email        string `json:"email"`
				Value        string `json:"value"`
				RequiredData *struct {
					Email string `json:"email"`
				} `json:"required_data"`
			} `json:"data"`
		}
		if err := s.miaomcRequest(ctx, prov, http.MethodPost, "/oauth/introspect/require", token, struct {
			Required string `json:"required"`
		}{Required: "email"}, &reqEmailResp); err == nil && !miaomcStatusFailed(reqEmailResp.Status) {
			nestedEmail := ""
			if reqEmailResp.Data.RequiredData != nil {
				nestedEmail = reqEmailResp.Data.RequiredData.Email
			}
			email = firstNonEmptyStr(reqEmailResp.Data.Email, nestedEmail, reqEmailResp.Data.Value)
		}
	}

	playerName := ""
	if reqData.Player != nil {
		playerName = reqData.Player.Name
	}
	displayName := firstNonEmptyStr(reqData.DisplayName, info.SubjectName, reqData.Username, playerName, subjectID)

	ident := &externalIdentity{
		Issuer:      prov.miaomcBaseURL() + "/" + prov.ClientID,
		Subject:     subject,
		DisplayName: displayName,
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email != "" {
		if a, e := mail.ParseAddress(email); e == nil && a.Address == email {
			ident.Email = email
			ident.EmailVerified = true
		}
	}
	return ident, nil
}

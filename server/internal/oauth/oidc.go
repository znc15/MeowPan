package oauth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type jwksCacheEntry struct {
	keys      map[string]jwk
	all       []jwk
	fetchedAt time.Time
}

type jwksCache struct {
	mu      sync.Mutex
	entries map[string]*jwksCacheEntry
	ttl     time.Duration
}

func newJWKSCache() *jwksCache {
	return &jwksCache{
		entries: make(map[string]*jwksCacheEntry),
		ttl:     time.Hour,
	}
}

func (c *jwksCache) fetch(ctx context.Context, client *http.Client, jwksURL string) (*jwksCacheEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jwks fetch: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("jwks read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks fetch status %d", resp.StatusCode)
	}
	var payload struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("jwks decode: %w", err)
	}
	entry := &jwksCacheEntry{
		keys:      make(map[string]jwk, len(payload.Keys)),
		all:       payload.Keys,
		fetchedAt: time.Now(),
	}
	for _, k := range payload.Keys {
		if k.Kid != "" {
			entry.keys[k.Kid] = k
		}
	}
	c.mu.Lock()
	c.entries[jwksURL] = entry
	c.mu.Unlock()
	return entry, nil
}

// get returns the JWK for kid. A cold cache fetches once; an unknown kid on a
// fresh cache triggers exactly one refresh before failing.
func (c *jwksCache) get(ctx context.Context, client *http.Client, jwksURL, kid string, forceRefresh bool) (jwk, error) {
	if jwksURL == "" {
		return jwk{}, errors.New("jwks url not configured")
	}
	if !forceRefresh {
		c.mu.Lock()
		entry, ok := c.entries[jwksURL]
		fresh := ok && time.Since(entry.fetchedAt) <= c.ttl
		if fresh {
			if k, found := entry.keys[kid]; found {
				c.mu.Unlock()
				return k, nil
			}
		}
		c.mu.Unlock()
		// Cold, stale, or unknown kid: fetch once (refresh).
		entry, err := c.fetch(ctx, client, jwksURL)
		if err != nil {
			return jwk{}, err
		}
		if k, found := entry.keys[kid]; found {
			return k, nil
		}
		return jwk{}, fmt.Errorf("unknown signing key kid %q", kid)
	}
	entry, err := c.fetch(ctx, client, jwksURL)
	if err != nil {
		return jwk{}, err
	}
	if k, ok := entry.keys[kid]; ok {
		return k, nil
	}
	return jwk{}, fmt.Errorf("unknown signing key kid %q", kid)
}

type oidcVerifyOptions struct {
	EntraAuthority  string
	Issuer          string
	ClientID        string
	Nonce           string
	TenantID        string
	TenantWhitelist []string
	Now             time.Time
	Leeway          time.Duration
}

type idTokenClaims struct {
	Raw           map[string]any
	Issuer        string
	Subject       string
	Audience      []string
	AuthorizedPty string
	ExpiresAt     int64
	IssuedAt      int64
	Nonce         string
	Email         string
	EmailVerified bool
	Name          string
	TenantID      string
	OID           string
}

// verifyIDToken verifies a compact JWS ID token against JWKS and validates
// algorithm whitelist, signature, issuer, audience, expiry, nonce and tenant.
func verifyIDToken(ctx context.Context, client *http.Client, cache *jwksCache, jwksURL, rawToken string, opts oidcVerifyOptions) (*idTokenClaims, error) {
	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 {
		return nil, errors.New("id_token malformed")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("id_token header decode failed")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, errors.New("id_token header invalid")
	}
	switch header.Alg {
	case "RS256", "ES256", "ES384", "ES512":
	default:
		return nil, fmt.Errorf("id_token alg %q not allowed", header.Alg)
	}
	if header.Kid == "" {
		return nil, errors.New("id_token missing kid")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	key, err := cache.get(ctx, client, jwksURL, header.Kid, false)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("id_token signature decode failed")
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if err := verifyJWSSignature(header.Alg, key, signingInput, sig); err != nil {
		return nil, err
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("id_token payload decode failed")
	}
	dec := json.NewDecoder(strings.NewReader(string(payloadBytes)))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, errors.New("id_token payload invalid")
	}

	claims := &idTokenClaims{
		Raw:      raw,
		Issuer:   asString(raw["iss"]),
		Subject:  asString(raw["sub"]),
		Nonce:    asString(raw["nonce"]),
		Name:     asString(raw["name"]),
		TenantID: asString(raw["tid"]),
		OID:      asString(raw["oid"]),
	}
	claims.Audience = asStringSlice(raw["aud"])
	claims.AuthorizedPty = asString(raw["azp"])
	claims.Email = asString(raw["email"])
	claims.EmailVerified = asBool(raw["email_verified"])
	if v, ok := asInt64(raw["exp"]); ok {
		claims.ExpiresAt = v
	}
	if v, ok := asInt64(raw["iat"]); ok {
		claims.IssuedAt = v
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	leeway := opts.Leeway
	if leeway == 0 {
		leeway = 30 * time.Second
	}
	if opts.EntraAuthority != "" {
		const personal = "9188040d-6c67-4c5b-b112-36a304b66dad"
		if _, e := uuid.Parse(claims.TenantID); e != nil || len(claims.TenantID) != 36 || opts.EntraAuthority == "consumers" && claims.TenantID != personal || opts.EntraAuthority == "organizations" && claims.TenantID == personal {
			return nil, errors.New("unexpected tenant")
		}
		opts.Issuer = "https://login.microsoftonline.com/" + claims.TenantID + "/v2.0"
	}
	if opts.Issuer == "" || claims.Issuer != opts.Issuer {
		return nil, errors.New("id_token issuer mismatch")
	}
	if claims.Subject == "" {
		return nil, errors.New("id_token missing subject")
	}
	if claims.ExpiresAt == 0 {
		return nil, errors.New("id_token missing exp")
	}
	if now.Unix() > claims.ExpiresAt+int64(leeway/time.Second) {
		return nil, errors.New("id_token expired")
	}
	if v, ok := asInt64(raw["nbf"]); ok && now.Add(leeway).Unix() < v {
		return nil, errors.New("id_token not yet valid")
	}
	if opts.ClientID == "" || !containsString(claims.Audience, opts.ClientID) {
		return nil, errors.New("id_token audience mismatch")
	}
	if len(claims.Audience) > 1 && claims.AuthorizedPty != opts.ClientID {
		return nil, errors.New("id_token azp required for multiple audiences")
	}
	if claims.AuthorizedPty != "" && claims.AuthorizedPty != opts.ClientID {
		return nil, errors.New("id_token azp mismatch")
	}
	if opts.Nonce != "" {
		if len(claims.Nonce) != len(opts.Nonce) || subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(opts.Nonce)) != 1 {
			return nil, errors.New("id_token nonce mismatch")
		}
	}
	if opts.TenantID != "" && claims.TenantID != opts.TenantID {
		return nil, errors.New("id_token tenant mismatch")
	}
	if len(opts.TenantWhitelist) > 0 && !containsString(opts.TenantWhitelist, claims.TenantID) {
		return nil, errors.New("id_token tenant not allowed")
	}
	return claims, nil
}

func verifyJWSSignature(alg string, key jwk, signingInput, sig []byte) error {
	if key.Use != "" && key.Use != "sig" || key.Alg != "" && key.Alg != alg {
		return errors.New("unexpected signing key")
	}
	switch alg {
	case "RS256":
		if key.Kty != "" && key.Kty != "RSA" {
			return errors.New("jwk key type mismatch")
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(key.N)
		if err != nil || len(nBytes) == 0 {
			return errors.New("jwk invalid modulus")
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(key.E)
		if err != nil || len(eBytes) == 0 {
			return errors.New("jwk invalid exponent")
		}
		e := new(big.Int).SetBytes(eBytes)
		if !e.IsInt64() || e.Int64() <= 0 {
			return errors.New("jwk exponent out of range")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: int(e.Int64())}
		sum := sha256.Sum256(signingInput)
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
			return errors.New("id_token signature invalid")
		}
		return nil
	case "ES256", "ES384", "ES512":
		if key.Kty != "" && key.Kty != "EC" {
			return errors.New("jwk key type mismatch")
		}
		curve := elliptic.P256()
		var digest []byte
		switch alg {
		case "ES384":
			curve = elliptic.P384()
			sum := sha512.Sum384(signingInput)
			digest = sum[:]
		case "ES512":
			curve = elliptic.P521()
			sum := sha512.Sum512(signingInput)
			digest = sum[:]
		default:
			sum := sha256.Sum256(signingInput)
			digest = sum[:]
		}
		if key.Crv != curve.Params().Name {
			return errors.New("jwk curve not supported")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(key.X)
		if err != nil || len(xBytes) == 0 {
			return errors.New("jwk invalid x")
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(key.Y)
		if err != nil || len(yBytes) == 0 {
			return errors.New("jwk invalid y")
		}
		width := (curve.Params().BitSize + 7) / 8
		if len(sig) != 2*width || len(xBytes) != width || len(yBytes) != width {
			return errors.New("id_token ecdsa signature invalid length")
		}
		pub := &ecdsa.PublicKey{
			Curve: curve,
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		r := new(big.Int).SetBytes(sig[:width])
		s := new(big.Int).SetBytes(sig[width:])
		if !ecdsa.Verify(pub, digest, r, s) {
			return errors.New("id_token signature invalid")
		}
		return nil
	default:
		return errors.New("unsupported alg")
	}
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asStringSlice(v any) []string {
	switch t := v.(type) {
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func asBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(t, "true")
	default:
		return false
	}
}

func asInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i, true
		}
		if f, err := t.Float64(); err == nil {
			return int64(f), true
		}
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case string:
		var i int64
		if _, err := fmt.Sscan(t, &i); err == nil {
			return i, true
		}
	}
	return 0, false
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

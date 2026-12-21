package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/meowpan/server/internal/config"
)

const encryptedOptionPrefix = "enc:v1:"

func normalizeOptionKey(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.ReplaceAll(k, "-", "_")
	return k
}

// IsSecretOptionKey reports whether an options_json key contains secret material.
func IsSecretOptionKey(key string) bool {
	k := normalizeOptionKey(key)
	switch k {
	case "api_key", "apikey", "secret_ref", "extract_code", "access_key", "access_key_id", "accesskey", "accesskeyid",
		"secret_key", "secret_access_key", "secretkey", "secretaccesskey",
		"secret", "signing_secret", "signingsecret", "signing_key", "signingkey", "private_key", "privatekey",
		"token", "access_token", "accesstoken", "refresh_token", "refreshtoken", "bearer_token", "bearertoken",
		"auth_token", "authtoken", "id_token", "idtoken",
		"password", "passwd", "operator_password", "operatorpassword", "client_secret", "clientsecret",
		"session_token", "sessiontoken", "authorization", "cookie":
		return true
	}
	if strings.HasSuffix(k, "_url") || strings.HasSuffix(k, "_endpoint") || strings.HasSuffix(k, "_type") || strings.HasSuffix(k, "_path") {
		return false
	}
	if strings.HasSuffix(k, "_secret") || strings.HasSuffix(k, "_password") || strings.HasSuffix(k, "_token") ||
		strings.HasSuffix(k, "_access_key") || strings.HasSuffix(k, "_secret_key") || strings.HasSuffix(k, "_private_key") {
		return true
	}
	return false
}

// SafeEndpoint omits legacy URLs that carry inline credentials or signed queries.
func SafeEndpoint(value string) string {
	if strings.ContainsAny(value, "?#") || strings.Contains(value, "@") {
		return ""
	}
	return value
}

// NormalizePolicyRemark trims whitespace, replaces middle dots, and caps at 120 runes.
func NormalizePolicyRemark(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "·", " ")
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > 120 {
		s = strings.TrimSpace(string(runes[:120]))
	}
	return s
}

// PolicyRemark extracts and normalizes the non-secret remark option.
func PolicyRemark(opts map[string]any) string {
	if len(opts) == 0 {
		return ""
	}
	raw := optionString(opts, "remark")
	if raw == "" {
		return ""
	}
	return NormalizePolicyRemark(raw)
}

// SanitizeOptions returns a deep copy of options with secret keys removed.
func SanitizeOptions(opts map[string]any) map[string]any {
	if len(opts) == 0 {
		return nil
	}
	out := make(map[string]any, len(opts))
	for k, v := range opts {
		if IsSecretOptionKey(k) {
			continue
		}
		switch tv := v.(type) {
		case string:
			if strings.HasPrefix(tv, encryptedOptionPrefix) {
				continue
			}
			if (strings.Contains(tv, "://") || strings.Contains(normalizeOptionKey(k), "endpoint") || strings.HasSuffix(normalizeOptionKey(k), "_url")) && SafeEndpoint(tv) == "" {
				continue
			}
			out[k] = tv
		case map[string]any:
			cleaned := SanitizeOptions(tv)
			if cleaned != nil {
				out[k] = cleaned
			}
		case []any:
			cleaned := sanitizeArray(tv)
			if len(cleaned) > 0 {
				out[k] = cleaned
			}
		default:
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeArray(input []any) []any {
	cleaned := make([]any, 0, len(input))
	for _, v := range input {
		switch t := v.(type) {
		case map[string]any:
			if safe := SanitizeOptions(t); safe != nil {
				cleaned = append(cleaned, safe)
			}
		case []any:
			cleaned = append(cleaned, sanitizeArray(t))
		case string:
			if !strings.HasPrefix(t, encryptedOptionPrefix) && (!strings.Contains(t, "://") || SafeEndpoint(t) != "") {
				cleaned = append(cleaned, t)
			}
		default:
			cleaned = append(cleaned, v)
		}
	}
	return cleaned
}

// EncryptOptionSecrets returns a deep copy of options with secret string values
// encrypted under the configured master key when available.
func EncryptOptionSecrets(opts map[string]any, cfg *config.Config) map[string]any {
	if len(opts) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(opts))
	for k, v := range opts {
		if IsSecretOptionKey(k) {
			if s, ok := v.(string); ok {
				if strings.TrimSpace(s) == "" {
					continue
				}
				if !strings.HasPrefix(s, encryptedOptionPrefix) {
					s = encryptSecretString(s, cfg)
				}
				out[k] = s
				continue
			}
		}
		switch tv := v.(type) {
		case map[string]any:
			nested := EncryptOptionSecrets(tv, cfg)
			if len(nested) > 0 {
				out[k] = nested
			}
		default:
			out[k] = v
		}
	}
	return out
}

func optionEncryptionKey(cfg *config.Config) ([]byte, bool) {
	if cfg == nil || len(cfg.MasterKeys) == 0 {
		return nil, false
	}
	if cfg.ActiveKeyVer != "" {
		if key := cfg.MasterKeys[cfg.ActiveKeyVer]; len(key) == 32 {
			return key, true
		}
	}
	versions := make([]string, 0, len(cfg.MasterKeys))
	for v := range cfg.MasterKeys {
		versions = append(versions, v)
	}
	sort.Strings(versions)
	for _, v := range versions {
		if key := cfg.MasterKeys[v]; len(key) == 32 {
			return key, true
		}
	}
	return nil, false
}

func encryptSecretString(plain string, cfg *config.Config) string {
	key, ok := optionEncryptionKey(cfg)
	if !ok {
		return plain
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return plain
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return plain
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return plain
	}
	sealed := gcm.Seal(nil, nonce, []byte(plain), []byte("meowpan.storage.options.v1"))
	blob := append(nonce, sealed...)
	return encryptedOptionPrefix + base64.StdEncoding.EncodeToString(blob)
}

func decryptSecretString(val string, cfg *config.Config) string {
	if !strings.HasPrefix(val, encryptedOptionPrefix) {
		return val
	}
	key, ok := optionEncryptionKey(cfg)
	if !ok {
		return val
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(val, encryptedOptionPrefix))
	if err != nil {
		return val
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return val
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return val
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return val
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte("meowpan.storage.options.v1"))
	if err != nil {
		return val
	}
	return string(plain)
}

func decryptOptionsMap(opts map[string]any, cfg *config.Config) map[string]any {
	if len(opts) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(opts))
	for k, v := range opts {
		switch tv := v.(type) {
		case string:
			out[k] = decryptSecretString(tv, cfg)
		case map[string]any:
			out[k] = decryptOptionsMap(tv, cfg)
		default:
			out[k] = v
		}
	}
	return out
}

func parseOptionsJSON(raw string) map[string]any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func anyToString(v any) string {
	switch tv := v.(type) {
	case string:
		return strings.TrimSpace(tv)
	case float64:
		return strconv.FormatFloat(tv, 'f', -1, 64)
	case json.Number:
		return tv.String()
	case int:
		return strconv.Itoa(tv)
	case int64:
		return strconv.FormatInt(tv, 10)
	case bool:
		return strconv.FormatBool(tv)
	default:
		return ""
	}
}

func optionString(opts map[string]any, keys ...string) string {
	if len(opts) == 0 {
		return ""
	}
	for _, wanted := range keys {
		wk := normalizeOptionKey(wanted)
		for k, v := range opts {
			if normalizeOptionKey(k) == wk {
				if s := anyToString(v); s != "" {
					return s
				}
			}
		}
	}
	if nested, ok := opts["credentials"].(map[string]any); ok {
		return optionString(nested, keys...)
	}
	return ""
}

func optionBool(opts map[string]any, keys ...string) (bool, bool) {
	if len(opts) == 0 {
		return false, false
	}
	for _, wanted := range keys {
		wk := normalizeOptionKey(wanted)
		for k, v := range opts {
			if normalizeOptionKey(k) != wk {
				continue
			}
			switch tv := v.(type) {
			case bool:
				return tv, true
			case string:
				switch strings.ToLower(strings.TrimSpace(tv)) {
				case "1", "true", "yes", "on":
					return true, true
				case "0", "false", "no", "off":
					return false, true
				}
			case float64:
				return tv != 0, true
			case int:
				return tv != 0, true
			}
		}
	}
	return false, false
}

func flattenCredentials(opts map[string]any, out map[string]string) {
	for k, v := range opts {
		nk := normalizeOptionKey(k)
		switch tv := v.(type) {
		case string:
			if s := strings.TrimSpace(tv); s != "" {
				out[nk] = s
			}
		case map[string]any:
			flattenCredentials(tv, out)
		default:
			if s := anyToString(tv); s != "" {
				out[nk] = s
			}
		}
	}
}

func credValue(creds map[string]string, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(creds[normalizeOptionKey(key)]); v != "" {
			return v
		}
	}
	return ""
}

func parseCredentialEnvValue(val string, creds map[string]string) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
		flattenCredentials(obj, creds)
		if creds["access_key"] == "" && creds["access_key_id"] != "" {
			creds["access_key"] = creds["access_key_id"]
		}
		if creds["access_key_id"] == "" && creds["access_key"] != "" {
			creds["access_key_id"] = creds["access_key"]
		}
		if creds["secret_key"] == "" && creds["secret_access_key"] != "" {
			creds["secret_key"] = creds["secret_access_key"]
		}
		if creds["secret_access_key"] == "" && creds["secret_key"] != "" {
			creds["secret_access_key"] = creds["secret_key"]
		}
		return
	}
	if idx := strings.Index(trimmed, ":"); idx > 0 && idx < len(trimmed)-1 && !strings.Contains(trimmed[idx+1:], ":") {
		user := strings.TrimSpace(trimmed[:idx])
		pass := strings.TrimSpace(trimmed[idx+1:])
		creds["access_key"] = user
		creds["access_key_id"] = user
		creds["secret_key"] = pass
		creds["secret_access_key"] = pass
		creds["username"] = user
		creds["password"] = pass
		return
	}
	creds["secret"] = trimmed
	creds["secret_key"] = trimmed
}

func (r *Registry) resolveCredentials(row *policyRow, opts map[string]any) map[string]string {
	creds := map[string]string{}
	if row != nil {
		if ref := strings.TrimSpace(row.SecretRef); ref != "" {
			name := ""
			switch {
			case strings.HasPrefix(ref, "env://"):
				name = strings.TrimSpace(strings.TrimPrefix(ref, "env://"))
			case strings.HasPrefix(ref, "env:"):
				name = strings.TrimSpace(strings.TrimPrefix(ref, "env:"))
			default:
				if !strings.Contains(ref, "://") {
					name = ref
				}
			}
			if name != "" {
				if val, ok := os.LookupEnv(name); ok && strings.TrimSpace(val) != "" {
					parseCredentialEnvValue(val, creds)
				}
				suffixes := []struct{ suffix, key string }{
					{"_ACCESS_KEY_ID", "access_key_id"},
					{"_ACCESS_KEY", "access_key"},
					{"_SECRET_ACCESS_KEY", "secret_access_key"},
					{"_SECRET_KEY", "secret_key"},
					{"_SECRET", "secret"},
					{"_TOKEN", "token"},
					{"_ACCESS_TOKEN", "access_token"},
					{"_REFRESH_TOKEN", "refresh_token"},
					{"_PASSWORD", "password"},
					{"_USERNAME", "username"},
					{"_USER", "user"},
					{"_OPERATOR", "operator"},
					{"_CLIENT_ID", "client_id"},
					{"_CLIENT_SECRET", "client_secret"},
					{"_ACCOUNT_ID", "account_id"},
					{"_SIGNING_SECRET", "signing_secret"},
				}
				for _, item := range suffixes {
					if v := strings.TrimSpace(os.Getenv(name + item.suffix)); v != "" {
						creds[item.key] = v
					}
				}
			}
		}
	}
	// Explicit options_json credentials take precedence over env secret_ref.
	flattenCredentials(opts, creds)
	return creds
}

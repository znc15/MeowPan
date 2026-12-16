package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// SecretID indexes high-entropy credentials without storing their plaintext.
func SecretID(prefix, raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return prefix + "-" + base64.RawURLEncoding.EncodeToString(sum[:])
}

func (c *Config) aead(version string) (cipher.AEAD, error) {
	if c == nil || len(c.MasterKeys[version]) != 32 {
		return nil, errors.New("missing master key")
	}
	b, e := aes.NewCipher(c.MasterKeys[version])
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}

func (c *Config) Seal(value, context string) (string, error) {
	a, e := c.aead(c.ActiveKeyVer)
	if e != nil {
		return "", e
	}
	n := make([]byte, a.NonceSize())
	if _, e = rand.Read(n); e != nil {
		return "", e
	}
	return c.ActiveKeyVer + ":" + base64.RawURLEncoding.EncodeToString(a.Seal(n, n, []byte(value), []byte(context))), nil
}

func (c *Config) OpenSecret(value, context string) (string, error) {
	v, x, _ := strings.Cut(value, ":")
	a, e := c.aead(v)
	if e != nil {
		return "", e
	}
	b, e := base64.RawURLEncoding.DecodeString(x)
	if e != nil || len(b) < a.NonceSize() {
		return "", errors.New("invalid encrypted setting")
	}
	p, e := a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], []byte(context))
	return string(p), e
}

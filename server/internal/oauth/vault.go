package oauth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// Vault performs AES-256-GCM envelope encryption with a per-record data
// encryption key (DEK) wrapped by the active master key (KEK).
// All ciphertexts are bound to caller-supplied AAD (user|provider|conn|version).
type Vault struct {
	keys   map[string][]byte
	active string
}

const (
	dekSize   = 32
	nonceSize = 12
)

// NewVault validates and copies the configured master keys.
func NewVault(masterKeys map[string][]byte, activeVersion string) (*Vault, error) {
	if len(masterKeys) == 0 {
		return nil, errors.New("oauth: no master keys configured")
	}
	keys := make(map[string][]byte, len(masterKeys))
	for ver, k := range masterKeys {
		if ver == "" {
			return nil, errors.New("oauth: empty key version")
		}
		if len(k) != 32 {
			return nil, fmt.Errorf("oauth: master key %q must be 32 bytes, got %d", ver, len(k))
		}
		cp := make([]byte, 32)
		copy(cp, k)
		keys[ver] = cp
	}
	if activeVersion == "" {
		return nil, errors.New("oauth: active key version is required")
	}
	if _, ok := keys[activeVersion]; !ok {
		return nil, fmt.Errorf("oauth: active key version %q not found", activeVersion)
	}
	return &Vault{keys: keys, active: activeVersion}, nil
}

// ActiveKeyVersion returns the key version used for new encryptions.
func (v *Vault) ActiveKeyVersion() string {
	return v.active
}

// Encrypt encrypts plaintext under a fresh random DEK and wraps the DEK with
// the active master KEK. AAD is authenticated for both layers.
func (v *Vault) Encrypt(plaintext []byte, aad string) (ciphertextB64, nonceB64, wrappedDEKB64, keyVersion string, err error) {
	if v == nil {
		return "", "", "", "", errors.New("oauth: vault is nil")
	}
	activeKEK, ok := v.keys[v.active]
	if !ok {
		return "", "", "", "", fmt.Errorf("oauth: active key version %q not found", v.active)
	}

	dek := make([]byte, dekSize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return "", "", "", "", fmt.Errorf("oauth: generate dek: %w", err)
	}
	dataNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, dataNonce); err != nil {
		return "", "", "", "", fmt.Errorf("oauth: generate nonce: %w", err)
	}

	dataBlock, err := aes.NewCipher(dek)
	if err != nil {
		return "", "", "", "", err
	}
	dataGCM, err := cipher.NewGCM(dataBlock)
	if err != nil {
		return "", "", "", "", err
	}
	ct := dataGCM.Seal(nil, dataNonce, plaintext, []byte(aad))

	wrappedBlob, err := wrapDEK(activeKEK, dek, aad)
	if err != nil {
		return "", "", "", "", err
	}

	return base64.StdEncoding.EncodeToString(ct),
		base64.StdEncoding.EncodeToString(dataNonce),
		base64.StdEncoding.EncodeToString(wrappedBlob),
		v.active,
		nil
}

// Decrypt decrypts ciphertext using the KEK version that wrapped its DEK.
// It supports reading records encrypted under old key versions for rotation.
func (v *Vault) Decrypt(ciphertextB64, nonceB64, wrappedDEKB64, keyVersion, aad string) ([]byte, error) {
	if v == nil {
		return nil, errors.New("oauth: vault is nil")
	}
	kek, ok := v.keys[keyVersion]
	if !ok {
		return nil, fmt.Errorf("oauth: unknown key version %q", keyVersion)
	}
	ct, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return nil, fmt.Errorf("oauth: decode ciphertext: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return nil, fmt.Errorf("oauth: decode nonce: %w", err)
	}
	if len(nonce) != nonceSize {
		return nil, errors.New("oauth: invalid nonce length")
	}
	blob, err := base64.StdEncoding.DecodeString(wrappedDEKB64)
	if err != nil {
		return nil, fmt.Errorf("oauth: decode wrapped dek: %w", err)
	}
	dek, err := unwrapDEK(kek, blob, aad)
	if err != nil {
		return nil, err
	}
	dataBlock, err := aes.NewCipher(dek)
	if err != nil {
		return nil, err
	}
	dataGCM, err := cipher.NewGCM(dataBlock)
	if err != nil {
		return nil, err
	}
	pt, err := dataGCM.Open(nil, nonce, ct, []byte(aad))
	if err != nil {
		return nil, errors.New("oauth: decrypt failed")
	}
	return pt, nil
}

// Rewrap unwraps a DEK using oldKeyVersion and rewraps it with the active KEK.
// The authenticated AAD must match the original value used at wrap time.
func (v *Vault) Rewrap(wrappedDEKB64, oldKeyVersion, aad string) (newWrappedDEKB64, newKeyVersion string, err error) {
	if v == nil {
		return "", "", errors.New("oauth: vault is nil")
	}
	oldKEK, ok := v.keys[oldKeyVersion]
	if !ok {
		return "", "", fmt.Errorf("oauth: unknown key version %q", oldKeyVersion)
	}
	activeKEK, ok := v.keys[v.active]
	if !ok {
		return "", "", fmt.Errorf("oauth: active key version %q not found", v.active)
	}
	blob, err := base64.StdEncoding.DecodeString(wrappedDEKB64)
	if err != nil {
		return "", "", fmt.Errorf("oauth: decode wrapped dek: %w", err)
	}
	dek, err := unwrapDEK(oldKEK, blob, aad)
	if err != nil {
		return "", "", err
	}
	newBlob, err := wrapDEK(activeKEK, dek, aad)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(newBlob), v.active, nil
}

func wrapDEK(kek, dek []byte, aad string) ([]byte, error) {
	wrapNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, wrapNonce); err != nil {
		return nil, fmt.Errorf("oauth: generate wrap nonce: %w", err)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, wrapNonce, dek, []byte(aad))
	blob := make([]byte, 0, nonceSize+len(sealed))
	blob = append(blob, wrapNonce...)
	blob = append(blob, sealed...)
	return blob, nil
}

func unwrapDEK(kek, blob []byte, aad string) ([]byte, error) {
	if len(blob) < nonceSize+dekSize+16 {
		return nil, errors.New("oauth: wrapped dek too short")
	}
	wrapNonce := blob[:nonceSize]
	sealed := blob[nonceSize:]
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	dek, err := gcm.Open(nil, wrapNonce, sealed, []byte(aad))
	if err != nil {
		return nil, errors.New("oauth: unwrap dek failed")
	}
	if len(dek) != dekSize {
		return nil, errors.New("oauth: invalid dek length")
	}
	return dek, nil
}

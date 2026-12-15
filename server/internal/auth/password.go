package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argon2Memory      uint32 = 64 * 1024 // 64 MiB
	argon2Iterations  uint32 = 3
	argon2Parallelism uint8  = 1
	argon2SaltLen            = 16
	argon2KeyLen      uint32 = 32
)

// ErrInvalidHash indicates that a stored password encoded string is malformed.
var ErrInvalidHash = errors.New("invalid argon2id hash")

// HashPassword derives an Argon2id hash per Section 4.2:
// 64 MiB memory, 3 iterations, 1 thread, 16-byte random salt.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argon2Iterations, argon2Memory, argon2Parallelism, argon2KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argon2Memory,
		argon2Iterations,
		argon2Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword performs constant-time Argon2id verification against an encoded hash.
func VerifyPassword(encoded, password string) bool {
	salt, expected, memory, iterations, parallelism, err := decodeArgon2idHash(encoded)
	if err != nil {
		return false
	}
	computed := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(expected, computed) == 1
}

func decodeArgon2idHash(encoded string) ([]byte, []byte, uint32, uint32, uint8, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	var memory, iterations, parallelism int
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	// Bound parameters to prevent a corrupted row from exhausting server memory.
	if memory <= 0 || memory > 1024*1024 || iterations <= 0 || iterations > 32 || parallelism <= 0 || parallelism > 16 {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 || len(salt) > 128 {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) < 16 || len(hash) > 128 {
		return nil, nil, 0, 0, 0, ErrInvalidHash
	}
	return salt, hash, uint32(memory), uint32(iterations), uint8(parallelism), nil
}

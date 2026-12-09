// Package auth provides password hashing and JWT token storage for the example.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory      = 19 * 1024 // KiB (19 MiB), OWASP minimum
	argonIterations  = 2
	argonParallelism = 1
	saltLength       = 16
	keyLength        = 32

	hashPrefix  = "argon2id"
	hashVersion = "v=19"
)

// HashPassword derives an Argon2id hash of password with a random salt. The
// returned string is self-describing and safe to store:
//
//	argon2id$v=19$m=19456,t=2,p=1$<base64 salt>$<base64 key>
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate salt: %w", err)
	}

	key := argon2.IDKey(
		[]byte(password), salt,
		argonIterations, argonMemory, argonParallelism, keyLength,
	)

	return fmt.Sprintf("%s$%s$m=%d,t=%d,p=%d$%s$%s",
		hashPrefix,
		hashVersion,
		argonMemory,
		argonIterations,
		argonParallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// dummyHash is a valid hash verified against when a login names an unknown
// account. Without it, a missing account would return noticeably faster than a
// wrong password, leaking which emails are registered.
var dummyHash = mustHash("zerohttp-example-fullstack-dummy-password")

func mustHash(password string) string {
	hash, err := HashPassword(password)
	if err != nil {
		panic("auth: hash dummy password: " + err.Error())
	}
	return hash
}

// VerifyDummy runs the same work as VerifyPassword so failed logins take the
// same time whether or not the account exists.
func VerifyDummy(password string) {
	VerifyPassword(password, dummyHash)
}

// VerifyPassword reports whether password matches the encoded hash produced by
// HashPassword. It compares in constant time. Only Argon2id hashes are
// accepted; the example has no persisted users to migrate.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != hashPrefix || parts[1] != hashVersion {
		return false
	}

	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false
	}
	// Bound the work a tampered hash can request.
	if memory < 8*1024 || memory > 256*1024 ||
		iterations < 1 || iterations > 10 ||
		parallelism < 1 || parallelism > 16 {
		return false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false
	}

	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false
	}

	got := argon2.IDKey(
		[]byte(password), salt,
		iterations, memory, parallelism, uint32(len(want)),
	)

	return subtle.ConstantTimeCompare(got, want) == 1
}

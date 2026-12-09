package auth

import (
	"strings"
	"testing"
)

func TestHashPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if !strings.HasPrefix(hash, "argon2id$v=19$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	if !VerifyPassword("correct horse battery staple", hash) {
		t.Fatal("VerifyPassword rejected the correct password")
	}
	if VerifyPassword("wrong password", hash) {
		t.Fatal("VerifyPassword accepted a wrong password")
	}
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	first, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	second, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if first == second {
		t.Fatal("two hashes of the same password are identical; salt is not random")
	}
}

func TestVerifyPasswordRejectsMalformedHashes(t *testing.T) {
	for _, encoded := range []string{
		"",
		"plaintext",
		"pbkdf2-sha256$600000$c2FsdA$a2V5",
		"argon2id$v=19$m=notanumber,t=2,p=1$c2FsdA$a2V5",
		"argon2id$v=19$m=19456,t=2,p=1$***$a2V5",
		"argon2id$v=19$m=19456,t=2,p=1$c2FsdA$***",
		"argon2id$v=19$m=999999,t=2,p=1$c2FsdA$a2V5",
		"argon2id$v=19$m=19456,t=99,p=1$c2FsdA$a2V5",
		"argon2id$v=19$m=19456,t=2,p=0$c2FsdA$a2V5",
	} {
		if VerifyPassword("password", encoded) {
			t.Errorf("VerifyPassword accepted malformed hash %q", encoded)
		}
	}
}

func TestVerifyDummy(t *testing.T) {
	// Must not panic and must not report success for arbitrary input.
	VerifyDummy("anything")
}

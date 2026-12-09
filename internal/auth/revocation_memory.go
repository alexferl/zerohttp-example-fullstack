package auth

import (
	"context"
	"sync"
	"time"
)

// pruningThreshold is how many revoked entries may accumulate before expired
// ones are swept. Revocations are rare, so this keeps the map bounded without
// a background goroutine.
const pruningThreshold = 256

// memoryRevocation is a single-process jwtauth.RevocationStore. It resets on
// restart; use NewRedisRevocation for multiple instances.
type memoryRevocation struct {
	mu      sync.Mutex
	revoked map[string]time.Time // jti -> expiration
}

func newMemoryRevocation() *memoryRevocation {
	return &memoryRevocation{revoked: make(map[string]time.Time)}
}

func (m *memoryRevocation) Revoke(_ context.Context, jti string, ttl time.Duration) error {
	if jti == "" || ttl <= 0 {
		return nil
	}

	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	m.revoked[jti] = now.Add(ttl)
	if len(m.revoked) >= pruningThreshold {
		m.pruneLocked(now)
	}
	return nil
}

// Consume atomically revokes jti unless it is already revoked.
func (m *memoryRevocation) Consume(_ context.Context, jti string, ttl time.Duration) (bool, error) {
	if jti == "" || ttl <= 0 {
		return false, nil
	}

	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	if exp, found := m.revoked[jti]; found && now.Before(exp) {
		return false, nil
	}

	m.revoked[jti] = now.Add(ttl)
	if len(m.revoked) >= pruningThreshold {
		m.pruneLocked(now)
	}
	return true, nil
}

// Close implements jwtauth.RevocationStore. The in-memory store has no
// resources to release.
func (m *memoryRevocation) Close() error {
	return nil
}

func (m *memoryRevocation) IsRevoked(_ context.Context, jti string) (bool, error) {
	if jti == "" {
		return false, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	exp, found := m.revoked[jti]
	if !found {
		return false, nil
	}
	if time.Now().After(exp) {
		delete(m.revoked, jti)
		return false, nil
	}
	return true, nil
}

func (m *memoryRevocation) pruneLocked(now time.Time) {
	for jti, exp := range m.revoked {
		if now.After(exp) {
			delete(m.revoked, jti)
		}
	}
}

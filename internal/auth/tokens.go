package auth

import (
	"go.zerohttp.dev/zerohttp/v2/middleware/jwtauth"
)

// RevocationStore is the atomic revocation backend used by NewTokenStore.
type RevocationStore = jwtauth.ConsumingRevocationStore

// TokenStore signs, validates, revokes, and atomically consumes tokens.
type TokenStore interface {
	jwtauth.Store
	jwtauth.ConsumingStore
}

// NewTokenStore returns a store that signs and validates with secret and
// revokes through the given backend. If revocation is nil, revocations are
// kept in memory for the life of the process.
func NewTokenStore(secret []byte, opts jwtauth.HS256Config, revocation RevocationStore) TokenStore {
	if revocation == nil {
		revocation = newMemoryRevocation()
	}
	return jwtauth.NewConsumingStoreAdapter(
		jwtauth.NewHS256Store(secret, opts),
		revocation,
	)
}

var (
	_ RevocationStore = (*memoryRevocation)(nil)
	_ RevocationStore = (*redisRevocation)(nil)
)

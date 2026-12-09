package auth

import (
	"github.com/alexferl/zerohttp/middleware/jwtauth"
)

// RevocationStore is the atomic revocation backend used by NewTokenStore.
type RevocationStore = jwtauth.ConsumingRevocationStore

// NewTokenStore returns a store that signs and validates with secret and
// revokes through the given backend. If revocation is nil, revocations are
// kept in memory for the life of the process.
func NewTokenStore(secret []byte, opts jwtauth.HS256Config, revocation RevocationStore) jwtauth.ConsumingStore {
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

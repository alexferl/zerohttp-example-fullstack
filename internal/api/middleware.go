package api

import (
	"net/http"
	"strings"

	"github.com/alexferl/zerohttp/httpx"
	"github.com/alexferl/zerohttp/middleware/csrf"
	"github.com/alexferl/zerohttp/middleware/ratelimit"
	"github.com/alexferl/zerohttp/openapi"
)

// cacheImmutable is the Cache-Control value for Vite's content-hashed assets.
const cacheImmutable = httpx.CacheControlPublic + ", " +
	httpx.CacheControlMaxAge + "=31536000, " + httpx.CacheControlImmutable

// csrfHeader is the response header that mirrors the current CSRF token.
const csrfHeader = httpx.HeaderXCSRFToken

// rateLimitKey returns the key used for credential-endpoint rate limiting.
// With trustProxy, the first X-Forwarded-For address is used so clients behind
// a reverse proxy get distinct buckets. Only enable that when the proxy
// overwrites the header; otherwise clients can spoof it to evade the limit.
func rateLimitKey(trustProxy bool) ratelimit.KeyExtractor {
	fallback := ratelimit.IPKeyExtractor()
	if !trustProxy {
		return fallback
	}

	return func(r *http.Request) string {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first := forwarded
			if i := strings.IndexByte(first, ','); i >= 0 {
				first = first[:i]
			}
			if ip := strings.TrimSpace(first); ip != "" {
				return ip
			}
		}
		return fallback(r)
	}
}

// csrfUnlessBearer bypasses CSRF validation for requests carrying a Bearer
// token. Those requests are not cookie-authenticated, and a cross-site HTML
// form cannot set the Authorization header, so they are not CSRF-able. The JWT
// middleware still validates the token. Everything else goes through the CSRF
// middleware unchanged.
//
// The header check intentionally matches jwtauth's extractor: the scheme is
// case-sensitive and the token must be non-empty. A lowercase "bearer" header
// therefore does not bypass CSRF while authentication falls back to the cookie.
func csrfUnlessBearer(protect func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	const prefix = "Bearer "
	return func(next http.Handler) http.Handler {
		protected := protect(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get(httpx.HeaderAuthorization)
			if strings.HasPrefix(auth, prefix) && strings.TrimSpace(auth[len(prefix):]) != "" {
				next.ServeHTTP(w, r)
				return
			}
			protected.ServeHTTP(w, r)
		})
	}
}

// csrfToken returns the current CSRF token so the SPA can bootstrap before its
// first mutating request. The CSRF middleware has already stored the token in
// the request context.
func csrfToken(w http.ResponseWriter, r *http.Request, _ *openapi.NoBody) (*CSRFTokenResponse, error) {
	return &CSRFTokenResponse{Token: csrf.Get(r)}, nil
}

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	zh "github.com/alexferl/zerohttp"
	"github.com/alexferl/zerohttp/healthcheck"
	"github.com/alexferl/zerohttp/httpx"
	zl "github.com/alexferl/zerohttp/log"
	"github.com/alexferl/zerohttp/metrics"
	"github.com/alexferl/zerohttp/middleware/compress"
	"github.com/alexferl/zerohttp/middleware/csrf"
	"github.com/alexferl/zerohttp/middleware/jwtauth"
	"github.com/alexferl/zerohttp/middleware/nocache"
	"github.com/alexferl/zerohttp/middleware/ratelimit"
	"github.com/alexferl/zerohttp/middleware/securityheaders"
	"github.com/alexferl/zerohttp/middleware/tracer"
	"github.com/alexferl/zerohttp/openapi"
	"github.com/alexferl/zerohttp/pprof"
	"github.com/alexferl/zerohttp/trace"

	"github.com/alexferl/zerohttp-example-fullstack/internal/auth"
	"github.com/alexferl/zerohttp-example-fullstack/internal/config"
	"github.com/alexferl/zerohttp-example-fullstack/internal/store"
	web "github.com/alexferl/zerohttp-example-fullstack/web"
)

// Options supplies shared dependencies. Nil fields select in-process
// implementations, which is what tests and single-instance deployments use.
type Options struct {
	// Revocation stores revoked token identifiers. Nil uses an in-memory map.
	Revocation auth.RevocationStore

	// RateLimitStore backs the credential-endpoint limiter. Nil uses the
	// middleware's in-memory store.
	RateLimitStore ratelimit.Store

	// PublicRateLimitStore backs the /api/ limiter. Nil uses the middleware's
	// in-memory store.
	PublicRateLimitStore ratelimit.Store

	// DataStore persists users and notes. Nil uses an in-memory store, seeded
	// with the demo account in development mode.
	DataStore store.DataStore

	// Tracer enables OpenTelemetry tracing when non-nil.
	Tracer trace.Tracer

	// RedisPing checks the Redis connection for the readiness probe. Nil skips
	// the check, which is the case when Redis is not configured.
	RedisPing func(context.Context) error
}

// New builds the application server with in-process dependencies.
func New(cfg config.Config) (*zh.Server, error) {
	return NewWithOptions(cfg, Options{})
}

// NewWithOptions builds the application server.
//
// Everything is wired here so main stays small and tests can build the same
// server without opening a listener. main passes Redis-backed stores when
// Redis is configured.
func NewWithOptions(cfg config.Config, opts Options) (*zh.Server, error) {
	securityHeaders := securityheaders.Config{
		// The SPA ships prebuilt JS and CSS from the same origin, so no
		// inline script or style is needed.
		ContentSecurityPolicy: "default-src 'self'; " +
			"script-src 'self'; " +
			"style-src 'self'; " +
			"img-src 'self'; " +
			"connect-src 'self'; " +
			"frame-ancestors 'none'; " +
			"base-uri 'self'; " +
			"form-action 'self';",
		ReferrerPolicy: "strict-origin-when-cross-origin",
	}
	// HSTS is only emitted over HTTPS (directly or via X-Forwarded-Proto), so it
	// is safe to configure whenever secure cookies are on. Subdomains are not
	// included by default; enable IncludeSubDomains only when every subdomain
	// is served over HTTPS.
	if cfg.SecureCookies {
		securityHeaders.StrictTransportSecurity = securityheaders.StrictTransportSecurity{
			MaxAge:            365 * 24 * 60 * 60,
			ExcludeSubdomains: true,
		}
	}

	metricsAddr := cfg.MetricsAddr
	if metricsAddr == "" {
		metricsAddr = config.DefaultMetricsAddr
	}

	appCfg := zh.Config{
		Addr:            cfg.Addr,
		SecurityHeaders: securityHeaders,
		StaticCacheControl: func(name string, fallback bool) string {
			// Vite emits content-hashed files under assets/, so they can be
			// cached forever. The SPA shell and other files must be
			// revalidated so a deploy is picked up immediately.
			if !fallback && strings.HasPrefix(name, "assets/") {
				return cacheImmutable
			}
			return httpx.CacheControlNoCache
		},
		Metrics: metrics.Config{
			Enabled:       new(cfg.MetricsEnabled),
			Endpoint:      "/metrics",
			ServerAddr:    new(metricsAddr),
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz"},
		},
	}
	if opts.Tracer != nil {
		appCfg.Tracer = tracer.Config{TracerField: opts.Tracer}
	}

	app := zh.New(appCfg)

	// Global middleware. The first Use is the outermost, so compression wraps
	// everything below it. Tracing is installed by zh.New from Config.Tracer.
	// API responses are explicitly uncacheable; static files use
	// Config.StaticCacheControl above.
	if cfg.CompressEnabled {
		app.Use(compress.New())
	}
	app.Use(nocache.New(nocache.Config{
		IncludedPaths: []string{"/api/"},
		// The defaults include no-transform, which instructs intermediaries
		// (and this app's compression middleware) not to compress the payload.
		// These responses are uncacheable but compressible, so drop it.
		Headers: map[string]string{
			httpx.HeaderExpires:       nocache.Epoch,
			httpx.HeaderCacheControl:  "no-cache, no-store, must-revalidate, private, max-age=0",
			httpx.HeaderPragma:        httpx.CacheControlNoCache,
			httpx.HeaderXAccelExpires: "0",
		},
	}))

	// The public tier bounds every API request per client key. The credential
	// endpoints additionally carry a stricter limiter in AuthHandler.
	publicRate := cfg.RateLimitPublicRate
	if publicRate == 0 {
		publicRate = config.DefaultPublicRateLimit
	}
	if publicRate > 0 {
		publicWindow := cfg.RateLimitPublicWindow
		if publicWindow <= 0 {
			publicWindow = config.DefaultRateWindow
		}
		app.Use(ratelimit.New(ratelimit.Config{
			Rate:          publicRate,
			Window:        publicWindow,
			Store:         opts.PublicRateLimitStore,
			KeyExtractor:  rateLimitKey(cfg.TrustProxyHeaders),
			IncludedPaths: []string{"/api/"},
		}))
	}

	// CSRF applies to the API only, and to every cookie-authenticated mutating
	// request, including login and token refresh. Bearer requests are exempt:
	// they carry no ambient cookie credentials, and a cross-site form cannot
	// set the Authorization header. The token cookie is set by GET /api/csrf,
	// which the SPA calls on startup. TokenResponseHeader mirrors the current
	// token, including on rejections, so the SPA can resynchronize.
	app.Use(csrfUnlessBearer(csrf.New(csrf.Config{
		HMACKey:             cfg.CSRFKey,
		CookieSecure:        new(cfg.SecureCookies),
		TokenResponseHeader: csrfHeader,
		IncludedPaths: []string{
			"/api/",
		},
	})))

	data := opts.DataStore
	if data == nil {
		data = store.NewMemory()
	}
	if cfg.DevMode {
		if err := seed(context.Background(), data); err != nil {
			return nil, fmt.Errorf("seed demo data: %w", err)
		}
	}

	tokenStore := auth.NewTokenStore(
		cfg.JWTSecret,
		jwtauth.HS256Config{Issuer: "zerohttp-example-fullstack"},
		opts.Revocation,
	)

	jwtCfg := jwtauth.Config{
		Store:          tokenStore,
		Extractor:      jwtauth.HeaderOrCookieExtractor(jwtauth.DefaultCookieConfig.Name),
		RequiredClaims: []string{jwtauth.JWTClaimSubject},
		// Only the credential-issuing endpoints are public; everything else
		// in the group requires a valid access token.
		ExcludedPaths:   []string{"/api/auth/"},
		AccessTokenTTL:  cfg.AccessTokenTTL,
		RefreshTokenTTL: cfg.RefreshTokenTTL,
		Cookie: jwtauth.CookieConfig{
			Enabled:     true,
			Name:        jwtauth.DefaultCookieConfig.Name,
			RefreshName: jwtauth.DefaultCookieConfig.RefreshName,
			// Keep the access cookie off static asset requests.
			Path:        "/api",
			RefreshPath: "/api/auth",
			Secure:      new(cfg.SecureCookies),
			HttpOnly:    new(true),
			SameSite:    http.SameSiteLaxMode,
		},
	}
	jwtMW := jwtauth.New(jwtCfg)

	authRate := cfg.RateLimitAuthRate
	if authRate <= 0 {
		authRate = config.DefaultAuthRateLimit
	}
	authWindow := cfg.RateLimitAuthWindow
	if authWindow <= 0 {
		authWindow = config.DefaultRateWindow
	}

	authHandler := &AuthHandler{
		Store:             data,
		TokenStore:        tokenStore,
		JWT:               jwtCfg,
		RateLimitStore:    opts.RateLimitStore,
		RateLimit:         authRate,
		RateWindow:        authWindow,
		TrustProxyHeaders: cfg.TrustProxyHeaders,
	}
	notesHandler := &NotesHandler{Store: data}

	// All authenticated routes live in one group so the JWT middleware is
	// scoped to them (Static below stays public) and OpenAPI can infer which
	// operations need a token.
	app.Group(func(r zh.Router) {
		r.Use(jwtMW)

		authHandler.RegisterRoutes(r)
		notesHandler.RegisterRoutes(r)
	})

	// Public API endpoints. Registered outside the group so they carry no JWT
	// middleware; CSRF still applies (as a safe method for the CSRF endpoint).
	app.GET("/api/csrf", openapi.Handler[openapi.NoBody, CSRFTokenResponse](
		openapi.Endpoint{
			OperationID: "csrfToken",
			Summary:     "Get a CSRF token",
			Tags:        []string{"auth"},
			Security:    []string{},
		},
		csrfToken,
	))

	// Kubernetes-style probes. Readiness pings the data store (and Redis when
	// configured) so a rolling deploy does not route traffic to an instance
	// that cannot serve it.
	healthcheck.New(app, healthcheck.Config{
		ReadinessHandler: func(w http.ResponseWriter, r *http.Request) error {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()

			if err := data.Ping(ctx); err != nil {
				return zh.NewProblemDetail(http.StatusServiceUnavailable, "Data store unavailable.")
			}
			if opts.RedisPing != nil {
				if err := opts.RedisPing(ctx); err != nil {
					return zh.NewProblemDetail(http.StatusServiceUnavailable, "Redis unavailable.")
				}
			}
			return zh.Render.Text(w, http.StatusOK, "ok")
		},
	})

	// Optional runtime profiling. Disabled by default; when enabled, pprof's
	// basic auth is on unless explicit credentials are configured.
	if cfg.PprofEnabled {
		pprofCfg := pprof.Config{}
		if cfg.PprofUsername != "" || cfg.PprofPassword != "" {
			pprofCfg.Auth = &pprof.AuthConfig{
				Username: cfg.PprofUsername,
				Password: cfg.PprofPassword,
			}
		}
		pp := pprof.New(app, pprofCfg)
		switch {
		case pp.Auth == nil:
			app.Logger().Info("pprof enabled without authentication")
		case cfg.PprofPassword == "":
			// Never log the password. If it was auto-generated, tell the
			// operator how to set one they can use.
			app.Logger().Info("pprof enabled with an auto-generated password; set pprof.password to control it",
				zl.F("username", pp.Auth.Username))
		default:
			app.Logger().Info("pprof enabled", zl.F("username", pp.Auth.Username))
		}
	}

	doc, err := openapi.Collect(app, openapi.Config{
		Info: openapi.Info{
			Title: config.AppName,
			Description: "A full-stack starter with a Solid SPA and a zerohttp JSON API. " +
				"Authentication uses HttpOnly cookies; the same JWT is also accepted " +
				"as an Authorization: Bearer header for non-browser clients. " +
				"Cookie-authenticated clients must send X-CSRF-Token on mutating requests; " +
				"Bearer requests are exempt from CSRF.",
			Version: "1.0.0",
		},
		Tags: []openapi.Tag{
			{
				Name:        "auth",
				Description: "Session endpoints. Refresh and logout use the refresh-token cookie and CSRF.",
			},
			{
				Name: "notes",
				Description: "Cookie clients must send X-CSRF-Token on POST, PATCH, and DELETE. " +
					"Bearer clients are exempt and can write with just the Authorization header.",
			},
		},
		Security: []openapi.Security{
			// Both schemes use the same middleware; v1.5.0 documents each as
			// an alternative requirement. The path filter keeps the excluded
			// auth endpoints out of inferred security.
			openapi.APIKey("cookieAuth", jwtMW, "cookie", "access_token").
				WithPathFilter(jwtCfg.AppliesTo),
			openapi.HTTPBearer("bearerAuth", jwtMW).
				WithPathFilter(jwtCfg.AppliesTo),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("collect openapi: %w", err)
	}
	app.GET("/api/openapi.json", doc.Handler())

	// The SPA. Static() claims GET /, so it is registered last. Prefix matching
	// is segment-aware in v1.5.0, so "/api/" covers "/api" and "/api/notes".
	// Missing API and asset paths return 404 instead of the app shell.
	app.Static(web.Dist, "dist", true, "/api/", "/assets/")

	return app, nil
}

// seed fills the store with a demo account the Login page suggests. It is
// idempotent: an account seeded by an earlier run is left untouched.
func seed(ctx context.Context, s store.DataStore) error {
	hash, err := auth.HashPassword("password123")
	if err != nil {
		return err
	}

	_, err = s.CreateUser(ctx, store.User{Name: "Demo User", Email: "demo@example.com", PasswordHash: hash})
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

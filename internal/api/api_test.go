package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.zerohttp.dev/zerohttp/v2/httpx"
	"go.zerohttp.dev/zerohttp/v2/middleware/ratelimit"
	"go.zerohttp.dev/zerohttp/v2/zhtest"

	"go.zerohttp.dev/example-fullstack/internal/api"
	"go.zerohttp.dev/example-fullstack/internal/config"
	web "go.zerohttp.dev/example-fullstack/web"
)

func newServer(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	handler, err := api.New(cfg)
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}
	return handler
}

func newServerWithOptions(t *testing.T, cfg config.Config, opts api.Options) http.Handler {
	t.Helper()
	handler, err := api.NewWithOptions(cfg, opts)
	if err != nil {
		t.Fatalf("api.NewWithOptions: %v", err)
	}
	return handler
}

const csrfHeader = httpx.HeaderXCSRFToken

func testConfig() config.Config {
	return config.Config{
		Addr:            "localhost:0",
		JWTSecret:       config.DevelopmentJWTSecret,
		CSRFKey:         config.DevelopmentCSRFKey,
		AccessTokenTTL:  config.DefaultAccessTokenTTL,
		RefreshTokenTTL: config.DefaultRefreshTokenTTL,
		SecureCookies:   false,
		DevMode:         true,
		CompressEnabled: true,
	}
}

// client wraps zhtest.Client with CSRF tracking and a way to replay retired
// cookies for rotation tests.
type client struct {
	t            *testing.T
	handler      http.Handler
	session      *zhtest.Client
	csrf         string
	extraCookies map[string]*http.Cookie
}

func newClient(t *testing.T) *client {
	t.Helper()
	return newClientWithHandler(t, newServer(t, testConfig()))
}

// newClientWithHandler lets several clients share one server and store, so
// tests can observe cross-user behavior.
func newClientWithHandler(t *testing.T, handler http.Handler) *client {
	t.Helper()
	return &client{
		t:            t,
		handler:      handler,
		session:      zhtest.NewClient(handler),
		extraCookies: map[string]*http.Cookie{},
	}
}

func (c *client) do(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()

	var req *http.Request
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal body: %v", err)
		}
		req = zhtest.NewRequest(method, path).WithBytes(raw).
			WithHeader("Content-Type", "application/json").Build()
	} else {
		req = zhtest.NewRequest(method, path).Build()
	}

	for _, cookie := range c.extraCookies {
		req.AddCookie(cookie)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	w := c.session.Serve(req)

	if token := w.Header().Get(csrfHeader); token != "" {
		c.csrf = token
	}

	return w
}

func (c *client) cookie(path, name string) (*http.Cookie, bool) {
	req := zhtest.NewRequest(http.MethodGet, path).Build()
	return c.session.Cookie(req, name)
}

func (c *client) accessCookie() (*http.Cookie, bool) {
	return c.cookie("/api/me", "access_token")
}

func (c *client) refreshCookie() (*http.Cookie, bool) {
	return c.cookie("/api/auth/refresh", "refresh_token")
}

func (c *client) bootstrapCSRF() {
	c.t.Helper()
	w := c.do(http.MethodGet, "/api/csrf", nil, nil)
	zhtest.AssertWith(c.t, w).Status(http.StatusOK)
	if c.csrf == "" {
		c.t.Fatal("no CSRF token returned by /api/csrf")
	}
}

func (c *client) login(email, password string) {
	c.t.Helper()
	w := c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": email, "password": password},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(c.t, w).Status(http.StatusOK)
}

func TestHealthEndpoints(t *testing.T) {
	handler := newServer(t, testConfig())
	for _, path := range []string{"/livez", "/readyz", "/startupz"} {
		w := zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, path).Build())
		zhtest.AssertWith(t, w).Status(http.StatusOK)
		if got := w.Body.String(); got != "ok" {
			t.Errorf("%s body = %q, want %q", path, got, "ok")
		}
	}
}

func TestPprofRequiresAuthWhenEnabled(t *testing.T) {
	cfg := testConfig()
	cfg.PprofEnabled = true
	cfg.PprofUsername = "pprof"
	cfg.PprofPassword = "secret"

	handler := newServer(t, cfg)

	// pprof only accepts loopback clients by default; emulate one.
	unauthorized := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	unauthorized.RemoteAddr = "127.0.0.1:1234"
	w := zhtest.Serve(handler, unauthorized)
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)

	// Correct credentials reach the profile index.
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("pprof:secret"))
	authorized := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	authorized.RemoteAddr = "127.0.0.1:1234"
	authorized.Header.Set("Authorization", auth)
	w = zhtest.Serve(handler, authorized)
	zhtest.AssertWith(t, w).Status(http.StatusOK)
}

func TestCompressionCanBeDisabled(t *testing.T) {
	// The SPA shell is HTML, and the API responses use +json suffixes; both
	// must be compressed now that nocache no longer sets no-transform.
	paths := []string{"/", "/api/openapi.json", "/api/does-not-exist"}

	for _, path := range paths {
		enabled := httptest.NewRequest(http.MethodGet, path, nil)
		enabled.Header.Set("Accept-Encoding", "gzip")
		w := zhtest.Serve(newServer(t, testConfig()), enabled)
		if got := w.Header().Get("Content-Encoding"); got != "gzip" {
			t.Errorf("%s: Content-Encoding with compression on = %q, want gzip", path, got)
		}

		cfg := testConfig()
		cfg.CompressEnabled = false
		disabled := httptest.NewRequest(http.MethodGet, path, nil)
		disabled.Header.Set("Accept-Encoding", "gzip")
		w = zhtest.Serve(newServer(t, cfg), disabled)
		if got := w.Header().Get("Content-Encoding"); got != "" {
			t.Errorf("%s: Content-Encoding with compression off = %q, want none", path, got)
		}
	}
}

func TestNotesRequireAuthentication(t *testing.T) {
	w := zhtest.Serve(newServer(t, testConfig()), zhtest.NewRequest(http.MethodGet, "/api/notes").Build())
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestMutatingRequestsRequireCSRF(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	// Authenticated, but without the CSRF header.
	w := c.do(http.MethodPost, "/api/notes", map[string]string{"title": "x"}, nil)
	zhtest.AssertWith(t, w).Status(http.StatusForbidden)

	// TokenResponseHeader mirrors a usable token on rejections too, so the
	// client can retry instead of making a separate bootstrap request.
	if token := w.Header().Get(csrfHeader); token == "" {
		t.Fatal("rejected mutation did not return a CSRF token header")
	}
}

func TestAPIResponsesAreUncacheable(t *testing.T) {
	w := zhtest.Serve(newServer(t, testConfig()), zhtest.NewRequest(http.MethodGet, "/api/csrf").Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)

	if got := w.Header().Get(httpx.HeaderCacheControl); !strings.Contains(got, httpx.CacheControlNoStore) {
		t.Fatalf("%s = %q, want %s", httpx.HeaderCacheControl, got, httpx.CacheControlNoStore)
	}
}

func TestLoginRequiresCSRF(t *testing.T) {
	// A login POST without a CSRF token must be rejected: a cross-site form
	// cannot sign a visitor into an attacker-controlled account.
	c := newClient(t)
	w := c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": "demo@example.com", "password": "password123"}, nil)
	zhtest.AssertWith(t, w).Status(http.StatusForbidden)
}

func TestRefreshRotatesSession(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	oldAccess, ok := c.accessCookie()
	if !ok {
		t.Fatal("login did not set an access cookie")
	}
	oldRefresh, ok := c.refreshCookie()
	if !ok {
		t.Fatal("login did not set a refresh cookie")
	}

	w := c.do(http.MethodPost, "/api/auth/refresh", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusNoContent)

	newAccess, ok := c.accessCookie()
	if !ok || newAccess.Value == oldAccess.Value {
		t.Fatal("refresh did not rotate the access cookie")
	}
	newRefresh, ok := c.refreshCookie()
	if !ok || newRefresh.Value == oldRefresh.Value {
		t.Fatal("refresh did not rotate the refresh cookie")
	}

	// The rotated access token still authenticates.
	w = c.do(http.MethodGet, "/api/me", nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusOK)
}

func TestRefreshRejectsReusedToken(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	oldRefresh, ok := c.refreshCookie()
	if !ok {
		t.Fatal("login did not set a refresh cookie")
	}

	w := c.do(http.MethodPost, "/api/auth/refresh", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusNoContent)

	// Replaying the rotated token must fail. Use the same client so the
	// revocation recorded by the first refresh is visible.
	c.extraCookies["refresh_token"] = oldRefresh
	w = c.do(http.MethodPost, "/api/auth/refresh", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestNoteLifecycle(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	// Create.
	w := c.do(http.MethodPost, "/api/notes",
		map[string]string{"title": "First", "content": "Hello"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusCreated)
	created := decode[struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}](t, w)
	if created.Data.ID == "" {
		t.Fatal("created note has no id")
	}

	// Update.
	w = c.do(http.MethodPatch, "/api/notes/"+created.Data.ID,
		map[string]string{"title": "Renamed"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	updated := decode[struct {
		Data struct {
			Title string `json:"title"`
		} `json:"data"`
	}](t, w)
	if updated.Data.Title != "Renamed" {
		t.Fatalf("title = %q, want %q", updated.Data.Title, "Renamed")
	}

	// List.
	w = c.do(http.MethodGet, "/api/notes", nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	list := decode[struct {
		Notes []struct {
			ID string `json:"id"`
		} `json:"notes"`
	}](t, w)
	if len(list.Notes) != 1 {
		t.Fatalf("expected 1 note, got %d", len(list.Notes))
	}

	// Delete.
	w = c.do(http.MethodDelete, "/api/notes/"+created.Data.ID, nil,
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusNoContent)

	// Gone.
	w = c.do(http.MethodGet, "/api/notes/"+created.Data.ID, nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusNotFound)
}

func TestNotesAreIsolatedBetweenUsers(t *testing.T) {
	// Both clients share one server, so this exercises the handler's owner
	// scoping instead of two separate stores.
	handler := newServer(t, testConfig())

	alice := newClientWithHandler(t, handler)
	alice.bootstrapCSRF()
	alice.do(http.MethodPost, "/api/auth/register", map[string]string{
		"name": "Alice", "email": "alice@example.com", "password": "password123",
	}, map[string]string{csrfHeader: alice.csrf})
	if _, ok := alice.accessCookie(); !ok {
		t.Fatal("alice did not receive a session")
	}

	bob := newClientWithHandler(t, handler)
	bob.bootstrapCSRF()
	w := bob.do(http.MethodPost, "/api/auth/register", map[string]string{
		"name": "Bob", "email": "bob@example.com", "password": "password123",
	}, map[string]string{csrfHeader: bob.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusCreated)

	w = alice.do(http.MethodPost, "/api/notes",
		map[string]string{"title": "Alice's secret"},
		map[string]string{csrfHeader: alice.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusCreated)
	note := decode[struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}](t, w)

	// Alice can read her own note; Bob cannot.
	w = alice.do(http.MethodGet, "/api/notes/"+note.Data.ID, nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	w = bob.do(http.MethodGet, "/api/notes/"+note.Data.ID, nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusNotFound)
}

func TestRegisterValidationError(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()

	w := c.do(http.MethodPost, "/api/auth/register",
		map[string]string{"name": "A", "email": "not-an-email", "password": "short"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusUnprocessableEntity).IsProblemDetail()
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()

	w := c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": "demo@example.com", "password": "wrong"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestLogoutEndsSession(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	w := c.do(http.MethodPost, "/api/auth/logout", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusNoContent)

	if _, ok := c.accessCookie(); ok {
		t.Error("access cookie still present after logout")
	}
	if _, ok := c.refreshCookie(); ok {
		t.Error("refresh cookie still present after logout")
	}

	w = c.do(http.MethodGet, "/api/me", nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestLogoutRevokesTokensServerSide(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	refreshCookie, refreshOK := c.refreshCookie()
	accessCookie, accessOK := c.accessCookie()
	if !refreshOK || !accessOK {
		t.Fatal("login did not set both auth cookies")
	}

	w := c.do(http.MethodPost, "/api/auth/logout", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusNoContent)

	// Replay the captured refresh token: logout must revoke it server-side,
	// not merely delete the browser cookies.
	c.extraCookies["refresh_token"] = refreshCookie
	w = c.do(http.MethodPost, "/api/auth/refresh", nil, map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)

	// The access token shares the refresh token's jti, so it is revoked too.
	w = c.do(http.MethodGet, "/api/me", nil, map[string]string{
		"Authorization": "Bearer " + accessCookie.Value,
	})
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestSPAFallbackServesIndex(t *testing.T) {
	// A fresh checkout embeds only web/dist/.gitignore. The fallback can only
	// be exercised once the frontend has been built.
	if _, err := fs.Stat(web.Dist, "dist/index.html"); err != nil {
		t.Skip("frontend not built; run `make build-web` to exercise the embedded SPA")
	}

	w := zhtest.Serve(newServer(t, testConfig()), zhtest.NewRequest(http.MethodGet, "/some/client/route").Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q, want text/html", ct)
	}
	if !strings.Contains(w.Body.String(), `id="app"`) {
		t.Fatal("SPA fallback did not serve the app shell")
	}
}

func TestAPIUnknownPathDoesNotFallBackToSPA(t *testing.T) {
	w := zhtest.Serve(newServer(t, testConfig()), zhtest.NewRequest(http.MethodGet, "/api/does-not-exist").Build())
	zhtest.AssertWith(t, w).Status(http.StatusNotFound)
}

func TestOpenAPIDocument(t *testing.T) {
	w := zhtest.Serve(newServer(t, testConfig()), zhtest.NewRequest(http.MethodGet, "/api/openapi.json").Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)

	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
		Tags    []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"tags"`
		Components struct {
			SecuritySchemes map[string]json.RawMessage `json:"securitySchemes"`
		} `json:"components"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi version = %q, want 3.1.0", doc.OpenAPI)
	}
	for _, path := range []string{"/api/auth/login", "/api/notes", "/api/notes/{id}"} {
		if _, ok := doc.Paths[path]; !ok {
			t.Errorf("OpenAPI document is missing path %q", path)
		}
	}

	// Public operations must not be documented as requiring authentication.
	for path, method := range map[string]string{
		"/api/auth/login":    "post",
		"/api/auth/register": "post",
		"/api/auth/refresh":  "post",
		"/api/auth/logout":   "post",
		"/api/csrf":          "get",
	} {
		op, ok := doc.Paths[path][method]
		if !ok {
			t.Errorf("OpenAPI document is missing %s %s", method, path)
			continue
		}
		var parsed struct {
			Security []map[string][]string `json:"security"`
		}
		if err := json.Unmarshal(op, &parsed); err != nil {
			t.Errorf("decode %s %s: %v", method, path, err)
			continue
		}
		if len(parsed.Security) != 0 {
			t.Errorf("%s %s is documented as requiring auth: %v", method, path, parsed.Security)
		}
	}

	// Both authentication schemes are declared.
	for _, name := range []string{"cookieAuth", "bearerAuth"} {
		if _, ok := doc.Components.SecuritySchemes[name]; !ok {
			t.Errorf("OpenAPI document is missing security scheme %q", name)
		}
	}

	// A protected operation must be documented as accepting either scheme.
	var protected struct {
		Security []map[string][]string `json:"security"`
	}
	if err := json.Unmarshal(doc.Paths["/api/notes"]["get"], &protected); err != nil {
		t.Fatalf("decode GET /api/notes: %v", err)
	}
	names := map[string]bool{}
	for _, requirement := range protected.Security {
		// Each requirement must name exactly one scheme. Combining both in one
		// object would document AND instead of the intended OR.
		if len(requirement) != 1 {
			t.Errorf("security requirement = %v, want one scheme per alternative", requirement)
		}
		for name := range requirement {
			names[name] = true
		}
	}
	if !names["cookieAuth"] || !names["bearerAuth"] {
		t.Errorf("GET /api/notes security = %v, want cookieAuth and bearerAuth", names)
	}

	// The notes tag documents the CSRF rule for cookie clients.
	foundCSRFNote := false
	for _, tag := range doc.Tags {
		if tag.Name == "notes" && strings.Contains(tag.Description, "X-CSRF-Token") {
			foundCSRFNote = true
		}
	}
	if !foundCSRFNote {
		t.Error("notes tag does not document the CSRF header requirement")
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return v
}

func TestAuthCookieAttributes(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()

	w := c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": "demo@example.com", "password": "password123"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusOK)

	access := responseCookie(w, "access_token")
	refresh := responseCookie(w, "refresh_token")
	if access == nil || refresh == nil {
		t.Fatal("login did not set both auth cookies")
	}

	zhtest.AssertEqual(t, "/api", access.Path)
	zhtest.AssertEqual(t, http.SameSiteLaxMode, access.SameSite)
	zhtest.AssertTrue(t, access.HttpOnly)
	zhtest.AssertFalse(t, access.Secure) // testConfig uses plain HTTP

	zhtest.AssertEqual(t, "/api/auth", refresh.Path)
	zhtest.AssertEqual(t, http.SameSiteLaxMode, refresh.SameSite)
	zhtest.AssertTrue(t, refresh.HttpOnly)
	zhtest.AssertFalse(t, refresh.Secure)
}

func TestBearerTokenCanWriteWithoutCSRF(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	access, ok := c.accessCookie()
	if !ok {
		t.Fatal("login did not set an access cookie")
	}

	// A separate client with no cookies and no CSRF token, only a Bearer header.
	bearer := newClientWithHandler(t, c.handler)
	w := bearer.do(http.MethodPost, "/api/notes",
		map[string]string{"title": "written by a Bearer client"},
		map[string]string{"Authorization": "Bearer " + access.Value})
	zhtest.AssertWith(t, w).Status(http.StatusCreated)
}

func TestListNotesRejectsZeroLimit(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	w := c.do(http.MethodGet, "/api/notes?limit=0", nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusUnprocessableEntity).IsProblemDetail()

	w = c.do(http.MethodGet, "/api/notes?limit=1", nil, nil)
	zhtest.AssertWith(t, w).Status(http.StatusOK)
}

func TestAPIRootDoesNotFallBackToSPA(t *testing.T) {
	handler := newServer(t, testConfig())
	for _, path := range []string{"/api", "/api/"} {
		w := zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, path).Build())
		zhtest.AssertWith(t, w).Status(http.StatusNotFound)
	}
}

func TestHSTSWithSecureCookies(t *testing.T) {
	cfg := testConfig()
	cfg.SecureCookies = true

	req := zhtest.NewRequest(http.MethodGet, "/livez").
		WithHeader("X-Forwarded-Proto", "https").
		Build()
	w := zhtest.Serve(newServer(t, cfg), req)
	if got := w.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=") {
		t.Fatalf("Strict-Transport-Security = %q, want HSTS", got)
	}

	// HSTS is opt-in with secure cookies; the default test config has them off.
	req = zhtest.NewRequest(http.MethodGet, "/livez").
		WithHeader("X-Forwarded-Proto", "https").
		Build()
	w = zhtest.Serve(newServer(t, testConfig()), req)
	if got := w.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("Strict-Transport-Security = %q, want none", got)
	}
}

func TestDemoAccountSeededOnlyInDevMode(t *testing.T) {
	cfg := testConfig()
	cfg.DevMode = false

	c := newClientWithHandler(t, newServer(t, cfg))
	c.bootstrapCSRF()
	w := c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": "demo@example.com", "password": "password123"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)
}

func TestLoginRateLimited(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()

	var w *httptest.ResponseRecorder
	// One over the configured credential-endpoint limit must be rejected.
	for i := 0; i <= config.DefaultAuthRateLimit; i++ {
		w = c.do(http.MethodPost, "/api/auth/login", map[string]string{},
			map[string]string{csrfHeader: c.csrf})
	}
	zhtest.AssertWith(t, w).Status(http.StatusTooManyRequests)
}

func responseCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

type denyRateLimitStore struct{}

func (denyRateLimitStore) CheckAndRecord(context.Context, ratelimit.CheckRequest) (ratelimit.CheckResult, error) {
	// The zero-value result denies the request.
	return ratelimit.CheckResult{}, nil
}

func (denyRateLimitStore) Close() error { return nil }

func TestInjectedRateLimitStore(t *testing.T) {
	handler := newServerWithOptions(t, testConfig(), api.Options{RateLimitStore: denyRateLimitStore{}})
	c := newClientWithHandler(t, handler)
	c.bootstrapCSRF()

	w := c.do(http.MethodPost, "/api/auth/login", map[string]string{},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusTooManyRequests)
}

func TestTrustedProxyRateLimitKeys(t *testing.T) {
	cfg := testConfig()
	cfg.TrustProxyHeaders = true

	c := newClientWithHandler(t, newServer(t, cfg))
	c.bootstrapCSRF()

	var w *httptest.ResponseRecorder
	for i := 0; i <= config.DefaultAuthRateLimit; i++ {
		w = c.do(http.MethodPost, "/api/auth/login", map[string]string{},
			map[string]string{
				csrfHeader:        c.csrf,
				"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i+1),
			})
	}
	// Every request has a different trusted client address, so none is limited.
	zhtest.AssertWith(t, w).Status(http.StatusUnprocessableEntity)
}

// failingRevocation lets tests simulate a revocation backend outage.
type failingRevocation struct {
	revokeErr  error
	consumeErr error
	revoked    map[string]bool
}

func (f *failingRevocation) Revoke(_ context.Context, jti string, _ time.Duration) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	if f.revoked == nil {
		f.revoked = map[string]bool{}
	}
	f.revoked[jti] = true
	return nil
}

func (f *failingRevocation) IsRevoked(_ context.Context, jti string) (bool, error) {
	return f.revoked[jti], nil
}

func (f *failingRevocation) Consume(_ context.Context, jti string, _ time.Duration) (bool, error) {
	if f.consumeErr != nil {
		return false, f.consumeErr
	}
	if f.revoked[jti] {
		return false, nil
	}
	if f.revoked == nil {
		f.revoked = map[string]bool{}
	}
	f.revoked[jti] = true
	return true, nil
}

func (f *failingRevocation) Close() error { return nil }

func TestLogoutKeepsCookiesWhenRevocationFails(t *testing.T) {
	handler := newServerWithOptions(t, testConfig(), api.Options{
		Revocation: &failingRevocation{revokeErr: errors.New("redis unavailable")},
	})
	c := newClientWithHandler(t, handler)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	w := c.do(http.MethodPost, "/api/auth/logout", nil, map[string]string{csrfHeader: c.csrf})

	zhtest.AssertEqual(t, http.StatusInternalServerError, w.Code)
	if _, ok := c.accessCookie(); !ok {
		t.Error("access cookie was cleared despite failed revocation")
	}
	if _, ok := c.refreshCookie(); !ok {
		t.Error("refresh cookie was cleared despite failed revocation")
	}
}

func TestRefreshReturnsServerErrorWhenConsumeFails(t *testing.T) {
	handler := newServerWithOptions(t, testConfig(), api.Options{
		Revocation: &failingRevocation{consumeErr: errors.New("redis unavailable")},
	})
	c := newClientWithHandler(t, handler)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	w := c.do(http.MethodPost, "/api/auth/refresh", nil, map[string]string{csrfHeader: c.csrf})

	// A backend failure is not a dead session. The client must not sign out.
	zhtest.AssertEqual(t, http.StatusInternalServerError, w.Code)
	if _, ok := c.refreshCookie(); !ok {
		t.Error("refresh cookie was cleared after a backend failure")
	}
}

func TestBearerExemptionRequiresCanonicalScheme(t *testing.T) {
	c := newClient(t)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	for _, auth := range []string{"bearer ", "Bearer "} {
		w := c.do(http.MethodPost, "/api/notes",
			map[string]string{"title": "must be rejected"},
			map[string]string{"Authorization": auth})
		zhtest.AssertEqual(t, http.StatusForbidden, w.Code)
	}
}

func TestStaticCacheAndETag(t *testing.T) {
	if _, err := fs.Stat(web.Dist, "dist/index.html"); err != nil {
		t.Skip("frontend not built; run `make build-web` to exercise embedded assets")
	}
	entries, err := fs.ReadDir(web.Dist, "dist/assets")
	if err != nil {
		t.Skipf("no built assets: %v", err)
	}
	var name string
	for _, entry := range entries {
		if !entry.IsDir() {
			name = entry.Name()
			break
		}
	}
	if name == "" {
		t.Skip("no built asset files")
	}

	handler := newServer(t, testConfig())
	path := "/assets/" + name

	w := zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, path).Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	wantCache := httpx.CacheControlPublic + ", " + httpx.CacheControlMaxAge + "=31536000, " + httpx.CacheControlImmutable
	if got := w.Header().Get(httpx.HeaderCacheControl); got != wantCache {
		t.Fatalf("%s = %q, want %q", httpx.HeaderCacheControl, got, wantCache)
	}
	etag := w.Header().Get(httpx.HeaderETag)
	if etag == "" {
		t.Fatal("asset response has no ETag")
	}

	w = zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, path).
		WithHeader(httpx.HeaderIfNoneMatch, etag).Build())
	zhtest.AssertEqual(t, http.StatusNotModified, w.Code)

	w = zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, "/").Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)
	if got := w.Header().Get(httpx.HeaderCacheControl); got != httpx.CacheControlNoCache {
		t.Fatalf("SPA shell %s = %q, want %q", httpx.HeaderCacheControl, got, httpx.CacheControlNoCache)
	}
}

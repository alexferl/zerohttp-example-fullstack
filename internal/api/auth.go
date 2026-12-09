package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	zh "github.com/alexferl/zerohttp"
	"github.com/alexferl/zerohttp/middleware/jwtauth"
	"github.com/alexferl/zerohttp/middleware/ratelimit"
	"github.com/alexferl/zerohttp/openapi"

	"github.com/alexferl/zerohttp-example-fullstack/internal/auth"
	"github.com/alexferl/zerohttp-example-fullstack/internal/store"
)

// AuthHandler serves the authentication endpoints.
type AuthHandler struct {
	Store             store.DataStore
	TokenStore        jwtauth.ConsumingStore
	JWT               jwtauth.Config
	RateLimitStore    ratelimit.Store
	RateLimit         int
	RateWindow        time.Duration
	TrustProxyHeaders bool
}

// Register creates a user and signs them in.
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request, req *RegisterRequest) (*DataResponse[User], error) {
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	u, err := h.Store.CreateUser(r.Context(), store.User{
		Name:         req.Name,
		Email:        req.Email,
		PasswordHash: hash,
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, zh.NewProblemDetail(http.StatusConflict, "An account with this email already exists.")
		}
		return nil, err
	}

	tokens, err := h.issueTokens(r, u.ID)
	if err != nil {
		return nil, err
	}
	SetAuthCookies(w, tokens, h.JWT)

	return &DataResponse[User]{Data: toUser(u)}, nil
}

// Login verifies credentials and signs the user in.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request, req *LoginRequest) (*DataResponse[User], error) {
	u, err := h.Store.UserByEmail(r.Context(), req.Email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Do the same password work as a real check so an unknown account
			// cannot be identified by timing.
			auth.VerifyDummy(req.Password)
			return nil, invalidCredentials()
		}
		return nil, err
	}
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		return nil, invalidCredentials()
	}

	tokens, err := h.issueTokens(r, u.ID)
	if err != nil {
		return nil, err
	}
	SetAuthCookies(w, tokens, h.JWT)

	return &DataResponse[User]{Data: toUser(u)}, nil
}

// Logout revokes the refresh token and clears the auth cookies.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request, _ *openapi.NoBody) (*openapi.NoContent, error) {
	// The refresh cookie is path-scoped to /api/auth, so revoke it before the
	// response clears it. An invalid or missing token still clears the
	// cookies, making logout idempotent.
	refreshName := h.JWT.Cookie.RefreshName
	if refreshName == "" {
		refreshName = jwtauth.DefaultCookieConfig.RefreshName
	}
	if c, err := r.Cookie(refreshName); err == nil && c.Value != "" {
		if claims, err := h.TokenStore.Validate(r.Context(), c.Value); err == nil {
			if err := h.TokenStore.Revoke(r.Context(), claimsAsMap(claims)); err != nil {
				// Leave the cookies in place so the client can retry. Reporting
				// success here would strand a still-valid refresh token.
				return nil, fmt.Errorf("revoke refresh token: %w", err)
			}
		}
	}

	ClearAuthCookies(w, h.JWT)
	return &openapi.NoContent{}, nil
}

// Refresh rotates the token pair using the refresh cookie. It returns no body:
// the new tokens are delivered only as HttpOnly cookies.
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request, _ *openapi.NoBody) (*openapi.NoContent, error) {
	name := h.JWT.Cookie.RefreshName
	if name == "" {
		name = jwtauth.DefaultCookieConfig.RefreshName
	}

	cookie, err := r.Cookie(name)
	if err != nil || cookie.Value == "" {
		return nil, invalidRefreshToken()
	}

	claims, err := h.TokenStore.Validate(r.Context(), cookie.Value)
	if err != nil {
		return nil, invalidRefreshToken()
	}
	normalized := claimsAsMap(claims)

	if tokenType, _ := normalized[jwtauth.JWTClaimType].(string); tokenType != jwtauth.TokenTypeRefresh {
		return nil, invalidRefreshToken()
	}

	userID, _ := normalized[jwtauth.JWTClaimSubject].(string)
	if userID == "" {
		return nil, invalidRefreshToken()
	}

	// Consume atomically checks and revokes the presented token. Only one
	// concurrent refresh can win, so a refresh token remains single-use.
	consumed, err := h.TokenStore.Consume(r.Context(), normalized)
	if err != nil {
		return nil, fmt.Errorf("consume refresh token: %w", err)
	}
	if !consumed {
		return nil, invalidRefreshToken()
	}

	tokens, err := h.issueTokens(r, userID)
	if err != nil {
		return nil, err
	}
	SetAuthCookies(w, tokens, h.JWT)

	return &openapi.NoContent{}, nil
}

// Me returns the authenticated user.
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request, _ *openapi.NoBody) (*DataResponse[User], error) {
	u, err := h.Store.UserByID(r.Context(), userIDFromRequest(r))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, zh.NewProblemDetail(http.StatusUnauthorized, "Authentication required.")
		}
		return nil, err
	}
	return &DataResponse[User]{Data: toUser(u)}, nil
}

// Tokens holds a freshly issued token pair.
type Tokens struct {
	AccessToken  string
	RefreshToken string
}

// issueTokens mints an access/refresh pair for userID.
//
// Both tokens deliberately share one jti: jwtauth checks revocation by jti,
// so revoking the refresh token at logout also revokes the access token issued
// alongside it. See TestLogoutRevokesTokensServerSide.
func (h *AuthHandler) issueTokens(r *http.Request, userID string) (Tokens, error) {
	claims := jwtauth.HS256Claims{
		jwtauth.JWTClaimSubject: userID,
		jwtauth.JWTClaimJWTID:   fmt.Sprintf("%s-%d", userID, time.Now().UnixNano()),
	}

	access, err := jwtauth.GenerateAccessToken(r, claims, h.JWT)
	if err != nil {
		return Tokens{}, fmt.Errorf("generate access token: %w", err)
	}

	refresh, err := jwtauth.GenerateRefreshToken(r, claims, h.JWT)
	if err != nil {
		return Tokens{}, fmt.Errorf("generate refresh token: %w", err)
	}

	return Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

func toUser(u store.User) User {
	return User{
		ID:        u.ID,
		Name:      u.Name,
		Email:     u.Email,
		CreatedAt: u.CreatedAt,
	}
}

// invalidCredentials is the single response for every login failure.
func invalidCredentials() error {
	return zh.NewProblemDetail(http.StatusUnauthorized, "Invalid email or password.")
}

// invalidRefreshToken is the single response for every refresh failure.
func invalidRefreshToken() error {
	return zh.NewProblemDetail(http.StatusUnauthorized, "Invalid or expired refresh token.")
}

// RegisterRoutes registers the authentication endpoints on api, a group that
// carries the JWT middleware. The public routes opt out of JWT validation with
// jwtauth.Config.ExcludedPaths and declare an empty Security list so OpenAPI
// documents them as public too.
func (h *AuthHandler) RegisterRoutes(api zh.Router) {
	// These endpoints are unauthenticated but still CSRF-protected. A shared
	// limiter slows credential stuffing from a single address.
	authLimiter := ratelimit.New(ratelimit.Config{
		Rate:         h.RateLimit,
		Window:       h.RateWindow,
		Store:        h.RateLimitStore,
		KeyExtractor: rateLimitKey(h.TrustProxyHeaders),
	})

	api.POST("/api/auth/register", openapi.Handler[RegisterRequest, DataResponse[User]](
		openapi.Endpoint{
			OperationID: "register",
			Summary:     "Create an account",
			Tags:        []string{"auth"},
			Status:      http.StatusCreated,
			// Public: not every operation in the JWT group requires a token.
			Security: []string{},
		},
		h.Register,
	), authLimiter)

	api.POST("/api/auth/login", openapi.Handler[LoginRequest, DataResponse[User]](
		openapi.Endpoint{
			OperationID: "login",
			Summary:     "Sign in",
			Tags:        []string{"auth"},
			Security:    []string{},
		},
		h.Login,
	), authLimiter)

	api.POST("/api/auth/refresh", openapi.Handler[openapi.NoBody, openapi.NoContent](
		openapi.Endpoint{
			OperationID: "refresh",
			Summary:     "Rotate the token pair",
			Description: "Requires the refresh-token cookie and a valid CSRF token. " +
				"The rotated pair is delivered only as Set-Cookie headers; the response has no body.",
			Tags: []string{"auth"},
			// Authenticated by the refresh cookie, not the access token, so
			// the document must not claim the cookieAuth scheme applies.
			Security: []string{},
		},
		h.Refresh,
	))

	api.POST("/api/auth/logout", openapi.Handler[openapi.NoBody, openapi.NoContent](
		openapi.Endpoint{
			OperationID: "logout",
			Summary:     "Sign out",
			Description: "Revokes the refresh token when present and clears both auth cookies. Idempotent.",
			Tags:        []string{"auth"},
			// Idempotent and valid without an access token.
			Security: []string{},
		},
		h.Logout,
	))

	api.GET("/api/me", openapi.Handler[openapi.NoBody, DataResponse[User]](
		openapi.Endpoint{
			OperationID: "me",
			Summary:     "Get the signed-in user",
			Tags:        []string{"auth"},
		},
		h.Me,
	))
}

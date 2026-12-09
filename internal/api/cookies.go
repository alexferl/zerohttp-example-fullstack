package api

import (
	"net/http"

	"github.com/alexferl/zerohttp/middleware/jwtauth"
)

// SetAuthCookies writes the access and refresh cookies.
//
// The access token cookie is scoped to "/api" so API requests carry it but
// static assets do not. The refresh token cookie is scoped to the refresh path
// (default "/api/auth") so it is only sent to the endpoints that need it. Both
// are HttpOnly, which keeps them out of reach of JavaScript.
func SetAuthCookies(w http.ResponseWriter, t Tokens, cfg jwtauth.Config) {
	jwtauth.SetCookie(w, t.AccessToken, cfg)
	jwtauth.SetRefreshCookie(w, t.RefreshToken, cfg)
}

// ClearAuthCookies deletes both auth cookies.
func ClearAuthCookies(w http.ResponseWriter, cfg jwtauth.Config) {
	jwtauth.DeleteCookie(w, cfg)
	jwtauth.DeleteRefreshCookie(w, cfg)
}

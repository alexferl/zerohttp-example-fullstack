package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRateLimitKey(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.RemoteAddr = "192.0.2.1:1234"

	if got := rateLimitKey(false)(req); got != "192.0.2.1" {
		t.Fatalf("rateLimitKey(false) = %q, want the remote address", got)
	}

	req.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	if got := rateLimitKey(true)(req); got != "203.0.113.7" {
		t.Fatalf("rateLimitKey(true) = %q, want the first forwarded address", got)
	}

	req.Header.Del("X-Forwarded-For")
	if got := rateLimitKey(true)(req); got != "192.0.2.1" {
		t.Fatalf("rateLimitKey(true) fallback = %q, want the remote address", got)
	}
}

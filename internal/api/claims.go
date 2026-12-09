package api

import (
	"net/http"
	"reflect"

	"github.com/alexferl/zerohttp/middleware/jwtauth"
)

// userIDFromRequest returns the subject claim set by the JWT middleware.
func userIDFromRequest(r *http.Request) string {
	return jwtauth.GetClaims(r).Subject()
}

// claimsAsMap converts claims returned by a Store.Validate implementation to
// map[string]any.
//
// The built-in HS256 store already returns map[string]any, but the Store
// interface allows any type, and jwtauth.Store.Revoke requires a map. The
// fallback uses reflection to stay correct for a custom store.
func claimsAsMap(claims jwtauth.JWTClaims) map[string]any {
	if m, ok := claims.(map[string]any); ok {
		return m
	}
	if m, ok := claims.(jwtauth.HS256Claims); ok {
		return m
	}

	v := reflect.ValueOf(claims)
	if v.Kind() != reflect.Map || v.Type().Key().Kind() != reflect.String || v.Type().Elem().Kind() != reflect.Interface {
		return nil
	}

	m := make(map[string]any, v.Len())
	iter := v.MapRange()
	for iter.Next() {
		m[iter.Key().String()] = iter.Value().Interface()
	}
	return m
}

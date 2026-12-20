package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// InternalAdminMiddleware restricts operational/admin endpoints using a dedicated bearer secret.
// When adminToken is empty, access is denied across all requests so internal surfaces are never exposed unauthenticated.
func InternalAdminMiddleware(adminToken string) func(http.Handler) http.Handler {
	expected := strings.TrimSpace(adminToken)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if expected == "" {
				http.Error(w, `{"error":"internal admin endpoints are disabled"}`, http.StatusForbidden)
				return
			}

			authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			const prefix = "Bearer "
			if !strings.HasPrefix(authHeader, prefix) {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}

			provided := strings.TrimSpace(strings.TrimPrefix(authHeader, prefix))
			if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
				http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

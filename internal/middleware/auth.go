package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
)

type contextKey struct{}

func ContextWithUserID(ctx context.Context, userID string) context.Context {
	return auth.ContextWithUserID(ctx, userID)
}

func GetUserID(ctx context.Context) (string, bool) {
	return auth.GetUserID(ctx)
}

func AuthMiddleware(secret string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			parts := strings.Fields(authHeader)

			if len(parts) != 2 || parts[0] != "Bearer" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			jwtToken := parts[1]

			claims, err := auth.ValidateAccessToken(jwtToken, secret)

			if err != nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			if claims.Subject == "" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			ctx := ContextWithUserID(r.Context(), claims.Subject)
			r = r.WithContext(ctx)

			h.ServeHTTP(w, r)

		})
	}
}

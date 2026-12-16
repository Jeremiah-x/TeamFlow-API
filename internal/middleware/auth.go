package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
)

type contextKey struct{}

var userIDKey = contextKey{}

func ContextWithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userIDKey, userID)
}

func GetUserID(ctx context.Context) (string, bool) {
	userID := ctx.Value(userIDKey)

	str, ok := userID.(string)

	if !ok {
		return "", false
	}

	return str, true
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

			ctx := context.WithValue(r.Context(), userIDKey, claims.Subject)
			r = r.WithContext(ctx)

			h.ServeHTTP(w, r)

		})
	}
}

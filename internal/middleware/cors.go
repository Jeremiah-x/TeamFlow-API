package middleware

import (
	"net/http"
	"strings"
)

const (
	corsAllowedMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	corsAllowedHeaders = "Authorization, Content-Type"
	corsExposedHeaders = "X-RateLimit-Limit, X-RateLimit-Remaining, X-RateLimit-Reset, Retry-After"
	corsMaxAge         = "3600"
)

// CORSConfig configures explicit cross-origin resource sharing behavior.
type CORSConfig struct {
	AllowedOrigins   []string
	AllowCredentials bool
}

// CORS enforces explicit allowlist origin matching, handles OPTIONS preflight requests,
// and never combines wildcard '*' origins with Access-Control-Allow-Credentials: true.
func CORS(cfg CORSConfig) func(http.Handler) http.Handler {
	allowWildcard := false
	exactOrigins := make(map[string]bool, len(cfg.AllowedOrigins))
	for _, raw := range cfg.AllowedOrigins {
		trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			if !cfg.AllowCredentials {
				allowWildcard = true
			}
			continue
		}
		exactOrigins[strings.ToLower(trimmed)] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")

			origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			isPreflight := r.Method == http.MethodOptions &&
				origin != "" &&
				r.Header.Get("Access-Control-Request-Method") != ""
			if isPreflight {
				w.Header().Add("Vary", "Access-Control-Request-Method")
				w.Header().Add("Vary", "Access-Control-Request-Headers")
			}

			var matchedOrigin string
			if origin != "" {
				if exactOrigins[strings.ToLower(origin)] {
					matchedOrigin = origin
				} else if allowWildcard && !cfg.AllowCredentials {
					matchedOrigin = "*"
				}
			}

			if matchedOrigin != "" {
				w.Header().Set("Access-Control-Allow-Origin", matchedOrigin)

				w.Header().Set("Access-Control-Expose-Headers", corsExposedHeaders)
				// Never set Allow-Credentials with wildcard '*'.
				if cfg.AllowCredentials && matchedOrigin != "*" {
					w.Header().Set("Access-Control-Allow-Credentials", "true")
				}
				if isPreflight {
					w.Header().Set("Access-Control-Allow-Methods", corsAllowedMethods)
					w.Header().Set("Access-Control-Allow-Headers", corsAllowedHeaders)
					w.Header().Set("Access-Control-Max-Age", corsMaxAge)
				}
			}

			if isPreflight {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

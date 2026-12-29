package middleware

import (
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
)

// FailureMode defines how the rate-limit middleware reacts when Redis or the limiter returns an error.
type FailureMode string

const (
	// FailClosed rejects requests with HTTP 503 when the rate limiter backend is unavailable.
	FailClosed FailureMode = "fail_closed"
	// FailOpen logs the backend error and allows requests through when the rate limiter backend is unavailable.
	FailOpen FailureMode = "fail_open"
)

// RateLimitMetrics records rate limiting outcomes by scope and decision.
type RateLimitMetrics interface {
	ObserveRateLimitDecision(scope, decision string)
}

// RateLimitPolicy configures a rate-limiting middleware instance.
type RateLimitPolicy struct {
	Scope       string
	Limit       int
	Window      time.Duration
	FailureMode FailureMode
	KeyFunc     func(r *http.Request) string
	Metrics     RateLimitMetrics
}

// RateLimit enforces a distributed rate limit using limiter and policy.
func RateLimit(limiter ratelimit.Limiter, policy RateLimitPolicy) func(http.Handler) http.Handler {
	failureMode := policy.FailureMode
	if failureMode == "" {
		failureMode = FailClosed
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limiter == nil || policy.KeyFunc == nil || policy.Limit <= 0 || policy.Window <= 0 {
				next.ServeHTTP(w, r)
				return
			}

			key := strings.TrimSpace(policy.KeyFunc(r))
			if key == "" {
				if failureMode == FailClosed {
					writeRateLimitError(w, http.StatusForbidden, `{"error":"rate limit identity unavailable"}`)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			res, err := limiter.Allow(r.Context(), key, policy.Limit, policy.Window)
			if err != nil {
				slog.Error("rate limiter backend failure",
					"scope", policy.Scope,
					"failure_mode", failureMode,
					"key", key,
					"error", err,
				)
				if policy.Metrics != nil {
					policy.Metrics.ObserveRateLimitDecision(policy.Scope, "error_"+string(failureMode))
				}
				if failureMode == FailClosed {
					writeRateLimitError(w, http.StatusServiceUnavailable, `{"error":"rate limiter unavailable"}`)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(res.Limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(res.ResetAt.Unix(), 10))

			if !res.Allowed {
				if policy.Metrics != nil {
					policy.Metrics.ObserveRateLimitDecision(policy.Scope, "denied")
				}
				retryAfterSec := int(math.Ceil(res.RetryAfter.Seconds()))
				if retryAfterSec < 1 {
					retryAfterSec = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(retryAfterSec))
				writeRateLimitError(w, http.StatusTooManyRequests, `{"error":"rate limit exceeded"}`)
				return
			}

			if policy.Metrics != nil {
				policy.Metrics.ObserveRateLimitDecision(policy.Scope, "allowed")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AuthIPRateLimit limits unauthenticated auth requests per IP (fail-closed on Redis outage).
func AuthIPRateLimit(limiter ratelimit.Limiter, limit int, window time.Duration, trustedProxies []*net.IPNet) func(http.Handler) http.Handler {
	return RateLimit(limiter, RateLimitPolicy{
		Scope:       "auth_ip",
		Limit:       limit,
		Window:      window,
		FailureMode: FailClosed,
		KeyFunc: func(r *http.Request) string {
			return ratelimit.AuthKey(ClientIP(r, trustedProxies))
		},
	})
}

// PasswordResetIPRateLimit limits unauthenticated password-reset requests per IP (fail-closed on Redis outage).
func PasswordResetIPRateLimit(limiter ratelimit.Limiter, limit int, window time.Duration, trustedProxies []*net.IPNet) func(http.Handler) http.Handler {
	return RateLimit(limiter, RateLimitPolicy{
		Scope:       "password_reset_ip",
		Limit:       limit,
		Window:      window,
		FailureMode: FailClosed,
		KeyFunc: func(r *http.Request) string {
			return ratelimit.PasswordResetKey(ClientIP(r, trustedProxies))
		},
	})
}

// UserAPIRateLimit limits authenticated API requests per user ID (fail-open with loud logging on Redis outage).
func UserAPIRateLimit(limiter ratelimit.Limiter, limit int, window time.Duration) func(http.Handler) http.Handler {
	return RateLimit(limiter, RateLimitPolicy{
		Scope:       "user_api",
		Limit:       limit,
		Window:      window,
		FailureMode: FailOpen,
		KeyFunc: func(r *http.Request) string {
			userID, ok := GetUserID(r.Context())
			if !ok || userID == "" {
				return ""
			}
			return ratelimit.UserKey(userID)
		},
	})
}

// InvitationRateLimit limits invitation creation per authenticated user ID across all organizations (fail-closed).
func InvitationRateLimit(limiter ratelimit.Limiter, limit int, window time.Duration) func(http.Handler) http.Handler {
	return RateLimit(limiter, RateLimitPolicy{
		Scope:       "invitation_create",
		Limit:       limit,
		Window:      window,
		FailureMode: FailClosed,
		KeyFunc: func(r *http.Request) string {
			userID, ok := GetUserID(r.Context())
			if !ok || userID == "" {
				return ""
			}
			return ratelimit.InvitationKey(userID)
		},
	})
}

// ClientIP extracts the caller IP address, trusting forwarding headers only when RemoteAddr matches trustedProxies.
func ClientIP(r *http.Request, trustedProxies []*net.IPNet) string {
	remoteIP := parseRemoteIP(r.RemoteAddr)
	if remoteIP == nil {
		return strings.TrimSpace(r.RemoteAddr)
	}

	if !isTrustedProxy(remoteIP, trustedProxies) {
		return remoteIP.String()
	}

	// Walk X-Forwarded-For from right to left and return the rightmost untrusted IP
	// so spoofed left-hand headers injected by the client are ignored.
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := net.ParseIP(strings.TrimSpace(parts[i]))
			if candidate == nil {
				continue
			}
			if !isTrustedProxy(candidate, trustedProxies) {
				return candidate.String()
			}
		}
	}

	if xRealIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); xRealIP != "" {
		if candidate := net.ParseIP(xRealIP); candidate != nil && !isTrustedProxy(candidate, trustedProxies) {
			return candidate.String()
		}
	}

	return remoteIP.String()
}

func parseRemoteIP(remoteAddr string) net.IP {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(trimmed)
}

func isTrustedProxy(ip net.IP, trustedProxies []*net.IPNet) bool {
	if ip == nil || len(trustedProxies) == 0 {
		return false
	}
	for _, cidr := range trustedProxies {
		if cidr != nil && cidr.Contains(ip) {
			return true
		}
	}
	return false
}

func writeRateLimitError(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

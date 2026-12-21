package ratelimit

import (
	"context"
	"fmt"
	"time"
)

// Result describes the outcome of evaluating a rate-limit counter.
type Result struct {
	Allowed    bool
	Limit      int
	Remaining  int
	ResetAt    time.Time
	RetryAfter time.Duration
}

// Limiter checks and updates distributed rate-limit counters.
type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (Result, error)
}

// AuthKey returns the per-IP rate-limit key for unauthenticated auth endpoints.
func AuthKey(ip string) string {
	return fmt.Sprintf("rate_limit:auth:%s", ip)
}

// UserKey returns the per-user rate-limit key for authenticated API endpoints.
func UserKey(userID string) string {
	return fmt.Sprintf("rate_limit:user:%s", userID)
}

// InvitationKey returns the per-user rate-limit key for invitation creation.
func InvitationKey(userID string) string {
	return fmt.Sprintf("rate_limit:invitation:%s", userID)
}

// PasswordResetKey returns the per-IP rate-limit key for password reset requests.
func PasswordResetKey(ip string) string {
	return fmt.Sprintf("rate_limit:password_reset:%s", ip)
}

package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const defaultOpTimeout = 2 * time.Second

// allowScript atomically increments the counter and sets/preserves expiration in a single Redis operation.
var allowScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
if ttl < 0 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
	ttl = tonumber(ARGV[1])
end
return {current, ttl}
`)

// RedisLimiter implements distributed rate limiting using atomic Redis Lua execution.
type RedisLimiter struct {
	client    redis.Cmdable
	opTimeout time.Duration
	nowFn     func() time.Time
}

// NewRedisLimiter creates a Redis-backed Limiter.
func NewRedisLimiter(client redis.Cmdable) (*RedisLimiter, error) {
	if client == nil {
		return nil, errors.New("redis client is required")
	}
	return &RedisLimiter{
		client:    client,
		opTimeout: defaultOpTimeout,
		nowFn:     func() time.Time { return time.Now().UTC() },
	}, nil
}

// Allow increments the counter for key and reports whether the request fits inside limit per window.
func (l *RedisLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (Result, error) {
	if l == nil || l.client == nil {
		return Result{}, errors.New("redis limiter is not initialized")
	}
	if key == "" {
		return Result{}, errors.New("rate limit key is required")
	}
	if limit <= 0 {
		return Result{}, errors.New("rate limit must be positive")
	}
	if window <= 0 {
		return Result{}, errors.New("rate limit window must be positive")
	}

	windowMs := window.Milliseconds()
	if windowMs <= 0 {
		windowMs = 1
	}

	opCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		opCtx, cancel = context.WithTimeout(ctx, l.opTimeout)
		defer cancel()
	}

	raw, err := allowScript.Run(opCtx, l.client, []string{key}, windowMs).Slice()
	if err != nil {
		return Result{}, fmt.Errorf("execute rate limit script for %q: %w", key, err)
	}
	if len(raw) != 2 {
		return Result{}, fmt.Errorf("unexpected rate limit script result length %d", len(raw))
	}

	count, ok1 := raw[0].(int64)
	ttlMs, ok2 := raw[1].(int64)
	if !ok1 || !ok2 {
		return Result{}, fmt.Errorf("unexpected rate limit script result types: %T, %T", raw[0], raw[1])
	}

	if ttlMs < 0 {
		ttlMs = windowMs
	}
	ttl := time.Duration(ttlMs) * time.Millisecond
	now := l.nowFn()
	resetAt := now.Add(ttl)

	allowed := count <= int64(limit)
	remaining := int(int64(limit) - count)
	if remaining < 0 {
		remaining = 0
	}

	var retryAfter time.Duration
	if !allowed {
		retryAfter = ttl
	}

	return Result{
		Allowed:    allowed,
		Limit:      limit,
		Remaining:  remaining,
		ResetAt:    resetAt,
		RetryAfter: retryAfter,
	}, nil
}

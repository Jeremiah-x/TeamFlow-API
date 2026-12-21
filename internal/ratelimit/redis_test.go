package ratelimit_test

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
	"github.com/redis/go-redis/v9"
)

func setupRateLimitRedis(t *testing.T) *redis.Client {
	t.Helper()

	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	ctx := context.Background()
	client, err := cache.NewRedisClient(ctx, addr, os.Getenv("REDIS_PASSWORD"), 12)
	if err != nil {
		t.Fatalf("connect test redis: %v", err)
	}
	if err := client.FlushDB(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("flush test redis db: %v", err)
	}
	t.Cleanup(func() {
		_ = client.FlushDB(context.Background()).Err()
		_ = client.Close()
	})
	return client
}

func TestRedisLimiter_AllowLimitsExpirationAndSharedCounters(t *testing.T) {
	redisClient := setupRateLimitRedis(t)
	ctx := context.Background()

	// Two independent limiter instances backed by the same Redis share counters seamlessly.
	limiterA, err := ratelimit.NewRedisLimiter(redisClient)
	if err != nil {
		t.Fatalf("NewRedisLimiter A: %v", err)
	}
	limiterB, err := ratelimit.NewRedisLimiter(redisClient)
	if err != nil {
		t.Fatalf("NewRedisLimiter B: %v", err)
	}

	key1 := ratelimit.UserKey("user-1")
	key2 := ratelimit.UserKey("user-2")
	window := 150 * time.Millisecond

	// Request 1 & 2 via instance A, request 3 via instance B (limit = 3).
	res1, err := limiterA.Allow(ctx, key1, 3, window)
	if err != nil || !res1.Allowed || res1.Remaining != 2 {
		t.Fatalf("req 1 unexpected: %+v err=%v", res1, err)
	}
	res2, err := limiterA.Allow(ctx, key1, 3, window)
	if err != nil || !res2.Allowed || res2.Remaining != 1 {
		t.Fatalf("req 2 unexpected: %+v err=%v", res2, err)
	}
	res3, err := limiterB.Allow(ctx, key1, 3, window)
	if err != nil || !res3.Allowed || res3.Remaining != 0 {
		t.Fatalf("req 3 unexpected: %+v err=%v", res3, err)
	}

	// Request 4 exceeds the shared distributed counter -> blocked with RetryAfter > 0.
	res4, err := limiterA.Allow(ctx, key1, 3, window)
	if err != nil || res4.Allowed || res4.Remaining != 0 || res4.RetryAfter <= 0 {
		t.Fatalf("req 4 expected rate limit exceeded, got %+v err=%v", res4, err)
	}

	// Separate user key remains unaffected.
	resOtherUser, err := limiterA.Allow(ctx, key2, 3, window)
	if err != nil || !resOtherUser.Allowed || resOtherUser.Remaining != 2 {
		t.Fatalf("user-2 should have independent limit, got %+v err=%v", resOtherUser, err)
	}

	// Counter expires after window elapses.
	time.Sleep(200 * time.Millisecond)
	resReset, err := limiterB.Allow(ctx, key1, 3, window)
	if err != nil || !resReset.Allowed || resReset.Remaining != 2 {
		t.Fatalf("expected counter reset after window, got %+v err=%v", resReset, err)
	}
}

func TestRedisLimiter_RedisUnavailableReturnsError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	deadClient := redis.NewClient(&redis.Options{
		Addr:        closedAddr,
		DialTimeout: 150 * time.Millisecond,
		ReadTimeout: 150 * time.Millisecond,
	})
	t.Cleanup(func() { _ = deadClient.Close() })

	limiter, err := ratelimit.NewRedisLimiter(deadClient)
	if err != nil {
		t.Fatalf("NewRedisLimiter: %v", err)
	}

	if _, err := limiter.Allow(context.Background(), ratelimit.AuthKey("1.2.3.4"), 5, time.Minute); err == nil {
		t.Fatal("expected error when Redis is unreachable")
	}
}

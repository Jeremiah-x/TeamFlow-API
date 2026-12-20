package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultConnectTimeout   = 5 * time.Second
	defaultOperationTimeout = 2 * time.Second
)

// NewRedisClient creates a configured go-redis client and verifies connectivity with Ping.
func NewRedisClient(ctx context.Context, addr, password string, db int) (*redis.Client, error) {
	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  defaultConnectTimeout,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})

	pingCtx, cancel := context.WithTimeout(ctx, defaultConnectTimeout)
	defer cancel()

	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis at %q (db %d): %w", addr, db, err)
	}

	return client, nil
}

// RedisCache implements Cache backed by go-redis with JSON serialization.
type RedisCache struct {
	client    *redis.Client
	opTimeout time.Duration
}

// NewRedisCache constructs a RedisCache around an initialized *redis.Client.
func NewRedisCache(client *redis.Client) *RedisCache {
	return &RedisCache{
		client:    client,
		opTimeout: defaultOperationTimeout,
	}
}

// Ping checks Redis connectivity for health checks.
func (r *RedisCache) Ping(ctx context.Context) error {
	if r == nil || r.client == nil {
		return errors.New("redis client is not initialized")
	}
	opCtx, cancel := r.withTimeout(ctx)
	defer cancel()
	return r.client.Ping(opCtx).Err()
}

// Get retrieves and JSON-decodes a cached value into dest, returning ErrCacheMiss on missing keys.
func (r *RedisCache) Get(ctx context.Context, key string, dest any) error {
	if r == nil || r.client == nil {
		return errors.New("redis client is not initialized")
	}
	if key == "" {
		return errors.New("cache key is required")
	}
	if dest == nil {
		return errors.New("cache destination is required")
	}

	opCtx, cancel := r.withTimeout(ctx)
	defer cancel()

	data, err := r.client.Get(opCtx, key).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return ErrCacheMiss
		}
		return fmt.Errorf("redis get %q: %w", key, err)
	}

	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("decode cached value for %q: %w", key, err)
	}

	return nil
}

// Set JSON-encodes value and stores it in Redis with the given TTL.
func (r *RedisCache) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if r == nil || r.client == nil {
		return errors.New("redis client is not initialized")
	}
	if key == "" {
		return errors.New("cache key is required")
	}
	if ttl <= 0 {
		return errors.New("cache ttl must be positive")
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode cache value for %q: %w", key, err)
	}

	opCtx, cancel := r.withTimeout(ctx)
	defer cancel()

	if err := r.client.Set(opCtx, key, payload, ttl).Err(); err != nil {
		return fmt.Errorf("redis set %q: %w", key, err)
	}

	return nil
}

// Delete removes one or more keys from Redis.
func (r *RedisCache) Delete(ctx context.Context, keys ...string) error {
	if r == nil || r.client == nil {
		return errors.New("redis client is not initialized")
	}

	filtered := make([]string, 0, len(keys))
	for _, k := range keys {
		if k != "" {
			filtered = append(filtered, k)
		}
	}
	if len(filtered) == 0 {
		return nil
	}

	opCtx, cancel := r.withTimeout(ctx)
	defer cancel()

	if err := r.client.Del(opCtx, filtered...).Err(); err != nil {
		return fmt.Errorf("redis del: %w", err)
	}

	return nil
}

func (r *RedisCache) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, r.opTimeout)
}

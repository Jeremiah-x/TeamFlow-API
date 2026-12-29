package cache

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultConnectTimeout   = 5 * time.Second
	defaultOperationTimeout = 2 * time.Second
)

// RedisConfig captures Redis URL, address, authentication, DB index, and TLS options shared across cache, rate limiting, and Asynq.
type RedisConfig struct {
	URL           string
	Addr          string
	Username      string
	Password      string
	DB            int
	TLSEnabled    bool
	TLSServerName string
	TLSConfig     *tls.Config
}

// BuildRedisOptions builds uniform *redis.Options from either a Redis URL (including rediss://) or host/DB/TLS settings.
func BuildRedisOptions(cfg RedisConfig) (*redis.Options, error) {
	var opts *redis.Options

	if rawURL := strings.TrimSpace(cfg.URL); rawURL != "" {
		parsed, err := redis.ParseURL(rawURL)
		if err != nil {
			return nil, fmt.Errorf("parse redis URL: %w", err)
		}
		opts = parsed
	} else {
		addr := strings.TrimSpace(cfg.Addr)
		if addr == "" {
			return nil, errors.New("redis address or URL is required")
		}
		opts = &redis.Options{
			Addr:     addr,
			Username: strings.TrimSpace(cfg.Username),
			Password: cfg.Password,
			DB:       cfg.DB,
		}
	}

	if cfg.TLSConfig != nil {
		tlsCopy := cfg.TLSConfig.Clone()
		if tlsCopy.MinVersion < tls.VersionTLS12 {
			tlsCopy.MinVersion = tls.VersionTLS12
		}
		opts.TLSConfig = tlsCopy
	} else if cfg.TLSEnabled {
		if opts.TLSConfig == nil {
			opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		} else if opts.TLSConfig.MinVersion < tls.VersionTLS12 {
			opts.TLSConfig.MinVersion = tls.VersionTLS12
		}
		if serverName := strings.TrimSpace(cfg.TLSServerName); serverName != "" {
			opts.TLSConfig.ServerName = serverName
		}
	} else if opts.TLSConfig != nil {
		if opts.TLSConfig.MinVersion < tls.VersionTLS12 {
			opts.TLSConfig.MinVersion = tls.VersionTLS12
		}
		if serverName := strings.TrimSpace(cfg.TLSServerName); serverName != "" {
			opts.TLSConfig.ServerName = serverName
		}
	}

	if opts.DialTimeout <= 0 {
		opts.DialTimeout = defaultConnectTimeout
	}
	if opts.ReadTimeout <= 0 {
		opts.ReadTimeout = 3 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 3 * time.Second
	}

	return opts, nil
}

// NewRedisClient creates a configured go-redis client and verifies connectivity with Ping.
func NewRedisClient(ctx context.Context, addr, password string, db int) (*redis.Client, error) {
	return NewRedisClientWithConfig(ctx, RedisConfig{
		Addr:     addr,
		Password: password,
		DB:       db,
	})
}

// NewRedisClientWithConfig builds a go-redis client supporting TLS and Redis URLs (redis:// and rediss://), and verifies connectivity with Ping.
func NewRedisClientWithConfig(ctx context.Context, cfg RedisConfig) (*redis.Client, error) {
	opts, err := BuildRedisOptions(cfg)
	if err != nil {
		return nil, err
	}

	client := redis.NewClient(opts)

	pingCtx, cancel := context.WithTimeout(ctx, opts.DialTimeout)
	defer cancel()

	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis at %q (db %d, tls=%v): %w", opts.Addr, opts.DB, opts.TLSConfig != nil, err)
	}

	return client, nil
}

// CacheMetrics records cache operation outcomes (hit, miss, ok, error).
type CacheMetrics interface {
	ObserveCacheOperation(operation, result string)
}

// RedisCache implements Cache backed by go-redis with JSON serialization.
type RedisCache struct {
	client    *redis.Client
	opTimeout time.Duration
	metrics   CacheMetrics
}

// NewRedisCache constructs a RedisCache around an initialized *redis.Client.
func NewRedisCache(client *redis.Client) *RedisCache {
	return &RedisCache{
		client:    client,
		opTimeout: defaultOperationTimeout,
	}
}

// WithMetrics attaches an optional CacheMetrics recorder to RedisCache.
func (r *RedisCache) WithMetrics(metrics CacheMetrics) *RedisCache {
	if r != nil {
		r.metrics = metrics
	}
	return r
}

func (r *RedisCache) recordMetric(operation, result string) {
	if r != nil && r.metrics != nil {
		r.metrics.ObserveCacheOperation(operation, result)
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
			r.recordMetric("get", "miss")
			return ErrCacheMiss
		}
		r.recordMetric("get", "error")
		return fmt.Errorf("redis get %q: %w", key, err)
	}

	if err := json.Unmarshal(data, dest); err != nil {
		r.recordMetric("get", "error")
		return fmt.Errorf("decode cached value for %q: %w", key, err)
	}

	r.recordMetric("get", "hit")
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
		r.recordMetric("set", "error")
		return fmt.Errorf("redis set %q: %w", key, err)
	}

	r.recordMetric("set", "ok")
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
		r.recordMetric("delete", "error")
		return fmt.Errorf("redis del: %w", err)
	}

	r.recordMetric("delete", "ok")
	return nil
}

func (r *RedisCache) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, r.opTimeout)
}

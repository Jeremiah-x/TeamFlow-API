package cache_test

import (
	"context"
	"errors"
	"math"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/redis/go-redis/v9"
)

func setupTestRedis(t *testing.T) (*redis.Client, *cache.RedisCache) {
	t.Helper()

	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	ctx := context.Background()
	client, err := cache.NewRedisClient(ctx, addr, os.Getenv("REDIS_PASSWORD"), 15)
	if err != nil {
		t.Fatalf("failed to connect to test redis at %s: %v", addr, err)
	}

	if err := client.FlushDB(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("failed to flush test redis db: %v", err)
	}

	t.Cleanup(func() {
		_ = client.FlushDB(context.Background()).Err()
		_ = client.Close()
	})

	return client, cache.NewRedisCache(client)
}

func TestRedisCache_SetGetAndMiss(t *testing.T) {
	_, c := setupTestRedis(t)
	ctx := context.Background()

	var missing repository.Organization
	if err := c.Get(ctx, "org:missing:details", &missing); !errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected ErrCacheMiss, got %v", err)
	}

	var orgID pgtype.UUID
	_ = orgID.Scan("11111111-1111-1111-1111-111111111111")
	now := time.Now().UTC().Truncate(time.Millisecond)

	org := repository.Organization{
		ID:        orgID,
		Name:      "Acme Corp",
		Slug:      "acme-corp",
		CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		UpdatedAt: pgtype.Timestamptz{Time: now, Valid: true},
	}

	key := cache.OrgDetailsKey(orgID.String())
	if err := c.Set(ctx, key, org, time.Minute); err != nil {
		t.Fatalf("unexpected Set error: %v", err)
	}

	var got repository.Organization
	if err := c.Get(ctx, key, &got); err != nil {
		t.Fatalf("unexpected Get error: %v", err)
	}

	if got.ID != org.ID || got.Name != org.Name || got.Slug != org.Slug {
		t.Fatalf("unexpected cached org: got %+v, want %+v", got, org)
	}
	if !got.CreatedAt.Valid || !got.CreatedAt.Time.Equal(now) {
		t.Fatalf("expected CreatedAt %v, got %+v", now, got.CreatedAt)
	}
}

func TestRedisCache_TTLExpiration(t *testing.T) {
	_, c := setupTestRedis(t)
	ctx := context.Background()

	key := cache.MemberRoleKey("org-1", "user-1")
	if err := c.Set(ctx, key, "admin", 80*time.Millisecond); err != nil {
		t.Fatalf("unexpected Set error: %v", err)
	}

	var role string
	if err := c.Get(ctx, key, &role); err != nil {
		t.Fatalf("expected immediate cache hit, got %v", err)
	}
	if role != "admin" {
		t.Fatalf("expected role admin, got %q", role)
	}

	time.Sleep(150 * time.Millisecond)

	if err := c.Get(ctx, key, &role); !errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected ErrCacheMiss after TTL expiration, got %v", err)
	}
}

func TestRedisCache_DeleteAndTenantKeyIsolation(t *testing.T) {
	_, c := setupTestRedis(t)
	ctx := context.Background()

	k1 := cache.ProjectDetailsKey("org-a", "proj-1")
	k2 := cache.ProjectDetailsKey("org-b", "proj-1")
	if k1 == k2 {
		t.Fatalf("expected tenant-isolated keys, both equal %q", k1)
	}

	if err := c.Set(ctx, k1, map[string]string{"name": "Org A Project"}, time.Minute); err != nil {
		t.Fatalf("set k1: %v", err)
	}
	if err := c.Set(ctx, k2, map[string]string{"name": "Org B Project"}, time.Minute); err != nil {
		t.Fatalf("set k2: %v", err)
	}

	if err := c.Delete(ctx, k1, ""); err != nil {
		t.Fatalf("delete k1: %v", err)
	}

	var out map[string]string
	if err := c.Get(ctx, k1, &out); !errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected k1 miss after delete, got %v", err)
	}
	if err := c.Get(ctx, k2, &out); err != nil || out["name"] != "Org B Project" {
		t.Fatalf("expected k2 intact, got err=%v out=%v", err, out)
	}
}

func TestRedisCache_SerializationFailures(t *testing.T) {
	client, c := setupTestRedis(t)
	ctx := context.Background()

	// Encode error (float64 NaN cannot be JSON-marshaled)
	if err := c.Set(ctx, "bad-encode", math.NaN(), time.Minute); err == nil {
		t.Fatal("expected JSON marshal error for NaN value")
	}

	// Decode error (corrupted JSON stored in Redis)
	if err := client.Set(ctx, "bad-decode", "{not-valid-json", time.Minute).Err(); err != nil {
		t.Fatalf("seed corrupt key: %v", err)
	}

	var target repository.Project
	err := c.Get(ctx, "bad-decode", &target)
	if err == nil || errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected decode error distinct from ErrCacheMiss, got %v", err)
	}
}

func TestRedisCache_RedisUnavailable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	ctx := context.Background()
	if _, err := cache.NewRedisClient(ctx, closedAddr, "", 0); err == nil {
		t.Fatal("expected NewRedisClient to fail when Redis is unavailable")
	}

	deadClient := redis.NewClient(&redis.Options{
		Addr:        closedAddr,
		DialTimeout: 200 * time.Millisecond,
		ReadTimeout: 200 * time.Millisecond,
	})
	t.Cleanup(func() { _ = deadClient.Close() })

	deadCache := cache.NewRedisCache(deadClient)
	var out string
	err = deadCache.Get(ctx, "org:1:details", &out)
	if err == nil || errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected transport error distinct from ErrCacheMiss, got %v", err)
	}
}

package config

import (
	"testing"
	"time"
)

func TestLoad_DefaultValues(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "")
	t.Setenv("CACHE_ORG_TTL", "")
	t.Setenv("CACHE_PROJECT_TTL", "")
	t.Setenv("CACHE_ROLE_TTL", "")
	t.Setenv("WORKER_CONCURRENCY", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("EMAIL_FROM", "")
	t.Setenv("APP_BASE_URL", "")
	t.Setenv("INTERNAL_ADMIN_TOKEN", "")
	t.Setenv("RATE_LIMIT_AUTH_PER_MIN", "")
	t.Setenv("RATE_LIMIT_USER_PER_MIN", "")
	t.Setenv("RATE_LIMIT_INVITATION_PER_HOUR", "")
	t.Setenv("RATE_LIMIT_PASSWORD_RESET_PER_HOUR", "")
	t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected no error: %v", err)
	}

	if cfg.Port != "8080" {
		t.Fatalf("expected port 8080 got %q", cfg.Port)
	}
	if cfg.AppEnv != "development" {
		t.Fatalf("expected app environment development got %q", cfg.AppEnv)
	}
	if cfg.RedisAddr != "localhost:6379" {
		t.Fatalf("expected redis addr localhost:6379 got %q", cfg.RedisAddr)
	}
	if cfg.RedisDB != 0 {
		t.Fatalf("expected redis db 0 got %d", cfg.RedisDB)
	}
	if cfg.CacheOrgTTL != 5*time.Minute {
		t.Fatalf("expected CacheOrgTTL 5m got %v", cfg.CacheOrgTTL)
	}
	if cfg.CacheProjectTTL != 2*time.Minute {
		t.Fatalf("expected CacheProjectTTL 2m got %v", cfg.CacheProjectTTL)
	}
	if cfg.CacheRoleTTL != 1*time.Minute {
		t.Fatalf("expected CacheRoleTTL 1m got %v", cfg.CacheRoleTTL)
	}
	if cfg.WorkerConcurrency != 10 {
		t.Fatalf("expected WorkerConcurrency 10 got %d", cfg.WorkerConcurrency)
	}
	if cfg.EmailFrom != "onboarding@resend.dev" {
		t.Fatalf("expected default EmailFrom onboarding@resend.dev got %q", cfg.EmailFrom)
	}
	if cfg.AppBaseURL != "http://localhost:3000" {
		t.Fatalf("expected default AppBaseURL http://localhost:3000 got %q", cfg.AppBaseURL)
	}
	if cfg.RateLimitAuthPerMin != 5 || cfg.RateLimitUserPerMin != 120 || cfg.RateLimitInvitePerHour != 10 || cfg.RateLimitPassResetPerHour != 5 || len(cfg.RateLimitTrustedProxies) != 0 {
		t.Fatalf("unexpected default rate limit config: %+v", cfg)
	}
}

func TestLoad_CustomValues(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("JWT_SECRET", "super-secret-prod-key")
	t.Setenv("REDIS_ADDR", "redis.internal:6380")
	t.Setenv("REDIS_PASSWORD", "secret-redis-pass")
	t.Setenv("REDIS_DB", "2")
	t.Setenv("CACHE_ORG_TTL", "10m")
	t.Setenv("CACHE_PROJECT_TTL", "3m")
	t.Setenv("CACHE_ROLE_TTL", "30s")
	t.Setenv("WORKER_CONCURRENCY", "20")
	t.Setenv("RESEND_API_KEY", "re_test_123")
	t.Setenv("EMAIL_FROM", "TeamFlow <noreply@teamflow.dev>")
	t.Setenv("APP_BASE_URL", "https://app.teamflow.dev/")
	t.Setenv("INTERNAL_ADMIN_TOKEN", "ops-admin-secret")
	t.Setenv("RATE_LIMIT_AUTH_PER_MIN", "15")
	t.Setenv("RATE_LIMIT_USER_PER_MIN", "240")
	t.Setenv("RATE_LIMIT_INVITATION_PER_HOUR", "25")
	t.Setenv("RATE_LIMIT_PASSWORD_RESET_PER_HOUR", "8")
	t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "10.0.0.0/8, 127.0.0.1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("error loading Configuration: %v", err)
	}

	if cfg.Port != "9000" {
		t.Fatalf("expected port 9000, got %q", cfg.Port)
	}
	if cfg.AppEnv != "production" {
		t.Fatalf("expected app environment production, got %q", cfg.AppEnv)
	}
	if cfg.JWTSecret != "super-secret-prod-key" {
		t.Fatalf("expected jwt secret to be loaded, got %q", cfg.JWTSecret)
	}
	if cfg.RedisAddr != "redis.internal:6380" {
		t.Fatalf("expected redis addr redis.internal:6380, got %q", cfg.RedisAddr)
	}
	if cfg.RedisPassword != "secret-redis-pass" {
		t.Fatalf("expected redis password to be loaded")
	}
	if cfg.RedisDB != 2 {
		t.Fatalf("expected redis db 2, got %d", cfg.RedisDB)
	}
	if cfg.CacheOrgTTL != 10*time.Minute || cfg.CacheProjectTTL != 3*time.Minute || cfg.CacheRoleTTL != 30*time.Second {
		t.Fatalf("unexpected cache TTLs: %+v", cfg)
	}
	if cfg.WorkerConcurrency != 20 {
		t.Fatalf("expected WorkerConcurrency 20 got %d", cfg.WorkerConcurrency)
	}
	if cfg.ResendAPIKey != "re_test_123" || cfg.EmailFrom != "TeamFlow <noreply@teamflow.dev>" || cfg.AppBaseURL != "https://app.teamflow.dev" || cfg.InternalAdminToken != "ops-admin-secret" {
		t.Fatalf("unexpected email/admin settings: %+v", cfg)
	}
	if cfg.RateLimitAuthPerMin != 15 || cfg.RateLimitUserPerMin != 240 || cfg.RateLimitInvitePerHour != 25 || cfg.RateLimitPassResetPerHour != 8 || len(cfg.RateLimitTrustedProxies) != 2 {
		t.Fatalf("unexpected custom rate limit config: %+v", cfg)
	}
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected an error when database url is missing")
	}
}

func TestLoad_ProductionRequiresJWTSecret(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("JWT_SECRET", "")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error when JWT_SECRET is missing in production")
	}
}

func TestLoad_InvalidRedisAndCacheSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")

	t.Run("invalid redis db", func(t *testing.T) {
		t.Setenv("REDIS_DB", "-1")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for negative REDIS_DB")
		}
	})

	t.Run("non-numeric redis db", func(t *testing.T) {
		t.Setenv("REDIS_DB", "abc")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-numeric REDIS_DB")
		}
	})

	t.Run("invalid cache ttl", func(t *testing.T) {
		t.Setenv("REDIS_DB", "0")
		t.Setenv("CACHE_ORG_TTL", "0s")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-positive CACHE_ORG_TTL")
		}
	})

	t.Run("invalid worker concurrency", func(t *testing.T) {
		t.Setenv("CACHE_ORG_TTL", "")
		t.Setenv("WORKER_CONCURRENCY", "0")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-positive WORKER_CONCURRENCY")
		}
	})

	t.Run("invalid rate limit and trusted proxy", func(t *testing.T) {
		t.Setenv("WORKER_CONCURRENCY", "")
		t.Setenv("RATE_LIMIT_AUTH_PER_MIN", "0")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-positive RATE_LIMIT_AUTH_PER_MIN")
		}
		t.Setenv("RATE_LIMIT_AUTH_PER_MIN", "5")
		t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "not-an-ip")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid RATE_LIMIT_TRUSTED_PROXIES")
		}
	})
}

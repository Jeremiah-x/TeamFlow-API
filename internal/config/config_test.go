package config

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad_DefaultValues(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_USERNAME", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "")
	t.Setenv("REDIS_TLS_ENABLED", "")
	t.Setenv("REDIS_TLS_SERVER_NAME", "")
	t.Setenv("CACHE_ORG_TTL", "")
	t.Setenv("CACHE_PROJECT_TTL", "")
	t.Setenv("CACHE_ROLE_TTL", "")
	t.Setenv("WORKER_CONCURRENCY", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("EMAIL_FROM", "")
	t.Setenv("APP_BASE_URL", "")
	t.Setenv("INTERNAL_ADMIN_TOKEN", "")
	t.Setenv("CORS_ALLOWED_ORIGINS", "")
	t.Setenv("CORS_ALLOW_CREDENTIALS", "")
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
	if cfg.RedisDB != 0 || cfg.RedisTLSEnabled {
		t.Fatalf("expected redis db 0 and TLS disabled, got db=%d tls=%v", cfg.RedisDB, cfg.RedisTLSEnabled)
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
	if len(cfg.CORSAllowedOrigins) != 0 || cfg.CORSAllowCredentials {
		t.Fatalf("unexpected default CORS config: origins=%v creds=%v", cfg.CORSAllowedOrigins, cfg.CORSAllowCredentials)
	}
}

func TestLoad_CustomValues(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("REDIS_URL", "")
	t.Setenv("REDIS_ADDR", "redis.internal:6380")
	t.Setenv("REDIS_USERNAME", "default")
	t.Setenv("REDIS_PASSWORD", "secret-redis-pass")
	t.Setenv("REDIS_DB", "2")
	t.Setenv("REDIS_TLS_ENABLED", "true")
	t.Setenv("CACHE_ORG_TTL", "10m")
	t.Setenv("CACHE_PROJECT_TTL", "3m")
	t.Setenv("CACHE_ROLE_TTL", "30s")
	t.Setenv("WORKER_CONCURRENCY", "20")
	t.Setenv("RESEND_API_KEY", "re_test_123")
	t.Setenv("EMAIL_FROM", "TeamFlow <noreply@teamflow.dev>")
	t.Setenv("APP_BASE_URL", "https://app.teamflow.dev/")
	t.Setenv("INTERNAL_ADMIN_TOKEN", "ops-admin-secret")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.teamflow.dev/, HTTPS://ADMIN.teamflow.dev")
	t.Setenv("CORS_ALLOW_CREDENTIALS", "false")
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
	if !cfg.IsProduction() {
		t.Fatalf("expected IsProduction() true, got %q", cfg.AppEnv)
	}
	if cfg.JWTSecret != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("expected jwt secret to be loaded, got %q", cfg.JWTSecret)
	}
	if cfg.RedisAddr != "redis.internal:6380" || cfg.RedisUsername != "default" || !cfg.RedisTLSEnabled {
		t.Fatalf("unexpected redis config: %+v", cfg)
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
	if len(cfg.CORSAllowedOrigins) != 2 || cfg.CORSAllowedOrigins[0] != "https://app.teamflow.dev" || cfg.CORSAllowedOrigins[1] != "https://admin.teamflow.dev" {
		t.Fatalf("unexpected CORS origins: %+v", cfg.CORSAllowedOrigins)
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

func TestLoad_ProductionValidationByRole(t *testing.T) {
	setValidProdBase := func(t *testing.T) {
		t.Helper()
		t.Setenv("APP_ENV", "production")
		t.Setenv("DATABASE_URL", "postgres://test:test@postgres.internal:5432/teamflow?sslmode=require")
		t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
		t.Setenv("RESEND_API_KEY", "re_live_123")
		t.Setenv("APP_BASE_URL", "https://app.teamflow.dev")
	}

	t.Run("API rejects missing, fallback, or weak JWT_SECRET", func(t *testing.T) {
		setValidProdBase(t)
		t.Setenv("JWT_SECRET", "")
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected error when JWT_SECRET is missing in production")
		}

		t.Setenv("JWT_SECRET", defaultJWTSecretFallback)
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected error when JWT_SECRET uses dev fallback in production")
		}

		t.Setenv("JWT_SECRET", "too-short-secret")
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected error when JWT_SECRET is shorter than 32 characters in production")
		}
	})

	t.Run("API does not require RESEND_API_KEY in production", func(t *testing.T) {
		setValidProdBase(t)
		t.Setenv("RESEND_API_KEY", "")
		if _, err := LoadForAPI(); err != nil {
			t.Fatalf("expected LoadForAPI to succeed without RESEND_API_KEY, got %v", err)
		}
	})

	t.Run("Worker does not require JWT_SECRET but requires RESEND_API_KEY", func(t *testing.T) {
		setValidProdBase(t)
		t.Setenv("JWT_SECRET", "")
		if _, err := LoadForWorker(); err != nil {
			t.Fatalf("expected LoadForWorker to succeed without JWT_SECRET, got %v", err)
		}

		t.Setenv("RESEND_API_KEY", "")
		if _, err := LoadForWorker(); err == nil {
			t.Fatal("expected LoadForWorker to require RESEND_API_KEY in production")
		}
	})

	t.Run("Production requires valid HTTPS non-local APP_BASE_URL", func(t *testing.T) {
		setValidProdBase(t)
		t.Setenv("APP_BASE_URL", "")
		if _, err := Load(); err == nil {
			t.Fatal("expected error when APP_BASE_URL is empty in production")
		}

		t.Setenv("APP_BASE_URL", "http://app.teamflow.dev")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-https APP_BASE_URL in production")
		}

		t.Setenv("APP_BASE_URL", "https://localhost:3000")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for localhost APP_BASE_URL in production")
		}
	})

	t.Run("Production skips loading or logging missing .env file", func(t *testing.T) {
		setValidProdBase(t)
		tmpDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmpDir, ".env"), []byte("JWT_SECRET=from-dotenv\nPORT=9999\n"), 0o600); err != nil {
			t.Fatalf("write temp .env: %v", err)
		}
		origWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("getwd: %v", err)
		}
		if err := os.Chdir(tmpDir); err != nil {
			t.Fatalf("chdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chdir(origWD) })

		var logBuf bytes.Buffer
		origOut := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(origOut) })

		t.Setenv("PORT", "")
		cfg, err := LoadForAPI()
		if err != nil {
			t.Fatalf("LoadForAPI failed: %v", err)
		}
		if cfg.Port != "8080" {
			t.Fatalf("expected .env to be ignored in production, got PORT=%q", cfg.Port)
		}
		if strings.Contains(logBuf.String(), ".env") {
			t.Fatalf("expected no .env log output in production, got %q", logBuf.String())
		}
	})
}

func TestLoad_RedisURLAndCORSSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("APP_ENV", "development")

	t.Run("rediss URL configures address, credentials, DB, and TLS", func(t *testing.T) {
		t.Setenv("REDIS_URL", "rediss://default:topsecret@managed.redis.cloud:6380/4")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.RedisAddr != "managed.redis.cloud:6380" || cfg.RedisUsername != "default" || cfg.RedisPassword != "topsecret" || cfg.RedisDB != 4 || !cfg.RedisTLSEnabled {
			t.Fatalf("unexpected parsed REDIS_URL config: %+v", cfg)
		}
	})

	t.Run("invalid REDIS_URL fails", func(t *testing.T) {
		t.Setenv("REDIS_URL", "http://not-redis:6379")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid REDIS_URL scheme")
		}
	})

	t.Run("CORS rejects wildcard with credentials and invalid origin URLs", func(t *testing.T) {
		t.Setenv("REDIS_URL", "")
		t.Setenv("CORS_ALLOWED_ORIGINS", "*")
		t.Setenv("CORS_ALLOW_CREDENTIALS", "true")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for wildcard origin with credentials")
		}

		t.Setenv("CORS_ALLOW_CREDENTIALS", "false")
		t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.teamflow.dev/subpath")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for origin containing path")
		}
	})
}

func TestLoad_InvalidRedisAndCacheSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("REDIS_URL", "")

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

func TestValidateAppBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		isProd  bool
		wantErr bool
	}{
		{
			name:   "valid production HTTPS URL",
			raw:    "https://app.teamflow.dev",
			isProd: true,
		},
		{
			name:    "production rejects HTTP",
			raw:     "http://app.teamflow.dev",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "production rejects IPv4 loopback",
			raw:     "https://127.0.0.2",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "production rejects IPv6 loopback",
			raw:     "https://[::1]",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "production rejects localhost subdomains",
			raw:     "https://app.localhost",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "production rejects local domains",
			raw:     "https://app.local",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "rejects URL credentials",
			raw:     "https://user:password@app.teamflow.dev",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "rejects query parameters",
			raw:     "https://app.teamflow.dev?redirect=other",
			isProd:  true,
			wantErr: true,
		},
		{
			name:    "rejects fragments",
			raw:     "https://app.teamflow.dev#section",
			isProd:  true,
			wantErr: true,
		},
		{
			name: "development allows HTTP",
			raw:  "http://localhost:3000",
		},
		{
			name:   "allows production URL with path",
			raw:    "https://app.teamflow.dev/dashboard",
			isProd: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAppBaseURL(tt.raw, tt.isProd)

			if tt.wantErr && err == nil {
				t.Fatal("expected validation error, got nil")
			}

			if !tt.wantErr && err != nil {
				t.Fatalf("expected no validation error, got %v", err)
			}
		})
	}
}

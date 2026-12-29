package config

import (
	"log/slog"
	"testing"
	"time"
)

func setBaseConfigEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("DB_MAX_CONNS", "")
	t.Setenv("DB_MIN_CONNS", "")
	t.Setenv("DB_REQUIRE_SSL", "")
	t.Setenv("HTTP_SHUTDOWN_TIMEOUT", "")
	t.Setenv("WORKER_SHUTDOWN_TIMEOUT", "")
	t.Setenv("RETENTION_ENABLED", "")
	t.Setenv("RETENTION_INTERVAL", "")
	t.Setenv("RETENTION_OUTBOX_TTL", "")
	t.Setenv("RETENTION_TOKEN_TTL", "")
	t.Setenv("RETENTION_REMINDER_TTL", "")
}

func TestLoad_PhaseCOperationalDefaultsAndOverrides(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		setBaseConfigEnv(t)

		cfg, err := LoadForAPI()
		if err != nil {
			t.Fatalf("LoadForAPI failed: %v", err)
		}
		if cfg.LogLevel != slog.LevelInfo {
			t.Fatalf("expected default LogLevel INFO, got %v", cfg.LogLevel)
		}
		if cfg.DBMaxConns != 10 || cfg.DBMinConns != 2 {
			t.Fatalf("unexpected default DB pool config: max=%d min=%d", cfg.DBMaxConns, cfg.DBMinConns)
		}
		if cfg.HTTPShutdownTimeout != 20*time.Second || cfg.WorkerShutdownTimeout != 30*time.Second {
			t.Fatalf("unexpected shutdown timeouts: http=%v worker=%v", cfg.HTTPShutdownTimeout, cfg.WorkerShutdownTimeout)
		}
		if !cfg.RetentionEnabled || cfg.RetentionInterval != time.Hour {
			t.Fatalf("unexpected retention defaults: enabled=%v interval=%v", cfg.RetentionEnabled, cfg.RetentionInterval)
		}
	})

	t.Run("custom values", func(t *testing.T) {
		setBaseConfigEnv(t)
		t.Setenv("LOG_LEVEL", "warn")
		t.Setenv("DB_MAX_CONNS", "25")
		t.Setenv("DB_MIN_CONNS", "5")
		t.Setenv("DB_REQUIRE_SSL", "true")
		t.Setenv("DATABASE_URL", "postgres://test:test@db.example.com:5432/test?sslmode=require")
		t.Setenv("HTTP_SHUTDOWN_TIMEOUT", "25s")
		t.Setenv("WORKER_SHUTDOWN_TIMEOUT", "40s")
		t.Setenv("RETENTION_ENABLED", "false")
		t.Setenv("RETENTION_INTERVAL", "30m")
		t.Setenv("RETENTION_OUTBOX_TTL", "48h")
		t.Setenv("RETENTION_TOKEN_TTL", "24h")
		t.Setenv("RETENTION_REMINDER_TTL", "72h")

		cfg, err := LoadForAPI()
		if err != nil {
			t.Fatalf("LoadForAPI failed: %v", err)
		}
		if cfg.LogLevel != slog.LevelWarn {
			t.Fatalf("expected WARN log level, got %v", cfg.LogLevel)
		}
		if cfg.DBMaxConns != 25 || cfg.DBMinConns != 5 || !cfg.DBRequireSSL {
			t.Fatalf("unexpected DB settings: max=%d min=%d ssl=%v", cfg.DBMaxConns, cfg.DBMinConns, cfg.DBRequireSSL)
		}
		if cfg.HTTPShutdownTimeout != 25*time.Second || cfg.WorkerShutdownTimeout != 40*time.Second {
			t.Fatalf("unexpected custom shutdown timeouts: http=%v worker=%v", cfg.HTTPShutdownTimeout, cfg.WorkerShutdownTimeout)
		}
		if cfg.RetentionEnabled || cfg.RetentionInterval != 30*time.Minute ||
			cfg.RetentionOutboxTTL != 48*time.Hour || cfg.RetentionTokenTTL != 24*time.Hour || cfg.RetentionReminderTTL != 72*time.Hour {
			t.Fatalf("unexpected retention config: %+v", cfg)
		}
	})

	t.Run("validation failures", func(t *testing.T) {
		setBaseConfigEnv(t)
		t.Setenv("LOG_LEVEL", "trace")
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected invalid LOG_LEVEL to fail")
		}

		setBaseConfigEnv(t)
		t.Setenv("DB_MAX_CONNS", "4")
		t.Setenv("DB_MIN_CONNS", "8")
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected DB_MIN_CONNS > DB_MAX_CONNS to fail")
		}

		setBaseConfigEnv(t)
		t.Setenv("DB_REQUIRE_SSL", "true")
		if _, err := LoadForAPI(); err == nil {
			t.Fatal("expected DB_REQUIRE_SSL=true with sslmode=disable to fail")
		}
	})
}

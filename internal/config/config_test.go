package config

import "testing"

func TestLoad_DefaultValues(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")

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

}

func TestLoad_CustomValues(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("JWT_SECRET", "super-secret-prod-key")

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

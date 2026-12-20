package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPort              = "8080"
	defaultAppEnv            = "development"
	defaultRedisAddr         = "localhost:6379"
	defaultRedisDB           = 0
	defaultCacheOrgTTL       = 5 * time.Minute
	defaultCacheProjectTTL   = 2 * time.Minute
	defaultCacheRoleTTL      = 1 * time.Minute
	defaultWorkerConcurrency = 10
	defaultEmailFrom         = "onboarding@resend.dev"
	defaultAppBaseURL        = "http://localhost:3000"
)

type Config struct {
	AppEnv            string
	Port              string
	DatabaseURL       string
	JWTSecret         string
	RedisAddr         string
	RedisPassword     string
	RedisDB           int
	CacheOrgTTL       time.Duration
	CacheProjectTTL   time.Duration
	CacheRoleTTL      time.Duration
	WorkerConcurrency  int
	ResendAPIKey       string
	EmailFrom          string
	AppBaseURL         string
	InternalAdminToken string
}

func Load() (Config, error) {
	port := strings.TrimSpace(os.Getenv("PORT"))
	appEnv := strings.TrimSpace(os.Getenv("APP_ENV"))
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	jwtSecret := os.Getenv("JWT_SECRET")

	if port == "" {
		port = defaultPort
	}

	if appEnv == "" {
		appEnv = defaultAppEnv
	}
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}

	if jwtSecret == "" {
		if appEnv == "production" {
			return Config{}, errors.New("JWT_SECRET is required in production")
		}
		jwtSecret = "dev-jwt-secret-change-in-production"
	}

	redisAddr := strings.TrimSpace(os.Getenv("REDIS_ADDR"))
	if redisAddr == "" {
		redisAddr = defaultRedisAddr
	}
	redisPassword := os.Getenv("REDIS_PASSWORD")

	redisDB := defaultRedisDB
	if rawDB := strings.TrimSpace(os.Getenv("REDIS_DB")); rawDB != "" {
		parsedDB, err := strconv.Atoi(rawDB)
		if err != nil || parsedDB < 0 {
			return Config{}, fmt.Errorf("invalid REDIS_DB %q: must be a non-negative integer", rawDB)
		}
		redisDB = parsedDB
	}

	cacheOrgTTL, err := parsePositiveDurationEnv("CACHE_ORG_TTL", defaultCacheOrgTTL)
	if err != nil {
		return Config{}, err
	}
	cacheProjectTTL, err := parsePositiveDurationEnv("CACHE_PROJECT_TTL", defaultCacheProjectTTL)
	if err != nil {
		return Config{}, err
	}
	cacheRoleTTL, err := parsePositiveDurationEnv("CACHE_ROLE_TTL", defaultCacheRoleTTL)
	if err != nil {
		return Config{}, err
	}

	workerConcurrency := defaultWorkerConcurrency
	if rawConc := strings.TrimSpace(os.Getenv("WORKER_CONCURRENCY")); rawConc != "" {
		parsedConc, err := strconv.Atoi(rawConc)
		if err != nil || parsedConc < 1 {
			return Config{}, fmt.Errorf("invalid WORKER_CONCURRENCY %q: must be a positive integer", rawConc)
		}
		workerConcurrency = parsedConc
	}

	resendAPIKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	emailFrom := strings.TrimSpace(os.Getenv("EMAIL_FROM"))
	if emailFrom == "" {
		emailFrom = defaultEmailFrom
	}
	appBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")
	if appBaseURL == "" {
		appBaseURL = defaultAppBaseURL
	}
	internalAdminToken := strings.TrimSpace(os.Getenv("INTERNAL_ADMIN_TOKEN"))

	return Config{
		Port:               port,
		AppEnv:             appEnv,
		DatabaseURL:        databaseURL,
		JWTSecret:          jwtSecret,
		RedisAddr:          redisAddr,
		RedisPassword:      redisPassword,
		RedisDB:            redisDB,
		CacheOrgTTL:        cacheOrgTTL,
		CacheProjectTTL:    cacheProjectTTL,
		CacheRoleTTL:       cacheRoleTTL,
		WorkerConcurrency:  workerConcurrency,
		ResendAPIKey:       resendAPIKey,
		EmailFrom:          emailFrom,
		AppBaseURL:         appBaseURL,
		InternalAdminToken: internalAdminToken,
	}, nil
}

func parsePositiveDurationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive duration", key, raw)
	}
	return d, nil
}

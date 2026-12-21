package config

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	defaultPort                    = "8080"
	defaultAppEnv                  = "development"
	defaultRedisAddr               = "localhost:6379"
	defaultRedisDB                 = 0
	defaultCacheOrgTTL             = 5 * time.Minute
	defaultCacheProjectTTL         = 2 * time.Minute
	defaultCacheRoleTTL            = 1 * time.Minute
	defaultWorkerConcurrency       = 10
	defaultEmailFrom               = "onboarding@resend.dev"
	defaultAppBaseURL              = "http://localhost:3000"
	defaultRateLimitAuthPerMin     = 5
	defaultRateLimitUserPerMin     = 120
	defaultRateLimitInvitePerHr    = 10
	defaultRateLimitPassResetPerHr = 5
)

type Config struct {
	AppEnv                    string
	Port                      string
	DatabaseURL               string
	JWTSecret                 string
	RedisAddr                 string
	RedisPassword             string
	RedisDB                   int
	CacheOrgTTL               time.Duration
	CacheProjectTTL           time.Duration
	CacheRoleTTL              time.Duration
	WorkerConcurrency         int
	ResendAPIKey              string
	EmailFrom                 string
	AppBaseURL                string
	InternalAdminToken        string
	RateLimitAuthPerMin       int
	RateLimitUserPerMin       int
	RateLimitInvitePerHour    int
	RateLimitPassResetPerHour int
	RateLimitTrustedProxies   []*net.IPNet
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found")
	}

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

	rateLimitAuthPerMin, err := parsePositiveIntEnv("RATE_LIMIT_AUTH_PER_MIN", defaultRateLimitAuthPerMin)
	if err != nil {
		return Config{}, err
	}
	rateLimitUserPerMin, err := parsePositiveIntEnv("RATE_LIMIT_USER_PER_MIN", defaultRateLimitUserPerMin)
	if err != nil {
		return Config{}, err
	}
	rateLimitInvitePerHour, err := parsePositiveIntEnv("RATE_LIMIT_INVITATION_PER_HOUR", defaultRateLimitInvitePerHr)
	if err != nil {
		return Config{}, err
	}
	rateLimitPassResetPerHour, err := parsePositiveIntEnv("RATE_LIMIT_PASSWORD_RESET_PER_HOUR", defaultRateLimitPassResetPerHr)
	if err != nil {
		return Config{}, err
	}
	trustedProxies, err := parseTrustedProxiesEnv(os.Getenv("RATE_LIMIT_TRUSTED_PROXIES"))
	if err != nil {
		return Config{}, err
	}

	return Config{
		Port:                      port,
		AppEnv:                    appEnv,
		DatabaseURL:               databaseURL,
		JWTSecret:                 jwtSecret,
		RedisAddr:                 redisAddr,
		RedisPassword:             redisPassword,
		RedisDB:                   redisDB,
		CacheOrgTTL:               cacheOrgTTL,
		CacheProjectTTL:           cacheProjectTTL,
		CacheRoleTTL:              cacheRoleTTL,
		WorkerConcurrency:         workerConcurrency,
		ResendAPIKey:              resendAPIKey,
		EmailFrom:                 emailFrom,
		AppBaseURL:                appBaseURL,
		InternalAdminToken:        internalAdminToken,
		RateLimitAuthPerMin:       rateLimitAuthPerMin,
		RateLimitUserPerMin:       rateLimitUserPerMin,
		RateLimitInvitePerHour:    rateLimitInvitePerHour,
		RateLimitPassResetPerHour: rateLimitPassResetPerHour,
		RateLimitTrustedProxies:   trustedProxies,
	}, nil
}

func parsePositiveIntEnv(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive integer", key, raw)
	}
	return v, nil
}

func parseTrustedProxiesEnv(raw string) ([]*net.IPNet, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	nets := make([]*net.IPNet, 0, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if strings.Contains(token, "/") {
			_, cidr, err := net.ParseCIDR(token)
			if err != nil {
				return nil, fmt.Errorf("invalid RATE_LIMIT_TRUSTED_PROXIES CIDR %q: %w", token, err)
			}
			nets = append(nets, cidr)
			continue
		}
		ip := net.ParseIP(token)
		if ip == nil {
			return nil, fmt.Errorf("invalid RATE_LIMIT_TRUSTED_PROXIES IP %q", token)
		}
		bits := 32
		if ip4 := ip.To4(); ip4 != nil {
			ip = ip4
		} else {
			bits = 128
		}
		nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return nets, nil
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

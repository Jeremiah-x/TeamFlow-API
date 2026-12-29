package config

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/observability"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
)

const (
	defaultPort                    = "8080"
	defaultAppEnv                  = "development"
	defaultJWTSecretFallback       = "dev-jwt-secret-change-in-production"
	minProdJWTSecretLength         = 32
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
	defaultDBMaxConns              = 10
	defaultDBMinConns              = 2
	defaultHTTPShutdownTimeout     = 20 * time.Second
	defaultWorkerShutdownTimeout   = 30 * time.Second
	defaultRetentionInterval       = 1 * time.Hour
	defaultRetentionOutboxTTL      = 7 * 24 * time.Hour
	defaultRetentionTokenTTL       = 7 * 24 * time.Hour
	defaultRetentionReminderTTL    = 30 * 24 * time.Hour
)

// Role identifies which TeamFlow executable is loading configuration so service-specific
// production secrets can follow least privilege.
type Role string

const (
	RoleAll    Role = "all"
	RoleAPI    Role = "api"
	RoleWorker Role = "worker"
)

type Config struct {
	AppEnv                    string
	LogLevel                  slog.Level
	Port                      string
	DatabaseURL               string
	DBMaxConns                int32
	DBMinConns                int32
	DBRequireSSL              bool
	JWTSecret                 string
	RedisURL                  string
	RedisAddr                 string
	RedisUsername             string
	RedisPassword             string
	RedisDB                   int
	RedisTLSEnabled           bool
	RedisTLSServerName        string
	CacheOrgTTL               time.Duration
	CacheProjectTTL           time.Duration
	CacheRoleTTL              time.Duration
	HTTPShutdownTimeout       time.Duration
	WorkerConcurrency         int
	WorkerShutdownTimeout     time.Duration
	RetentionEnabled          bool
	RetentionInterval         time.Duration
	RetentionOutboxTTL        time.Duration
	RetentionTokenTTL         time.Duration
	RetentionReminderTTL      time.Duration
	ResendAPIKey              string
	EmailFrom                 string
	AppBaseURL                string
	InternalAdminToken        string
	CORSAllowedOrigins        []string
	CORSAllowCredentials      bool
	RateLimitAuthPerMin       int
	RateLimitUserPerMin       int
	RateLimitInvitePerHour    int
	RateLimitPassResetPerHour int
	RateLimitTrustedProxies   []*net.IPNet
}

// IsProduction reports whether AppEnv is set to production.
func (c Config) IsProduction() bool {
	return strings.EqualFold(strings.TrimSpace(c.AppEnv), "production")
}

// Load validates full application configuration (API + worker settings).
func Load() (Config, error) {
	return loadForRole(RoleAll)
}

// LoadForAPI validates configuration required by cmd/api (requires strong JWT_SECRET in production; does not require RESEND_API_KEY).
func LoadForAPI() (Config, error) {
	return loadForRole(RoleAPI)
}

// LoadForWorker validates configuration required by cmd/worker (requires RESEND_API_KEY in production; does not require JWT_SECRET).
func LoadForWorker() (Config, error) {
	return loadForRole(RoleWorker)
}

func loadForRole(role Role) (Config, error) {
	rawAppEnv := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	if rawAppEnv == "" {
		rawAppEnv = defaultAppEnv
	}

	// Only load .env outside production so production relies exclusively on process environment
	// variables and never logs missing .env warnings.
	if rawAppEnv != "production" {
		if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("warning: failed to load .env file: %v", err)
		}
		if reloadedEnv := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))); reloadedEnv != "" {
			rawAppEnv = reloadedEnv
		}
	}

	appEnv := rawAppEnv
	isProd := appEnv == "production"

	logLevel, err := observability.ParseLogLevel(os.Getenv("LOG_LEVEL"))
	if err != nil {
		return Config{}, err
	}

	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = defaultPort
	}

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	dbRequireSSL, err := parseBoolEnv("DB_REQUIRE_SSL", false)
	if err != nil {
		return Config{}, err
	}
	if dbRequireSSL {
		if err := validateDatabaseSSLMode(databaseURL); err != nil {
			return Config{}, err
		}
	}

	dbMaxConns, err := parsePositiveIntEnv("DB_MAX_CONNS", defaultDBMaxConns)
	if err != nil {
		return Config{}, err
	}
	dbMinConns, err := parseNonNegativeIntEnv("DB_MIN_CONNS", defaultDBMinConns)
	if err != nil {
		return Config{}, err
	}
	if dbMinConns > dbMaxConns {
		return Config{}, fmt.Errorf("DB_MIN_CONNS (%d) must not exceed DB_MAX_CONNS (%d)", dbMinConns, dbMaxConns)
	}

	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if role != RoleWorker {
		if isProd {
			if jwtSecret == "" {
				return Config{}, errors.New("JWT_SECRET is required in production")
			}
			if jwtSecret == defaultJWTSecretFallback {
				return Config{}, errors.New("JWT_SECRET must not use the development fallback value in production")
			}
			if len(jwtSecret) < minProdJWTSecretLength {
				return Config{}, fmt.Errorf("JWT_SECRET must be at least %d characters in production", minProdJWTSecretLength)
			}
		} else if jwtSecret == "" {
			jwtSecret = defaultJWTSecretFallback
		}
	}

	redisCfg, err := loadRedisConfig()
	if err != nil {
		return Config{}, err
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

	httpShutdownTimeout, err := parsePositiveDurationEnv("HTTP_SHUTDOWN_TIMEOUT", defaultHTTPShutdownTimeout)
	if err != nil {
		return Config{}, err
	}
	workerShutdownTimeout, err := parsePositiveDurationEnv("WORKER_SHUTDOWN_TIMEOUT", defaultWorkerShutdownTimeout)
	if err != nil {
		return Config{}, err
	}

	retentionEnabled, err := parseBoolEnv("RETENTION_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	retentionInterval, err := parsePositiveDurationEnv("RETENTION_INTERVAL", defaultRetentionInterval)
	if err != nil {
		return Config{}, err
	}
	retentionOutboxTTL, err := parsePositiveDurationEnv("RETENTION_OUTBOX_TTL", defaultRetentionOutboxTTL)
	if err != nil {
		return Config{}, err
	}
	retentionTokenTTL, err := parsePositiveDurationEnv("RETENTION_TOKEN_TTL", defaultRetentionTokenTTL)
	if err != nil {
		return Config{}, err
	}
	retentionReminderTTL, err := parsePositiveDurationEnv("RETENTION_REMINDER_TTL", defaultRetentionReminderTTL)
	if err != nil {
		return Config{}, err
	}

	resendAPIKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if isProd && role != RoleAPI && resendAPIKey == "" {
		return Config{}, errors.New("RESEND_API_KEY is required in production for email delivery")
	}

	emailFrom := strings.TrimSpace(os.Getenv("EMAIL_FROM"))
	if emailFrom == "" {
		emailFrom = defaultEmailFrom
	}

	appBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")
	if appBaseURL == "" {
		if isProd {
			return Config{}, errors.New("APP_BASE_URL is required in production and must use https")
		}
		appBaseURL = defaultAppBaseURL
	}
	if err := validateAppBaseURL(appBaseURL, isProd); err != nil {
		return Config{}, err
	}

	internalAdminToken := strings.TrimSpace(os.Getenv("INTERNAL_ADMIN_TOKEN"))

	corsAllowCredentials, err := parseBoolEnv("CORS_ALLOW_CREDENTIALS", false)
	if err != nil {
		return Config{}, err
	}
	corsAllowedOrigins, err := parseCORSOriginsEnv(os.Getenv("CORS_ALLOWED_ORIGINS"), corsAllowCredentials)
	if err != nil {
		return Config{}, err
	}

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
		LogLevel:                  logLevel,
		DatabaseURL:               databaseURL,
		DBMaxConns:                int32(dbMaxConns),
		DBMinConns:                int32(dbMinConns),
		DBRequireSSL:              dbRequireSSL,
		JWTSecret:                 jwtSecret,
		RedisURL:                  redisCfg.url,
		RedisAddr:                 redisCfg.addr,
		RedisUsername:             redisCfg.username,
		RedisPassword:             redisCfg.password,
		RedisDB:                   redisCfg.db,
		RedisTLSEnabled:           redisCfg.tlsEnabled,
		RedisTLSServerName:        redisCfg.tlsServerName,
		CacheOrgTTL:               cacheOrgTTL,
		CacheProjectTTL:           cacheProjectTTL,
		CacheRoleTTL:              cacheRoleTTL,
		HTTPShutdownTimeout:       httpShutdownTimeout,
		WorkerConcurrency:         workerConcurrency,
		WorkerShutdownTimeout:     workerShutdownTimeout,
		RetentionEnabled:          retentionEnabled,
		RetentionInterval:         retentionInterval,
		RetentionOutboxTTL:        retentionOutboxTTL,
		RetentionTokenTTL:         retentionTokenTTL,
		RetentionReminderTTL:      retentionReminderTTL,
		ResendAPIKey:              resendAPIKey,
		EmailFrom:                 emailFrom,
		AppBaseURL:                appBaseURL,
		InternalAdminToken:        internalAdminToken,
		CORSAllowedOrigins:        corsAllowedOrigins,
		CORSAllowCredentials:      corsAllowCredentials,
		RateLimitAuthPerMin:       rateLimitAuthPerMin,
		RateLimitUserPerMin:       rateLimitUserPerMin,
		RateLimitInvitePerHour:    rateLimitInvitePerHour,
		RateLimitPassResetPerHour: rateLimitPassResetPerHour,
		RateLimitTrustedProxies:   trustedProxies,
	}, nil
}

type parsedRedisConfig struct {
	url           string
	addr          string
	username      string
	password      string
	db            int
	tlsEnabled    bool
	tlsServerName string
}

func loadRedisConfig() (parsedRedisConfig, error) {
	redisTLSFlag, err := parseBoolEnv("REDIS_TLS_ENABLED", false)
	if err != nil {
		return parsedRedisConfig{}, err
	}
	tlsServerName := strings.TrimSpace(os.Getenv("REDIS_TLS_SERVER_NAME"))

	redisURL := strings.TrimSpace(os.Getenv("REDIS_URL"))
	if redisURL != "" {
		opts, err := redis.ParseURL(redisURL)
		if err != nil {
			return parsedRedisConfig{}, fmt.Errorf("invalid REDIS_URL: %w", err)
		}
		return parsedRedisConfig{
			url:           redisURL,
			addr:          opts.Addr,
			username:      opts.Username,
			password:      opts.Password,
			db:            opts.DB,
			tlsEnabled:    opts.TLSConfig != nil || redisTLSFlag,
			tlsServerName: tlsServerName,
		}, nil
	}

	redisAddr := strings.TrimSpace(os.Getenv("REDIS_ADDR"))
	if redisAddr == "" {
		redisAddr = defaultRedisAddr
	}
	redisUsername := strings.TrimSpace(os.Getenv("REDIS_USERNAME"))
	redisPassword := os.Getenv("REDIS_PASSWORD")

	redisDB := defaultRedisDB
	if rawDB := strings.TrimSpace(os.Getenv("REDIS_DB")); rawDB != "" {
		parsedDB, err := strconv.Atoi(rawDB)
		if err != nil || parsedDB < 0 {
			return parsedRedisConfig{}, fmt.Errorf("invalid REDIS_DB %q: must be a non-negative integer", rawDB)
		}
		redisDB = parsedDB
	}

	return parsedRedisConfig{
		addr:          redisAddr,
		username:      redisUsername,
		password:      redisPassword,
		db:            redisDB,
		tlsEnabled:    redisTLSFlag,
		tlsServerName: tlsServerName,
	}, nil
}

// func validateAppBaseURL(raw string, isProd bool) error {
// 	u, err := url.Parse(raw)
// 	if err != nil || u.Scheme == "" || u.Host == "" {
// 		return fmt.Errorf("invalid APP_BASE_URL %q: must be a valid absolute URL", raw)
// 	}
// 	scheme := strings.ToLower(u.Scheme)
// 	if scheme != "http" && scheme != "https" {
// 		return fmt.Errorf("invalid APP_BASE_URL %q: scheme must be http or https", raw)
// 	}
// 	if isProd {
// 		if scheme != "https" {
// 			return fmt.Errorf("invalid APP_BASE_URL %q: must use https in production", raw)
// 		}
// 		host := strings.ToLower(u.Hostname())
// 		if host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local") {
// 			return fmt.Errorf("invalid APP_BASE_URL %q: loopback or local hostnames are not allowed in production", raw)
// 		}
// 	}
// 	return nil
// }

func validateAppBaseURL(raw string, isProd bool) error {
	raw = strings.TrimSpace(raw)

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid APP_BASE_URL %q: must be a valid absolute URL", raw)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("invalid APP_BASE_URL %q: scheme must be http or https", raw)
	}

	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid APP_BASE_URL %q: credentials, query parameters, and fragments are not allowed", raw)
	}

	if isProd {
		if scheme != "https" {
			return fmt.Errorf("invalid APP_BASE_URL %q: must use https in production", raw)
		}

		host := strings.ToLower(u.Hostname())
		ip := net.ParseIP(host)

		isLoopback := ip != nil && ip.IsLoopback()
		isLocalHostname := host == "localhost" ||
			strings.HasSuffix(host, ".localhost") ||
			strings.HasSuffix(host, ".local")

		if host == "" || isLoopback || isLocalHostname {
			return fmt.Errorf("invalid APP_BASE_URL %q: loopback or local hostnames are not allowed in production", raw)
		}
	}

	return nil
}

func parseCORSOriginsEnv(raw string, allowCredentials bool) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	origins := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))

	for _, part := range parts {
		origin := strings.TrimRight(strings.TrimSpace(part), "/")
		if origin == "" {
			continue
		}
		if origin == "*" {
			if allowCredentials {
				return nil, errors.New("CORS_ALLOWED_ORIGINS cannot include wildcard '*' when CORS_ALLOW_CREDENTIALS is enabled")
			}
			if !seen[origin] {
				seen[origin] = true
				origins = append(origins, origin)
			}
			continue
		}

		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("invalid CORS_ALLOWED_ORIGINS entry %q: must be an origin (scheme://host[:port])", origin)
		}
		normalized := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		if !seen[normalized] {
			seen[normalized] = true
			origins = append(origins, normalized)
		}
	}

	return origins, nil
}

func parseBoolEnv(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("invalid %s %q: must be a boolean", key, raw)
	}
	return v, nil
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

func parseNonNegativeIntEnv(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a non-negative integer", key, raw)
	}
	return v, nil
}

func validateDatabaseSSLMode(databaseURL string) error {
	u, err := url.Parse(strings.TrimSpace(databaseURL))
	if err == nil && u.Scheme != "" {
		sslMode := strings.ToLower(strings.TrimSpace(u.Query().Get("sslmode")))
		if sslMode == "" || sslMode == "disable" {
			return fmt.Errorf("DATABASE_URL must enable TLS (e.g. sslmode=require or verify-full) when DB_REQUIRE_SSL=true")
		}
		return nil
	}
	lower := strings.ToLower(databaseURL)
	if strings.Contains(lower, "sslmode=disable") || !strings.Contains(lower, "sslmode=") {
		return fmt.Errorf("DATABASE_URL must enable TLS (e.g. sslmode=require or verify-full) when DB_REQUIRE_SSL=true")
	}
	return nil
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

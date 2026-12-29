package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultPoolMaxConns        int32 = 10
	defaultPoolMinConns        int32 = 2
	defaultPoolMaxConnLifetime       = time.Hour
	defaultPoolMaxConnIdleTime       = 30 * time.Minute
)

// PoolConfig configures PostgreSQL connection pool sizing and lifetimes.
type PoolConfig struct {
	MaxConns        int32
	MinConns        int32
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
}

// NewPostgresPool creates a pgxpool.Pool using default pool settings.
func NewPostgresPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	return NewPostgresPoolWithConfig(ctx, databaseURL, PoolConfig{})
}

// NewPostgresPoolWithConfig creates a pgxpool.Pool with configurable sizing and verifies connectivity with Ping.
func NewPostgresPoolWithConfig(ctx context.Context, databaseURL string, poolCfg PoolConfig) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse database url: %w", err)
	}

	maxConns := poolCfg.MaxConns
	if maxConns <= 0 {
		maxConns = defaultPoolMaxConns
	}
	minConns := poolCfg.MinConns
	if minConns < 0 {
		minConns = defaultPoolMinConns
	}
	maxLifetime := poolCfg.MaxConnLifetime
	if maxLifetime <= 0 {
		maxLifetime = defaultPoolMaxConnLifetime
	}
	maxIdleTime := poolCfg.MaxConnIdleTime
	if maxIdleTime <= 0 {
		maxIdleTime = defaultPoolMaxConnIdleTime
	}

	config.MaxConns = maxConns
	config.MinConns = minConns
	config.MaxConnLifetime = maxLifetime
	config.MaxConnIdleTime = maxIdleTime

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("failed to create database pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}

	return pool, nil
}

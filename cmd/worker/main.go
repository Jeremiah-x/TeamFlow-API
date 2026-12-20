package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/config"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	jobhandlers "github.com/jeremiah-x2/teamflow-api/internal/jobs/handlers"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("TeamFlow worker stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPostgresPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("error connecting to database: %w", err)
	}
	defer pool.Close()

	redisClient, err := cache.NewRedisClient(ctx, cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return fmt.Errorf("error connecting to redis: %w", err)
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Error("error closing redis client", "error", closeErr)
		}
	}()

	mux := jobhandlers.Register(jobhandlers.Dependencies{
		Logger: logger,
	})

	srv, err := jobs.NewServer(redisClient, jobs.ServerConfig{
		Concurrency: cfg.WorkerConcurrency,
		Logger:      logger,
	})
	if err != nil {
		return fmt.Errorf("error initializing asynq server: %w", err)
	}

	logger.Info("starting TeamFlow worker",
		"app_env", cfg.AppEnv,
		"concurrency", cfg.WorkerConcurrency,
		"redis_addr", cfg.RedisAddr,
		"redis_db", cfg.RedisDB,
	)

	return jobs.RunServer(ctx, srv, mux, logger)
}

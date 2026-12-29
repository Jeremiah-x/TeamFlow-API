package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/config"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/observability"
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

func main() {
	bootLogger := observability.NewJSONLogger(slog.LevelInfo, os.Stdout)
	if err := run(bootLogger); err != nil {
		bootLogger.Error("TeamFlow API stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(bootLogger *slog.Logger) error {
	cfg, err := config.LoadForAPI()
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	logger := observability.NewJSONLogger(cfg.LogLevel, os.Stdout)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	pool, err := database.NewPostgresPoolWithConfig(ctx, cfg.DatabaseURL, database.PoolConfig{
		MaxConns: cfg.DBMaxConns,
		MinConns: cfg.DBMinConns,
	})
	if err != nil {
		return fmt.Errorf("error connecting to database: %w", err)
	}
	defer pool.Close()

	redisClient, err := cache.NewRedisClientWithConfig(ctx, cache.RedisConfig{
		URL:           cfg.RedisURL,
		Addr:          cfg.RedisAddr,
		Username:      cfg.RedisUsername,
		Password:      cfg.RedisPassword,
		DB:            cfg.RedisDB,
		TLSEnabled:    cfg.RedisTLSEnabled,
		TLSServerName: cfg.RedisTLSServerName,
	})
	if err != nil {
		return fmt.Errorf("error connecting to redis: %w", err)
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Error("error closing redis client", "error", closeErr)
		}
	}()

	metrics := observability.NewRegistry()
	redisCache := cache.NewRedisCache(redisClient).WithMetrics(metrics)

	jobsInspector, err := jobs.NewInspector(redisClient)
	if err != nil {
		return fmt.Errorf("error initializing jobs inspector: %w", err)
	}
	defer func() {
		if closeErr := jobsInspector.Close(); closeErr != nil {
			logger.Error("error closing jobs inspector", "error", closeErr)
		}
	}()
	jobsHandler := handler.NewJobsHandler(jobsInspector)

	rateLimiter, err := ratelimit.NewRedisLimiter(redisClient)
	if err != nil {
		return fmt.Errorf("error initializing rate limiter: %w", err)
	}

	txManager := database.NewTxManager(pool)
	activityRepository := repository.NewActivityRepository(pool)
	outboxRepository := repository.NewOutboxRepository(pool)

	// User dependencies
	userRepository := repository.NewUserRepository(pool)
	refreshTokenRepository := repository.NewRefreshTokenRepository(pool)
	passwordResetRepository := repository.NewPasswordResetRepository(pool)
	userService := service.NewUserService(userRepository).
		WithAuth(refreshTokenRepository, txManager, cfg.JWTSecret).
		WithPasswordReset(passwordResetRepository, outboxRepository, cfg.AppBaseURL)
	authHandler := handler.NewAuthHandler(userService)

	// Organization dependencies
	organizationRepository := repository.NewOrganizationRepository(pool)
	organizationService := service.NewOrganizationService(organizationRepository).
		WithActivity(txManager, activityRepository).
		WithCache(redisCache, cfg.CacheOrgTTL, cfg.CacheRoleTTL)
	organizationHandler := handler.NewOrganizationHandler(organizationService)

	// Invitation dependencies
	invitationRepository := repository.NewInvitationRepository(pool)
	invitationService := service.NewInvitationService(invitationRepository, userRepository, organizationRepository).
		WithActivity(txManager, activityRepository).
		WithOutbox(txManager, outboxRepository)
	invitationHandler := handler.NewInvitationHandler(invitationService)

	// Project dependencies
	projectRepository := repository.NewProjectRepository(pool)
	projectService := service.NewProjectService(projectRepository).
		WithActivity(txManager, activityRepository).
		WithCache(redisCache, cfg.CacheProjectTTL)
	projectHandler := handler.NewProjectHandler(projectService)

	// Task dependencies
	taskRepository := repository.NewTaskRepository(pool)
	reminderRepository := repository.NewReminderRepository(pool)
	reminderService := service.NewReminderService(reminderRepository)
	taskService := service.NewTaskService(taskRepository, projectRepository, organizationRepository).
		WithActivity(txManager, activityRepository).
		WithOutbox(txManager, outboxRepository).
		WithReminders(txManager, reminderService)
	taskHandler := handler.NewTaskHandler(taskService)

	// Notification dependencies
	notificationRepository := repository.NewNotificationRepository(pool)
	notificationService := service.NewNotificationService(notificationRepository, organizationRepository)
	notificationHandler := handler.NewNotificationHandler(notificationService)

	// Comment dependencies
	commentRepository := repository.NewCommentRepository(pool)
	commentService := service.NewCommentService(commentRepository, taskRepository, organizationRepository).WithActivity(txManager, activityRepository)
	commentHandler := handler.NewCommentHandler(commentService)

	// Activity dependencies
	activityService := service.NewActivityService(activityRepository, projectRepository, taskRepository)
	activityHandler := handler.NewActivityHandler(activityService)

	router := server.NewRouter(
		pool,
		authHandler,
		organizationHandler,
		invitationHandler,
		projectHandler,
		taskHandler,
		commentHandler,
		activityHandler,
		organizationService,
		cfg.JWTSecret,
		server.WithLogger(logger),
		server.WithMetrics(metrics),
		server.WithRedisHealth(redisCache),
		server.WithNotificationHandler(notificationHandler),
		server.WithJobsHandler(jobsHandler, cfg.InternalAdminToken),
		server.WithCORS(cfg.CORSAllowedOrigins, cfg.CORSAllowCredentials),
		server.WithDebugRoutes(!cfg.IsProduction()),
		server.WithRateLimiter(rateLimiter, server.RateLimitConfig{
			AuthPerMin:       cfg.RateLimitAuthPerMin,
			UserPerMin:       cfg.RateLimitUserPerMin,
			InvitePerHour:    cfg.RateLimitInvitePerHour,
			PassResetPerHour: cfg.RateLimitPassResetPerHour,
			TrustedProxies:   cfg.RateLimitTrustedProxies,
			Metrics:          metrics,
		}),
	)
	addr := ":" + cfg.Port

	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)

	go func() {
		logger.Info("TeamFlow API listening",
			"app_env", cfg.AppEnv,
			"addr", addr,
			"db_max_conns", cfg.DBMaxConns,
			"db_min_conns", cfg.DBMinConns,
		)

		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	var runErr error

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received", "shutdown_timeout", cfg.HTTPShutdownTimeout.String())
	case err := <-serverErr:
		runErr = fmt.Errorf("HTTP server failed: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		cfg.HTTPShutdownTimeout,
	)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(
			runErr,
			fmt.Errorf("graceful shutdown failed: %w", err),
		)
		logger.Error("graceful shutdown failed", "error", err)

		if closeErr := srv.Close(); closeErr != nil {
			runErr = errors.Join(
				runErr,
				fmt.Errorf("forced server close failed: %w", closeErr),
			)
		}
	}

	logger.Info("TeamFlow API stopped")
	_ = bootLogger
	return runErr
}

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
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
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

func main() {
	if err := run(); err != nil {
		log.Printf("TeamFlow API stopped with error: %v", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadForAPI()
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	pool, err := database.NewPostgresPool(ctx, cfg.DatabaseURL)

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
			log.Printf("error closing redis client: %v", closeErr)
		}
	}()
	redisCache := cache.NewRedisCache(redisClient)

	jobsClient, err := jobs.NewClient(redisClient)
	if err != nil {
		return fmt.Errorf("error initializing jobs client: %w", err)
	}
	defer func() {
		if closeErr := jobsClient.Close(); closeErr != nil {
			log.Printf("error closing jobs client: %v", closeErr)
		}
	}()
	_ = jobsClient

	jobsInspector, err := jobs.NewInspector(redisClient)
	if err != nil {
		return fmt.Errorf("error initializing jobs inspector: %w", err)
	}
	defer func() {
		if closeErr := jobsInspector.Close(); closeErr != nil {
			log.Printf("error closing jobs inspector: %v", closeErr)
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

	//Organization dependencies
	organizationRepository := repository.NewOrganizationRepository(pool)
	organizationService := service.NewOrganizationService(organizationRepository).
		WithActivity(txManager, activityRepository).
		WithCache(redisCache, cfg.CacheOrgTTL, cfg.CacheRoleTTL)
	organizationHandler := handler.NewOrganizationHandler(organizationService)

	// invitation dependencies
	invitationRepository := repository.NewInvitationRepository(pool)
	invitationService := service.NewInvitationService(invitationRepository, userRepository, organizationRepository).
		WithActivity(txManager, activityRepository).
		WithOutbox(txManager, outboxRepository)
	invitationHandler := handler.NewInvitationHandler(invitationService)

	// project dependencies
	projectRepository := repository.NewProjectRepository(pool)
	projectService := service.NewProjectService(projectRepository).
		WithActivity(txManager, activityRepository).
		WithCache(redisCache, cfg.CacheProjectTTL)
	projectHandler := handler.NewProjectHandler(projectService)

	// task dependencies
	taskRepository := repository.NewTaskRepository(pool)
	reminderRepository := repository.NewReminderRepository(pool)
	reminderService := service.NewReminderService(reminderRepository)
	taskService := service.NewTaskService(taskRepository, projectRepository, organizationRepository).
		WithActivity(txManager, activityRepository).
		WithOutbox(txManager, outboxRepository).
		WithReminders(txManager, reminderService)
	taskHandler := handler.NewTaskHandler(taskService)

	// notification dependencies
	notificationRepository := repository.NewNotificationRepository(pool)
	notificationService := service.NewNotificationService(notificationRepository, organizationRepository)
	notificationHandler := handler.NewNotificationHandler(notificationService)

	// comment dependencies
	commentRepository := repository.NewCommentRepository(pool)
	commentService := service.NewCommentService(commentRepository, taskRepository, organizationRepository).WithActivity(txManager, activityRepository)
	commentHandler := handler.NewCommentHandler(commentService)

	// activity dependencies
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
		log.Printf("TeamFlow API running in %s mode on %s", cfg.AppEnv, addr)

		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	var runErr error

	select {
	case <-ctx.Done():
		log.Println("Shutdown signal received")
	case err := <-serverErr:
		runErr = fmt.Errorf("HTTP server failed: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)

	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(
			runErr,
			fmt.Errorf("graceful shutdown failed: %w", err),
		)
		log.Printf("Graceful shutdown failed: %v", err)

		if closeErr := srv.Close(); closeErr != nil {
			runErr = errors.Join(
				runErr,
				fmt.Errorf("Forced server close failed: %w", closeErr),
			)
		}
	}

	log.Println("TeamFlow API stopped")

	return runErr

}

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/config"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	jobhandlers "github.com/jeremiah-x2/teamflow-api/internal/jobs/handlers"
	"github.com/jeremiah-x2/teamflow-api/internal/observability"
	"github.com/jeremiah-x2/teamflow-api/internal/outbox"
	"github.com/jeremiah-x2/teamflow-api/internal/reminder"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/retention"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

func main() {
	bootLogger := observability.NewJSONLogger(slog.LevelInfo, os.Stdout)
	if err := run(bootLogger); err != nil {
		bootLogger.Error("TeamFlow worker stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(bootLogger *slog.Logger) error {
	cfg, err := config.LoadForWorker()
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	logger := observability.NewJSONLogger(cfg.LogLevel, os.Stdout)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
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

	jobsClient, err := jobs.NewClient(redisClient)
	if err != nil {
		return fmt.Errorf("error initializing jobs client: %w", err)
	}
	defer func() {
		if closeErr := jobsClient.Close(); closeErr != nil {
			logger.Error("error closing jobs client", "error", closeErr)
		}
	}()

	outboxRepo := repository.NewOutboxRepository(pool)
	notificationRepo := repository.NewNotificationRepository(pool)
	organizationRepo := repository.NewOrganizationRepository(pool)
	invitationRepo := repository.NewInvitationRepository(pool)
	userRepo := repository.NewUserRepository(pool)
	reminderRepo := repository.NewReminderRepository(pool)
	refreshTokenRepo := repository.NewRefreshTokenRepository(pool)
	passwordResetRepo := repository.NewPasswordResetRepository(pool)

	emailProvider := email.NewResendProvider(email.ResendConfig{
		APIKey:      cfg.ResendAPIKey,
		DefaultFrom: cfg.EmailFrom,
	})

	emailService := service.NewEmailService(emailProvider, cfg.EmailFrom)
	notificationService := service.NewNotificationService(notificationRepo, organizationRepo)
	invitationService := service.NewInvitationService(invitationRepo, userRepo, organizationRepo).
		WithEmail(emailProvider, cfg.EmailFrom, cfg.AppBaseURL)
	reminderService := service.NewReminderService(reminderRepo).
		WithEmail(emailProvider, cfg.EmailFrom).
		WithNotifications(notificationRepo)

	publisher, err := outbox.NewPublisher(outboxRepo, jobsClient, outbox.Config{
		PollInterval: 1 * time.Second,
		BatchSize:    50,
		StaleTimeout: 2 * time.Minute,
		Logger:       logger,
	})
	if err != nil {
		return fmt.Errorf("error initializing outbox publisher: %w", err)
	}

	scheduler, err := reminder.NewScheduler(reminderRepo, jobsClient, reminder.Config{
		PollInterval: 15 * time.Second,
		BatchSize:    50,
		StaleTimeout: 5 * time.Minute,
		Logger:       logger,
	})
	if err != nil {
		return fmt.Errorf("error initializing reminder scheduler: %w", err)
	}

	var retentionRunner *retention.Runner
	if cfg.RetentionEnabled {
		retentionRunner, err = retention.NewRunner(
			retention.Stores{
				Outbox:        outboxRepo,
				RefreshTokens: refreshTokenRepo,
				PasswordReset: passwordResetRepo,
				Reminders:     reminderRepo,
			},
			retention.Config{
				Interval:    cfg.RetentionInterval,
				OutboxTTL:   cfg.RetentionOutboxTTL,
				TokenTTL:    cfg.RetentionTokenTTL,
				ReminderTTL: cfg.RetentionReminderTTL,
				Logger:      logger,
			},
		)
		if err != nil {
			return fmt.Errorf("error initializing retention runner: %w", err)
		}
	}

	mux := jobhandlers.Register(jobhandlers.Dependencies{
		EmailProcessor:        emailService,
		NotificationProcessor: notificationService,
		InvitationProcessor:   invitationService,
		ReminderProcessor:     reminderService,
		Logger:                logger,
	})

	srv, err := jobs.NewServer(redisClient, jobs.ServerConfig{
		Concurrency:     cfg.WorkerConcurrency,
		ShutdownTimeout: cfg.WorkerShutdownTimeout,
		Logger:          logger,
	})
	if err != nil {
		return fmt.Errorf("error initializing asynq server: %w", err)
	}

	logger.Info("starting TeamFlow worker",
		"app_env", cfg.AppEnv,
		"concurrency", cfg.WorkerConcurrency,
		"shutdown_timeout", cfg.WorkerShutdownTimeout.String(),
		"retention_enabled", cfg.RetentionEnabled,
		"redis_addr", cfg.RedisAddr,
		"redis_db", cfg.RedisDB,
		"db_max_conns", cfg.DBMaxConns,
		"db_min_conns", cfg.DBMinConns,
	)

	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := publisher.Run(workerCtx); err != nil {
			errCh <- err
			cancel()
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := scheduler.Run(workerCtx); err != nil {
			errCh <- err
			cancel()
		}
	}()

	if retentionRunner != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := retentionRunner.Run(workerCtx); err != nil {
				errCh <- err
				cancel()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := jobs.RunServer(workerCtx, srv, mux, logger); err != nil {
			errCh <- err
			cancel()
		}
	}()

	wg.Wait()
	close(errCh)

	for runErr := range errCh {
		if runErr != nil {
			return runErr
		}
	}
	_ = bootLogger
	return nil
}

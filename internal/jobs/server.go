package jobs

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	defaultWorkerConcurrency = 10
	defaultShutdownTimeout   = 15 * time.Second
)

// ServerConfig configures Asynq worker execution and graceful shutdown.
type ServerConfig struct {
	Concurrency       int
	ShutdownTimeout   time.Duration
	Queues            map[string]int
	TaskCheckInterval time.Duration
	RetryDelayFunc    asynq.RetryDelayFunc
	Logger            *slog.Logger
}

// NewServer constructs an Asynq server backed by shared Redis infrastructure.
func NewServer(redisClient redis.UniversalClient, cfg ServerConfig) (*asynq.Server, error) {
	if redisClient == nil {
		return nil, errors.New("redis client is required")
	}

	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = defaultWorkerConcurrency
	}

	shutdownTimeout := cfg.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = defaultShutdownTimeout
	}

	queues := maps.Clone(cfg.Queues)
	if len(queues) == 0 {
		queues = maps.Clone(DefaultQueueWeights)
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	retryDelayFunc := cfg.RetryDelayFunc
	if retryDelayFunc == nil {
		retryDelayFunc = ExponentialRetryDelayFunc
	}

	asynqCfg := asynq.Config{
		Concurrency:       concurrency,
		Queues:            queues,
		ShutdownTimeout:   shutdownTimeout,
		TaskCheckInterval: cfg.TaskCheckInterval,
		RetryDelayFunc:    retryDelayFunc,
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			taskID, _ := asynq.GetTaskID(ctx)
			retried, _ := asynq.GetRetryCount(ctx)
			maxRetry, _ := asynq.GetMaxRetry(ctx)
			safe := ExtractSafeLogFields(task.Payload())
			classification := ClassifyError(err)

			attrs := []any{
				"job_type", task.Type(),
				"job_id", taskID,
				"record_id", safe.RecordID,
				"organization_id", safe.OrganizationID,
				"attempt", retried + 1,
				"max_retry", maxRetry,
				"error_classification", classification,
				"error", err,
			}
			if IsPermanentError(err) || retried >= maxRetry {
				logger.Error("background job failed permanently", attrs...)
				return
			}
			logger.Warn("background job failed; retry scheduled", attrs...)
		}),
	}

	return asynq.NewServerFromRedisClient(redisClient, asynqCfg), nil
}

// RunServer starts the Asynq server and shuts it down gracefully when ctx is canceled.
func RunServer(ctx context.Context, srv *asynq.Server, handler asynq.Handler, logger *slog.Logger) error {
	if srv == nil {
		return errors.New("asynq server is required")
	}
	if handler == nil {
		return errors.New("asynq handler is required")
	}
	if logger == nil {
		logger = slog.Default()
	}

	if err := srv.Start(handler); err != nil {
		return err
	}
	logger.Info("worker started")

	<-ctx.Done()
	logger.Info("worker shutting down")
	srv.Shutdown()
	logger.Info("worker stopped")
	return nil
}

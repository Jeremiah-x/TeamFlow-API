package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	defaultBatchSize    = 50
	defaultPollInterval = 1 * time.Second
	defaultStaleTimeout = 2 * time.Minute
	maxBackoffDelay     = 5 * time.Minute
)

// OutboxStore defines persistence operations required by the OutboxPublisher.
type OutboxStore interface {
	ClaimPendingEvents(ctx context.Context, lockerID string, limit int) ([]repository.OutboxEvent, error)
	MarkPublished(ctx context.Context, eventID string) error
	RecordFailure(ctx context.Context, eventID string, errMsg string, retryDelay time.Duration, permanent bool) error
	ReclaimStaleEvents(ctx context.Context, staleAfter time.Duration) (int64, error)
}

// Config configures OutboxPublisher polling, batching, and stale-lock recovery.
type Config struct {
	LockerID     string
	BatchSize    int
	PollInterval time.Duration
	StaleTimeout time.Duration
	Logger       *slog.Logger
}

// Publisher polls pending outbox_events rows and enqueues them onto Asynq.
type Publisher struct {
	store        OutboxStore
	enqueuer     jobs.Enqueuer
	lockerID     string
	batchSize    int
	pollInterval time.Duration
	staleTimeout time.Duration
	logger       *slog.Logger
}

// NewPublisher constructs an OutboxPublisher.
func NewPublisher(store OutboxStore, enqueuer jobs.Enqueuer, cfg Config) (*Publisher, error) {
	if store == nil {
		return nil, errors.New("outbox store is required")
	}
	if enqueuer == nil {
		return nil, errors.New("jobs enqueuer is required")
	}

	lockerID := cfg.LockerID
	if lockerID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "worker"
		}
		lockerID = fmt.Sprintf("%s-%d", host, os.Getpid())
	}

	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}

	staleTimeout := cfg.StaleTimeout
	if staleTimeout <= 0 {
		staleTimeout = defaultStaleTimeout
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Publisher{
		store:        store,
		enqueuer:     enqueuer,
		lockerID:     lockerID,
		batchSize:    batchSize,
		pollInterval: pollInterval,
		staleTimeout: staleTimeout,
		logger:       logger,
	}, nil
}

// Run polls and publishes outbox events until ctx is canceled.
func (p *Publisher) Run(ctx context.Context) error {
	p.logger.Info("outbox publisher started",
		"locker_id", p.lockerID,
		"poll_interval", p.pollInterval.String(),
		"batch_size", p.batchSize,
	)

	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	for {
		if _, err := p.PublishBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			p.logger.Error("outbox publish batch failed", "error", err)
		}

		select {
		case <-ctx.Done():
			p.logger.Info("outbox publisher stopped")
			return nil
		case <-ticker.C:
		}
	}
}

// PublishBatch reclaims stale processing locks, claims available events, and enqueues Asynq tasks.
func (p *Publisher) PublishBatch(ctx context.Context) (int, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}

	if reclaimed, err := p.store.ReclaimStaleEvents(ctx, p.staleTimeout); err != nil {
		return 0, fmt.Errorf("reclaim stale outbox events: %w", err)
	} else if reclaimed > 0 {
		p.logger.Warn("reclaimed stale outbox events", "count", reclaimed)
	}

	events, err := p.store.ClaimPendingEvents(ctx, p.lockerID, p.batchSize)
	if err != nil {
		return 0, fmt.Errorf("claim outbox events: %w", err)
	}

	published := 0
	for _, event := range events {
		if err := p.dispatchEvent(ctx, event); err != nil {
			permanent := errors.Is(err, jobs.ErrInvalidPayload) || errors.Is(err, errUnknownEventType)
			delay := backoffDuration(event.Attempts)
			if recErr := p.store.RecordFailure(ctx, event.ID.String(), err.Error(), delay, permanent); recErr != nil {
				p.logger.Error("failed to record outbox failure",
					"outbox_event_id", event.ID.String(),
					"event_type", event.EventType,
					"error", recErr,
				)
			}
			continue
		}

		if err := p.store.MarkPublished(ctx, event.ID.String()); err != nil {
			p.logger.Error("failed to mark outbox event published",
				"outbox_event_id", event.ID.String(),
				"event_type", event.EventType,
				"error", err,
			)
			continue
		}
		published++
	}

	return published, nil
}

var errUnknownEventType = errors.New("unknown outbox event type")

func (p *Publisher) dispatchEvent(ctx context.Context, event repository.OutboxEvent) error {
	taskIDOpt := asynq.TaskID("outbox:" + event.ID.String())

	switch event.EventType {
	case jobs.TypeNotificationProcess:
		var payload jobs.ProcessNotificationPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("%w: %v", jobs.ErrInvalidPayload, err)
		}
		payload.OutboxEventID = event.ID.String()
		_, err := p.enqueuer.EnqueueNotificationProcess(ctx, payload, taskIDOpt)
		return ignoreDuplicateTaskErr(err)

	case jobs.TypeInvitationSend:
		var payload jobs.SendInvitationEmailPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("%w: %v", jobs.ErrInvalidPayload, err)
		}
		_, err := p.enqueuer.EnqueueInvitationSend(ctx, payload, taskIDOpt)
		return ignoreDuplicateTaskErr(err)

	case jobs.TypeEmailSend:
		var payload jobs.SendEmailPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("%w: %v", jobs.ErrInvalidPayload, err)
		}
		payload.OutboxEventID = event.ID.String()
		_, err := p.enqueuer.EnqueueEmailSend(ctx, payload, taskIDOpt)
		return ignoreDuplicateTaskErr(err)

	case jobs.TypeTaskDueReminder:
		var payload jobs.TaskDueReminderPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return fmt.Errorf("%w: %v", jobs.ErrInvalidPayload, err)
		}
		_, err := p.enqueuer.EnqueueTaskDueReminder(ctx, payload, taskIDOpt)
		return ignoreDuplicateTaskErr(err)

	default:
		return fmt.Errorf("%w: %s", errUnknownEventType, event.EventType)
	}
}

func ignoreDuplicateTaskErr(err error) error {
	if errors.Is(err, asynq.ErrTaskIDConflict) || errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	return err
}

func backoffDuration(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	shift := min(attempt, 6)
	delay := time.Duration(1<<shift) * 5 * time.Second
	if delay > maxBackoffDelay {
		return maxBackoffDelay
	}
	return delay
}

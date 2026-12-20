package reminder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	defaultBatchSize    = 50
	defaultPollInterval = 15 * time.Second
	defaultStaleTimeout = 5 * time.Minute
)

// Store defines the persistence operations required by the due-date reminder scheduler.
type Store interface {
	ClaimDueReminders(ctx context.Context, limit int) ([]repository.TaskReminder, error)
	RequeueReminder(ctx context.Context, reminderID, errMsg string) error
	ReclaimStaleQueuedReminders(ctx context.Context, staleAfter time.Duration) (int64, error)
}

// Config configures ReminderScheduler polling and stale-queue reclamation.
type Config struct {
	BatchSize    int
	PollInterval time.Duration
	StaleTimeout time.Duration
	Logger       *slog.Logger
}

// Scheduler periodically claims due reminders from PostgreSQL and enqueues Asynq jobs.
type Scheduler struct {
	store        Store
	enqueuer     jobs.Enqueuer
	batchSize    int
	pollInterval time.Duration
	staleTimeout time.Duration
	logger       *slog.Logger
}

// NewScheduler creates a database-backed reminder Scheduler.
func NewScheduler(store Store, enqueuer jobs.Enqueuer, cfg Config) (*Scheduler, error) {
	if store == nil {
		return nil, errors.New("reminder store is required")
	}
	if enqueuer == nil {
		return nil, errors.New("jobs enqueuer is required")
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

	return &Scheduler{
		store:        store,
		enqueuer:     enqueuer,
		batchSize:    batchSize,
		pollInterval: pollInterval,
		staleTimeout: staleTimeout,
		logger:       logger,
	}, nil
}

// Run polls and dispatches due reminders until ctx is canceled.
func (s *Scheduler) Run(ctx context.Context) error {
	s.logger.Info("reminder scheduler started",
		"poll_interval", s.pollInterval.String(),
		"batch_size", s.batchSize,
	)

	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		if _, err := s.ScheduleDueBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Error("reminder scheduler tick failed", "error", err)
		}

		select {
		case <-ctx.Done():
			s.logger.Info("reminder scheduler stopped")
			return nil
		case <-ticker.C:
		}
	}
}

// ScheduleDueBatch reclaims stale queued reminders, claims due pending reminders, and enqueues them.
func (s *Scheduler) ScheduleDueBatch(ctx context.Context) (int, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}

	if reclaimed, err := s.store.ReclaimStaleQueuedReminders(ctx, s.staleTimeout); err != nil {
		return 0, fmt.Errorf("reclaim stale queued reminders: %w", err)
	} else if reclaimed > 0 {
		s.logger.Warn("reclaimed stale queued reminders", "count", reclaimed)
	}

	dueReminders, err := s.store.ClaimDueReminders(ctx, s.batchSize)
	if err != nil {
		return 0, fmt.Errorf("claim due reminders: %w", err)
	}

	scheduled := 0
	for _, rem := range dueReminders {
		// Include ExpectedDueAt unix timestamp in TaskID so rescheduling a task's due date gets a fresh job ID.
		taskIDOpt := asynq.TaskID(fmt.Sprintf("reminder:%s:%d", rem.ID.String(), rem.ExpectedDueAt.Time.UTC().Unix()))
		_, err := s.enqueuer.EnqueueTaskDueReminder(ctx, jobs.TaskDueReminderPayload{
			ReminderID: rem.ID.String(),
		}, taskIDOpt)
		if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) && !errors.Is(err, asynq.ErrDuplicateTask) {
			s.logger.Error("failed to enqueue task due reminder",
				"reminder_id", rem.ID.String(),
				"task_id", rem.TaskID.String(),
				"organization_id", rem.OrganizationID.String(),
				"error", err,
			)
			if reqErr := s.store.RequeueReminder(ctx, rem.ID.String(), err.Error()); reqErr != nil {
				s.logger.Error("failed to requeue reminder after enqueue failure",
					"reminder_id", rem.ID.String(),
					"error", reqErr,
				)
			}
			continue
		}
		scheduled++
	}

	return scheduled, nil
}

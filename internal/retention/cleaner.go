package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	defaultInterval          = 1 * time.Hour
	defaultOutboxTTL         = 7 * 24 * time.Hour
	defaultTokenTTL          = 7 * 24 * time.Hour
	defaultReminderTTL       = 30 * 24 * time.Hour
	defaultBatchSize         = 500
	defaultMaxBatchesPerTick = 20
)

// OutboxCleaner deletes expired published outbox events.
type OutboxCleaner interface {
	PurgePublishedEvents(ctx context.Context, olderThan time.Duration, limit int) (int64, error)
}

// TokenCleaner deletes expired or revoked/used authentication tokens.
type TokenCleaner interface {
	PurgeExpiredTokens(ctx context.Context, olderThan time.Duration, limit int) (int64, error)
}

// ReminderCleaner deletes old sent/cancelled reminder rows.
type ReminderCleaner interface {
	PurgeCompletedReminders(ctx context.Context, olderThan time.Duration, limit int) (int64, error)
}

// MetricsRecorder tracks deleted rows per table.
type MetricsRecorder interface {
	AddRetentionPurged(table string, count int64)
}

// Stores groups optional persistence stores inspected during each retention sweep.
type Stores struct {
	Outbox        OutboxCleaner
	RefreshTokens TokenCleaner
	PasswordReset TokenCleaner
	Reminders     ReminderCleaner
}

// Config configures periodic retention execution and TTL windows.
type Config struct {
	Interval        time.Duration
	OutboxTTL       time.Duration
	TokenTTL        time.Duration
	ReminderTTL     time.Duration
	BatchSize       int
	MaxBatches      int
	Logger          *slog.Logger
	MetricsRecorder MetricsRecorder
}

// Summary reports the number of deleted records from a single cleanup sweep.
type Summary struct {
	OutboxEvents        int64
	RefreshTokens       int64
	PasswordResetTokens int64
	TaskReminders       int64
}

// Runner periodically prunes stale historical records from PostgreSQL.
type Runner struct {
	stores     Stores
	interval   time.Duration
	outboxTTL  time.Duration
	tokenTTL   time.Duration
	reminderTT time.Duration
	batchSize  int
	maxBatches int
	logger     *slog.Logger
	metrics    MetricsRecorder
}

// NewRunner constructs a retention Runner.
func NewRunner(stores Stores, cfg Config) (*Runner, error) {
	if stores.Outbox == nil && stores.RefreshTokens == nil && stores.PasswordReset == nil && stores.Reminders == nil {
		return nil, errors.New("at least one retention store is required")
	}

	interval := cfg.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	outboxTTL := cfg.OutboxTTL
	if outboxTTL <= 0 {
		outboxTTL = defaultOutboxTTL
	}
	tokenTTL := cfg.TokenTTL
	if tokenTTL <= 0 {
		tokenTTL = defaultTokenTTL
	}
	reminderTTL := cfg.ReminderTTL
	if reminderTTL <= 0 {
		reminderTTL = defaultReminderTTL
	}
	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}
	maxBatches := cfg.MaxBatches
	if maxBatches <= 0 {
		maxBatches = defaultMaxBatchesPerTick
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Runner{
		stores:     stores,
		interval:   interval,
		outboxTTL:  outboxTTL,
		tokenTTL:   tokenTTL,
		reminderTT: reminderTTL,
		batchSize:  batchSize,
		maxBatches: maxBatches,
		logger:     logger,
		metrics:    cfg.MetricsRecorder,
	}, nil
}

// Run executes retention sweeps on a periodic interval until ctx is canceled.
func (r *Runner) Run(ctx context.Context) error {
	r.logger.Info("retention runner started",
		"interval", r.interval.String(),
		"outbox_ttl", r.outboxTTL.String(),
		"token_ttl", r.tokenTTL.String(),
		"reminder_ttl", r.reminderTT.String(),
	)

	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		if _, err := r.RunOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.Error("retention sweep failed", "error", err)
		}

		select {
		case <-ctx.Done():
			r.logger.Info("retention runner stopped")
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce runs one batched cleanup pass across all configured retention stores.
func (r *Runner) RunOnce(ctx context.Context) (Summary, error) {
	if ctx.Err() != nil {
		return Summary{}, ctx.Err()
	}

	var summary Summary

	if r.stores.Outbox != nil {
		deleted, err := r.purgeBatches(ctx, "outbox_events", func(ctx context.Context, limit int) (int64, error) {
			return r.stores.Outbox.PurgePublishedEvents(ctx, r.outboxTTL, limit)
		})
		summary.OutboxEvents = deleted
		if err != nil {
			return summary, err
		}
	}

	if r.stores.RefreshTokens != nil {
		deleted, err := r.purgeBatches(ctx, "refresh_tokens", func(ctx context.Context, limit int) (int64, error) {
			return r.stores.RefreshTokens.PurgeExpiredTokens(ctx, r.tokenTTL, limit)
		})
		summary.RefreshTokens = deleted
		if err != nil {
			return summary, err
		}
	}

	if r.stores.PasswordReset != nil {
		deleted, err := r.purgeBatches(ctx, "password_reset_tokens", func(ctx context.Context, limit int) (int64, error) {
			return r.stores.PasswordReset.PurgeExpiredTokens(ctx, r.tokenTTL, limit)
		})
		summary.PasswordResetTokens = deleted
		if err != nil {
			return summary, err
		}
	}

	if r.stores.Reminders != nil {
		deleted, err := r.purgeBatches(ctx, "task_reminders", func(ctx context.Context, limit int) (int64, error) {
			return r.stores.Reminders.PurgeCompletedReminders(ctx, r.reminderTT, limit)
		})
		summary.TaskReminders = deleted
		if err != nil {
			return summary, err
		}
	}

	total := summary.OutboxEvents + summary.RefreshTokens + summary.PasswordResetTokens + summary.TaskReminders
	if total > 0 {
		r.logger.Info("retention sweep completed",
			"outbox_events_deleted", summary.OutboxEvents,
			"refresh_tokens_deleted", summary.RefreshTokens,
			"password_reset_tokens_deleted", summary.PasswordResetTokens,
			"task_reminders_deleted", summary.TaskReminders,
		)
	} else {
		r.logger.Debug("retention sweep completed with no stale rows")
	}

	return summary, nil
}

func (r *Runner) purgeBatches(
	ctx context.Context,
	table string,
	purgeFn func(ctx context.Context, limit int) (int64, error),
) (int64, error) {
	var totalDeleted int64
	for batch := 0; batch < r.maxBatches; batch++ {
		if ctx.Err() != nil {
			return totalDeleted, ctx.Err()
		}
		deleted, err := purgeFn(ctx, r.batchSize)
		if err != nil {
			return totalDeleted, fmt.Errorf("retention purge %s: %w", table, err)
		}
		if deleted > 0 {
			totalDeleted += deleted
			if r.metrics != nil {
				r.metrics.AddRetentionPurged(table, deleted)
			}
		}
		if deleted < int64(r.batchSize) {
			break
		}
	}
	return totalDeleted, nil
}

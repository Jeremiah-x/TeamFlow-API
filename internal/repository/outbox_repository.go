package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

const (
	OutboxStatusPending    = "pending"
	OutboxStatusProcessing = "processing"
	OutboxStatusPublished  = "published"
	OutboxStatusFailed     = "failed"
)

var ErrOutboxEventNotFound = errors.New("outbox event not found")

type OutboxRepository struct {
	pool *pgxpool.Pool
}

func NewOutboxRepository(pool *pgxpool.Pool) *OutboxRepository {
	return &OutboxRepository{pool: pool}
}

func scanOutboxEvent(row pgx.Row) (*OutboxEvent, error) {
	var e OutboxEvent
	err := row.Scan(
		&e.ID,
		&e.EventType,
		&e.AggregateType,
		&e.AggregateID,
		&e.OrganizationID,
		&e.Payload,
		&e.Status,
		&e.Attempts,
		&e.MaxAttempts,
		&e.AvailableAt,
		&e.LockedAt,
		&e.LockedBy,
		&e.CreatedAt,
		&e.PublishedAt,
		&e.LastError,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// EnqueueOutboxEvent inserts a pending event using the active transaction in ctx when present.
func (r *OutboxRepository) EnqueueOutboxEvent(ctx context.Context, event OutboxEvent) (*OutboxEvent, error) {
	payload := event.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}

	maxAttempts := event.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}

	const query = `
		INSERT INTO outbox_events (
			event_type,
			aggregate_type,
			aggregate_id,
			organization_id,
			payload,
			max_attempts
		)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)
		RETURNING
			id, event_type, aggregate_type, aggregate_id, organization_id,
			payload, status, attempts, max_attempts, available_at,
			locked_at, locked_by, created_at, published_at, last_error
	`

	db := database.Conn(ctx, r.pool)
	created, err := scanOutboxEvent(db.QueryRow(
		ctx,
		query,
		event.EventType,
		event.AggregateType,
		event.AggregateID,
		event.OrganizationID,
		string(payload),
		maxAttempts,
	))
	if err != nil {
		return nil, fmt.Errorf("enqueue outbox event: %w", err)
	}
	return created, nil
}

// ClaimPendingEvents atomically claims up to limit available pending events using FOR UPDATE SKIP LOCKED.
func (r *OutboxRepository) ClaimPendingEvents(ctx context.Context, lockerID string, limit int) ([]OutboxEvent, error) {
	if limit <= 0 {
		limit = 20
	}

	const query = `
		WITH candidates AS (
			SELECT id
			FROM outbox_events
			WHERE status = 'pending'
			  AND available_at <= NOW()
			ORDER BY available_at ASC, created_at ASC, id ASC
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		UPDATE outbox_events o
		SET status = 'processing',
			locked_at = NOW(),
			locked_by = $2
		FROM candidates c
		WHERE o.id = c.id
		RETURNING
			o.id, o.event_type, o.aggregate_type, o.aggregate_id, o.organization_id,
			o.payload, o.status, o.attempts, o.max_attempts, o.available_at,
			o.locked_at, o.locked_by, o.created_at, o.published_at, o.last_error
	`

	db := database.Conn(ctx, r.pool)
	rows, err := db.Query(ctx, query, limit, lockerID)
	if err != nil {
		return nil, fmt.Errorf("claim pending outbox events: %w", err)
	}
	defer rows.Close()

	events := make([]OutboxEvent, 0)
	for rows.Next() {
		event, err := scanOutboxEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan claimed outbox event: %w", err)
		}
		events = append(events, *event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed outbox events: %w", err)
	}
	return events, nil
}

// MarkPublished transitions a claimed outbox event to published.
func (r *OutboxRepository) MarkPublished(ctx context.Context, eventID string) error {
	const query = `
		UPDATE outbox_events
		SET status = 'published',
			published_at = NOW(),
			locked_at = NULL,
			locked_by = NULL,
			last_error = NULL
		WHERE id = $1
	`

	db := database.Conn(ctx, r.pool)
	tag, err := db.Exec(ctx, query, eventID)
	if err != nil {
		return fmt.Errorf("mark outbox event published: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrOutboxEventNotFound
	}
	return nil
}

// RecordFailure records a dispatch failure and either schedules a retry or marks the event failed.
func (r *OutboxRepository) RecordFailure(
	ctx context.Context,
	eventID string,
	errMsg string,
	retryDelay time.Duration,
	permanent bool,
) error {
	if retryDelay < 0 {
		retryDelay = 0
	}

	const query = `
		UPDATE outbox_events
		SET attempts = attempts + 1,
			status = CASE
				WHEN $4 OR (attempts + 1) >= max_attempts THEN 'failed'
				ELSE 'pending'
			END,
			available_at = CASE
				WHEN $4 OR (attempts + 1) >= max_attempts THEN available_at
				ELSE NOW() + ($3 * INTERVAL '1 millisecond')
			END,
			locked_at = NULL,
			locked_by = NULL,
			last_error = $2
		WHERE id = $1
	`

	db := database.Conn(ctx, r.pool)
	tag, err := db.Exec(ctx, query, eventID, errMsg, retryDelay.Milliseconds(), permanent)
	if err != nil {
		return fmt.Errorf("record outbox failure: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrOutboxEventNotFound
	}
	return nil
}

// ReclaimStaleEvents resets abandoned processing events whose lock has expired back to pending or failed.
func (r *OutboxRepository) ReclaimStaleEvents(ctx context.Context, staleAfter time.Duration) (int64, error) {
	if staleAfter <= 0 {
		staleAfter = 2 * time.Minute
	}

	const query = `
		UPDATE outbox_events
		SET attempts = attempts + 1,
			status = CASE
				WHEN (attempts + 1) >= max_attempts THEN 'failed'
				ELSE 'pending'
			END,
			available_at = NOW(),
			locked_at = NULL,
			locked_by = NULL,
			last_error = 'reclaimed stale processing lock'
		WHERE status = 'processing'
		  AND locked_at IS NOT NULL
		  AND locked_at <= NOW() - ($1 * INTERVAL '1 millisecond')
	`

	db := database.Conn(ctx, r.pool)
	tag, err := db.Exec(ctx, query, staleAfter.Milliseconds())
	if err != nil {
		return 0, fmt.Errorf("reclaim stale outbox events: %w", err)
	}
	return tag.RowsAffected(), nil
}

// PurgePublishedEvents deletes up to limit published outbox events older than olderThan.
func (r *OutboxRepository) PurgePublishedEvents(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	if olderThan <= 0 {
		return 0, errors.New("olderThan must be positive")
	}
	if limit <= 0 {
		limit = 500
	}

	const query = `
		WITH stale AS (
			SELECT id
			FROM outbox_events
			WHERE status = 'published'
			  AND published_at IS NOT NULL
			  AND published_at < NOW() - ($1 * INTERVAL '1 millisecond')
			ORDER BY published_at ASC
			LIMIT $2
		)
		DELETE FROM outbox_events o
		USING stale s
		WHERE o.id = s.id
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, olderThan.Milliseconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("purge published outbox events: %w", err)
	}
	return tag.RowsAffected(), nil
}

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

var ErrReminderNotFound = errors.New("task reminder not found")

type ReminderRepository struct {
	pool *pgxpool.Pool
}

func NewReminderRepository(pool *pgxpool.Pool) *ReminderRepository {
	return &ReminderRepository{pool: pool}
}

func scanTaskReminder(row pgx.Row) (*TaskReminder, error) {
	var rem TaskReminder
	err := row.Scan(
		&rem.ID,
		&rem.OrganizationID,
		&rem.TaskID,
		&rem.UserID,
		&rem.ReminderType,
		&rem.ScheduledAt,
		&rem.ExpectedDueAt,
		&rem.Status,
		&rem.QueuedAt,
		&rem.SentAt,
		&rem.LastError,
		&rem.CreatedAt,
		&rem.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &rem, nil
}

const reminderSelectColumns = `
	id, organization_id, task_id, user_id, reminder_type,
	scheduled_at, expected_due_at, status, queued_at, sent_at,
	last_error, created_at, updated_at
`

// UpsertTaskReminder inserts or reschedules a reminder for (task_id, user_id, reminder_type).
func (r *ReminderRepository) UpsertTaskReminder(ctx context.Context, rem TaskReminder) (*TaskReminder, error) {
	reminderType := rem.ReminderType
	if reminderType == "" {
		reminderType = ReminderTypeDue24h
	}

	const query = `
		INSERT INTO task_reminders (
			organization_id,
			task_id,
			user_id,
			reminder_type,
			scheduled_at,
			expected_due_at,
			status
		)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending')
		ON CONFLICT (task_id, user_id, reminder_type)
		DO UPDATE SET
			scheduled_at = EXCLUDED.scheduled_at,
			expected_due_at = EXCLUDED.expected_due_at,
			status = CASE
				WHEN task_reminders.status = 'sent'
				 AND task_reminders.expected_due_at = EXCLUDED.expected_due_at
				THEN 'sent'
				ELSE 'pending'
			END,
			queued_at = CASE
				WHEN task_reminders.status = 'sent'
				 AND task_reminders.expected_due_at = EXCLUDED.expected_due_at
				THEN task_reminders.queued_at
				ELSE NULL
			END,
			sent_at = CASE
				WHEN task_reminders.status = 'sent'
				 AND task_reminders.expected_due_at = EXCLUDED.expected_due_at
				THEN task_reminders.sent_at
				ELSE NULL
			END,
			last_error = CASE
				WHEN task_reminders.status = 'sent'
				 AND task_reminders.expected_due_at = EXCLUDED.expected_due_at
				THEN task_reminders.last_error
				ELSE NULL
			END,
			updated_at = NOW()
		RETURNING ` + reminderSelectColumns

	db := database.Conn(ctx, r.pool)
	saved, err := scanTaskReminder(db.QueryRow(
		ctx,
		query,
		rem.OrganizationID,
		rem.TaskID,
		rem.UserID,
		reminderType,
		rem.ScheduledAt,
		rem.ExpectedDueAt,
	))
	if err != nil {
		return nil, fmt.Errorf("upsert task reminder: %w", err)
	}
	return saved, nil
}

// CancelTaskReminders cancels all pending/queued reminders for the given task.
func (r *ReminderRepository) CancelTaskReminders(ctx context.Context, organizationID, taskID string) error {
	const query = `
		UPDATE task_reminders
		SET status = 'cancelled',
			updated_at = NOW()
		WHERE organization_id = $1
		  AND task_id = $2
		  AND status IN ('pending', 'queued')
	`

	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, organizationID, taskID); err != nil {
		return fmt.Errorf("cancel task reminders: %w", err)
	}
	return nil
}

// CancelTaskRemindersExceptUser cancels pending/queued reminders for other recipients when a task assignee changes.
func (r *ReminderRepository) CancelTaskRemindersExceptUser(
	ctx context.Context,
	organizationID, taskID, keepUserID, reminderType string,
) error {
	const query = `
		UPDATE task_reminders
		SET status = 'cancelled',
			updated_at = NOW()
		WHERE organization_id = $1
		  AND task_id = $2
		  AND (user_id <> $3 OR reminder_type <> $4)
		  AND status IN ('pending', 'queued')
	`

	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, organizationID, taskID, keepUserID, reminderType); err != nil {
		return fmt.Errorf("cancel prior task reminders: %w", err)
	}
	return nil
}

// ClaimDueReminders atomically claims eligible due reminders using FOR UPDATE SKIP LOCKED.
func (r *ReminderRepository) ClaimDueReminders(ctx context.Context, limit int) ([]TaskReminder, error) {
	if limit <= 0 {
		limit = 50
	}

	const query = `
		WITH due AS (
			SELECT r.id
			FROM task_reminders r
			INNER JOIN tasks t ON t.id = r.task_id AND t.organization_id = r.organization_id
			WHERE r.status = 'pending'
			  AND r.scheduled_at <= NOW()
			  AND t.status NOT IN ('completed', 'cancelled')
			  AND t.due_date IS NOT NULL
			  AND t.assignee_id = r.user_id
			ORDER BY r.scheduled_at ASC, r.id ASC
			FOR UPDATE OF r SKIP LOCKED
			LIMIT $1
		)
		UPDATE task_reminders r
		SET status = 'queued',
			queued_at = NOW(),
			updated_at = NOW()
		FROM due
		WHERE r.id = due.id
		RETURNING
			r.id, r.organization_id, r.task_id, r.user_id, r.reminder_type,
			r.scheduled_at, r.expected_due_at, r.status, r.queued_at, r.sent_at,
			r.last_error, r.created_at, r.updated_at
	`

	db := database.Conn(ctx, r.pool)
	rows, err := db.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("claim due reminders: %w", err)
	}
	defer rows.Close()

	reminders := make([]TaskReminder, 0)
	for rows.Next() {
		rem, err := scanTaskReminder(rows)
		if err != nil {
			return nil, fmt.Errorf("scan claimed reminder: %w", err)
		}
		reminders = append(reminders, *rem)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed reminders: %w", err)
	}
	return reminders, nil
}

// RequeueReminder restores a reminder back to pending when enqueueing to Redis fails.
func (r *ReminderRepository) RequeueReminder(ctx context.Context, reminderID, errMsg string) error {
	const query = `
		UPDATE task_reminders
		SET status = 'pending',
			queued_at = NULL,
			last_error = NULLIF($2, ''),
			updated_at = NOW()
		WHERE id = $1
		  AND status = 'queued'
	`

	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, reminderID, errMsg); err != nil {
		return fmt.Errorf("requeue reminder: %w", err)
	}
	return nil
}

// ReclaimStaleQueuedReminders resets reminders stuck in queued state past staleAfter back to pending.
func (r *ReminderRepository) ReclaimStaleQueuedReminders(ctx context.Context, staleAfter time.Duration) (int64, error) {
	if staleAfter <= 0 {
		staleAfter = 5 * time.Minute
	}

	const query = `
		UPDATE task_reminders
		SET status = 'pending',
			queued_at = NULL,
			last_error = 'reclaimed stale queued reminder',
			updated_at = NOW()
		WHERE status = 'queued'
		  AND queued_at IS NOT NULL
		  AND queued_at <= NOW() - ($1 * INTERVAL '1 millisecond')
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, staleAfter.Milliseconds())
	if err != nil {
		return 0, fmt.Errorf("reclaim stale queued reminders: %w", err)
	}
	return tag.RowsAffected(), nil
}

// GetReminderDeliveryContext loads the reminder along with live task, organization, and recipient state.
func (r *ReminderRepository) GetReminderDeliveryContext(ctx context.Context, reminderID string) (*ReminderDeliveryContext, error) {
	const query = `
		SELECT
			r.id, r.organization_id, r.task_id, r.user_id, r.reminder_type,
			r.scheduled_at, r.expected_due_at, r.status, r.queued_at, r.sent_at,
			r.last_error, r.created_at, r.updated_at,
			(t.id IS NOT NULL) AS task_exists,
			COALESCE(t.title, ''),
			COALESCE(t.status, ''),
			t.assignee_id,
			t.due_date,
			COALESCE(o.organization_name, ''),
			COALESCE(u.email, ''),
			COALESCE(u.full_name, ''),
			EXISTS (
				SELECT 1
				FROM organization_members m
				WHERE m.organization_id = r.organization_id
				  AND m.user_id = r.user_id
			) AS is_org_member
		FROM task_reminders r
		LEFT JOIN tasks t ON t.id = r.task_id AND t.organization_id = r.organization_id
		LEFT JOIN organizations o ON o.id = r.organization_id
		LEFT JOIN users u ON u.id = r.user_id
		WHERE r.id = $1
	`

	var out ReminderDeliveryContext
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, reminderID).Scan(
		&out.Reminder.ID,
		&out.Reminder.OrganizationID,
		&out.Reminder.TaskID,
		&out.Reminder.UserID,
		&out.Reminder.ReminderType,
		&out.Reminder.ScheduledAt,
		&out.Reminder.ExpectedDueAt,
		&out.Reminder.Status,
		&out.Reminder.QueuedAt,
		&out.Reminder.SentAt,
		&out.Reminder.LastError,
		&out.Reminder.CreatedAt,
		&out.Reminder.UpdatedAt,
		&out.TaskExists,
		&out.TaskTitle,
		&out.TaskStatus,
		&out.TaskAssigneeID,
		&out.TaskDueDate,
		&out.OrganizationName,
		&out.RecipientEmail,
		&out.RecipientName,
		&out.IsOrgMember,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReminderNotFound
		}
		return nil, fmt.Errorf("get reminder delivery context: %w", err)
	}
	return &out, nil
}

// MarkReminderSent records successful reminder delivery.
func (r *ReminderRepository) MarkReminderSent(ctx context.Context, reminderID string) error {
	const query = `
		UPDATE task_reminders
		SET status = 'sent',
			sent_at = NOW(),
			last_error = NULL,
			updated_at = NOW()
		WHERE id = $1
	`
	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, reminderID)
	if err != nil {
		return fmt.Errorf("mark reminder sent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrReminderNotFound
	}
	return nil
}

// MarkReminderCancelled cancels an outstanding reminder when task eligibility changes.
func (r *ReminderRepository) MarkReminderCancelled(ctx context.Context, reminderID, reason string) error {
	const query = `
		UPDATE task_reminders
		SET status = 'cancelled',
			last_error = NULLIF($2, ''),
			updated_at = NOW()
		WHERE id = $1
		  AND status <> 'sent'
	`
	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, reminderID, reason); err != nil {
		return fmt.Errorf("mark reminder cancelled: %w", err)
	}
	return nil
}

// MarkReminderFailed marks a reminder permanently failed after a non-retryable error.
func (r *ReminderRepository) MarkReminderFailed(ctx context.Context, reminderID, errMsg string) error {
	const query = `
		UPDATE task_reminders
		SET status = 'failed',
			last_error = $2,
			updated_at = NOW()
		WHERE id = $1
		  AND status <> 'sent'
	`
	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, reminderID, errMsg); err != nil {
		return fmt.Errorf("mark reminder failed: %w", err)
	}
	return nil
}

// RecordReminderAttemptError stores the last temporary delivery failure while preserving retry eligibility.
func (r *ReminderRepository) RecordReminderAttemptError(ctx context.Context, reminderID, errMsg string) error {
	const query = `
		UPDATE task_reminders
		SET last_error = $2,
			updated_at = NOW()
		WHERE id = $1
	`
	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, reminderID, errMsg); err != nil {
		return fmt.Errorf("record reminder attempt error: %w", err)
	}
	return nil
}

// PurgeCompletedReminders deletes up to limit sent or cancelled reminders older than olderThan.
func (r *ReminderRepository) PurgeCompletedReminders(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	if olderThan <= 0 {
		return 0, errors.New("olderThan must be positive")
	}
	if limit <= 0 {
		limit = 500
	}

	const query = `
		WITH stale AS (
			SELECT id
			FROM task_reminders
			WHERE status IN ('sent', 'cancelled')
			  AND updated_at < NOW() - ($1 * INTERVAL '1 millisecond')
			ORDER BY updated_at ASC
			LIMIT $2
		)
		DELETE FROM task_reminders r
		USING stale s
		WHERE r.id = s.id
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, olderThan.Milliseconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("purge completed task reminders: %w", err)
	}
	return tag.RowsAffected(), nil
}

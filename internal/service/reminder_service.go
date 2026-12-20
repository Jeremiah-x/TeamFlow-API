package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const DefaultReminderLeadTime = 24 * time.Hour

// ReminderRepository defines persistence operations for task due-date reminders.
type ReminderRepository interface {
	UpsertTaskReminder(ctx context.Context, rem repository.TaskReminder) (*repository.TaskReminder, error)
	CancelTaskReminders(ctx context.Context, organizationID, taskID string) error
	CancelTaskRemindersExceptUser(ctx context.Context, organizationID, taskID, keepUserID, reminderType string) error
	GetReminderDeliveryContext(ctx context.Context, reminderID string) (*repository.ReminderDeliveryContext, error)
	MarkReminderSent(ctx context.Context, reminderID string) error
	MarkReminderCancelled(ctx context.Context, reminderID, reason string) error
	MarkReminderFailed(ctx context.Context, reminderID, errMsg string) error
	RecordReminderAttemptError(ctx context.Context, reminderID, errMsg string) error
}

// ReminderNotificationWriter persists an in-app notification when a due reminder fires.
type ReminderNotificationWriter interface {
	CreateNotification(ctx context.Context, notif repository.Notification) (*repository.Notification, error)
}

// ReminderService manages task due-date reminder scheduling and delivery.
type ReminderService struct {
	repo          ReminderRepository
	notifWriter   ReminderNotificationWriter
	emailProvider email.Provider
	emailFrom     string
	leadTime      time.Duration
	nowFn         func() time.Time
}

// NewReminderService creates a ReminderService with a 24-hour reminder policy.
func NewReminderService(repo ReminderRepository) *ReminderService {
	return &ReminderService{
		repo:      repo,
		emailFrom: "onboarding@resend.dev",
		leadTime:  DefaultReminderLeadTime,
		nowFn:     func() time.Time { return time.Now().UTC() },
	}
}

// WithEmail configures email delivery for due-date reminders.
func (s *ReminderService) WithEmail(provider email.Provider, emailFrom string) *ReminderService {
	s.emailProvider = provider
	if strings.TrimSpace(emailFrom) != "" {
		s.emailFrom = strings.TrimSpace(emailFrom)
	}
	return s
}

// WithNotifications configures in-app notification creation alongside reminder emails.
func (s *ReminderService) WithNotifications(writer ReminderNotificationWriter) *ReminderService {
	s.notifWriter = writer
	return s
}

// SyncForTask schedules, reschedules, or cancels reminders in PostgreSQL for a created or updated task.
func (s *ReminderService) SyncForTask(ctx context.Context, task *repository.Task) error {
	if s == nil || s.repo == nil || task == nil {
		return nil
	}

	orgIDStr := task.OrganizationID.String()
	taskIDStr := task.ID.String()

	if task.Status == "completed" || task.Status == "cancelled" || !task.DueDate.Valid || !task.AssigneeID.Valid {
		return s.repo.CancelTaskReminders(ctx, orgIDStr, taskIDStr)
	}

	dueUTC := task.DueDate.Time.UTC()
	if !dueUTC.After(s.nowFn()) {
		return s.repo.CancelTaskReminders(ctx, orgIDStr, taskIDStr)
	}

	// Cancel any prior pending/queued reminder belonging to a different assignee on this task.
	if err := s.repo.CancelTaskRemindersExceptUser(
		ctx,
		orgIDStr,
		taskIDStr,
		task.AssigneeID.String(),
		repository.ReminderTypeDue24h,
	); err != nil {
		return err
	}

	scheduledAt := dueUTC.Add(-s.leadTime)
	_, err := s.repo.UpsertTaskReminder(ctx, repository.TaskReminder{
		OrganizationID: task.OrganizationID,
		TaskID:         task.ID,
		UserID:         task.AssigneeID,
		ReminderType:   repository.ReminderTypeDue24h,
		ScheduledAt:    pgtype.Timestamptz{Time: scheduledAt, Valid: true},
		ExpectedDueAt:  pgtype.Timestamptz{Time: dueUTC, Valid: true},
	})
	return err
}

// CancelForTask cancels any outstanding reminders when a task is deleted.
func (s *ReminderService) CancelForTask(ctx context.Context, organizationID, taskID string) error {
	if s == nil || s.repo == nil {
		return nil
	}
	return s.repo.CancelTaskReminders(ctx, organizationID, taskID)
}

// ProcessTaskDueReminder re-validates task state in PostgreSQL, delivers the reminder, and updates business status.
func (s *ReminderService) ProcessTaskDueReminder(ctx context.Context, payload jobs.TaskDueReminderPayload) error {
	remUUID, err := parseUUIDString(payload.ReminderID, ErrInvalidTaskID)
	if err != nil {
		return fmt.Errorf("%w: invalid reminder_id: %v", asynq.SkipRetry, err)
	}

	dctx, err := s.repo.GetReminderDeliveryContext(ctx, remUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrReminderNotFound) {
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		return fmt.Errorf("load reminder delivery context: %w", err)
	}

	rem := dctx.Reminder
	if rem.Status == repository.ReminderStatusSent {
		return nil
	}
	if rem.Status == repository.ReminderStatusCancelled {
		return fmt.Errorf("%w: reminder cancelled", asynq.SkipRetry)
	}

	if reason, eligible := checkReminderEligibility(dctx); !eligible {
		_ = s.repo.MarkReminderCancelled(ctx, rem.ID.String(), reason)
		return fmt.Errorf("%w: %s", asynq.SkipRetry, reason)
	}

	if s.emailProvider == nil {
		_ = s.repo.MarkReminderFailed(ctx, rem.ID.String(), "email provider is not configured")
		return fmt.Errorf("%w: email provider is not configured", asynq.SkipRetry)
	}

	htmlBody, textBody, err := email.RenderTaskReminderEmail(dctx.OrganizationName, dctx.TaskTitle, dctx.TaskDueDate.Time)
	if err != nil {
		_ = s.repo.MarkReminderFailed(ctx, rem.ID.String(), err.Error())
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}

	if _, err := s.emailProvider.Send(ctx, email.Message{
		From:           s.emailFrom,
		To:             dctx.RecipientEmail,
		Subject:        fmt.Sprintf("Reminder: task %q is due soon", dctx.TaskTitle),
		HTML:           htmlBody,
		Text:           textBody,
		IdempotencyKey: fmt.Sprintf("task-reminder:%s:%d", rem.ID.String(), rem.ExpectedDueAt.Time.UTC().Unix()),
	}); err != nil {
		if email.IsPermanent(err) {
			_ = s.repo.MarkReminderFailed(ctx, rem.ID.String(), err.Error())
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		_ = s.repo.RecordReminderAttemptError(ctx, rem.ID.String(), err.Error())
		return fmt.Errorf("send task due reminder email: %w", err)
	}

	if err := s.repo.MarkReminderSent(ctx, rem.ID.String()); err != nil {
		return fmt.Errorf("mark reminder sent: %w", err)
	}

	// Best-effort / idempotent in-app notification using reminder ID as source_event_id.
	if s.notifWriter != nil {
		dataBytes, _ := json.Marshal(map[string]any{
			"entity_id": rem.TaskID.String(),
			"due_date":  dctx.TaskDueDate.Time.UTC().Format(time.RFC3339),
		})
		_, _ = s.notifWriter.CreateNotification(ctx, repository.Notification{
			OrganizationID: rem.OrganizationID,
			UserID:         rem.UserID,
			SourceEventID:  rem.ID,
			Type:           "task.due_reminder",
			Title:          "Task due soon",
			Body:           fmt.Sprintf("Task %q is due on %s", dctx.TaskTitle, dctx.TaskDueDate.Time.UTC().Format("2006-01-02 15:04 UTC")),
			Data:           dataBytes,
		})
	}

	return nil
}

func checkReminderEligibility(dctx *repository.ReminderDeliveryContext) (string, bool) {
	if !dctx.TaskExists {
		return "task no longer exists", false
	}
	if dctx.TaskStatus == "completed" || dctx.TaskStatus == "cancelled" {
		return fmt.Sprintf("task is already %s", dctx.TaskStatus), false
	}
	if !dctx.TaskDueDate.Valid {
		return "task due date was removed", false
	}
	if !dctx.TaskDueDate.Time.UTC().Truncate(time.Microsecond).Equal(dctx.Reminder.ExpectedDueAt.Time.UTC().Truncate(time.Microsecond)) {
		return "task due date changed after reminder was scheduled", false
	}
	if !dctx.TaskAssigneeID.Valid || dctx.TaskAssigneeID != dctx.Reminder.UserID {
		return "task assignee changed", false
	}
	if !dctx.IsOrgMember || strings.TrimSpace(dctx.RecipientEmail) == "" {
		return "recipient is no longer an eligible organization member", false
	}
	return "", true
}

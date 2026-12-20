package handlers

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// NotificationProcessor persists or delivers in-app notifications from queued events.
type NotificationProcessor interface {
	ProcessNotification(ctx context.Context, payload jobs.ProcessNotificationPayload) error
}

// NotificationHandler handles jobs of type notification:process.
type NotificationHandler struct {
	processor NotificationProcessor
	logger    *slog.Logger
}

// NewNotificationHandler creates a NotificationHandler.
func NewNotificationHandler(processor NotificationProcessor, logger *slog.Logger) *NotificationHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &NotificationHandler{
		processor: processor,
		logger:    logger,
	}
}

// ProcessTask decodes and processes a notification:process Asynq task.
func (h *NotificationHandler) ProcessTask(ctx context.Context, task *asynq.Task) error {
	payload, err := jobs.DecodePayload[jobs.ProcessNotificationPayload](task.Payload())
	if err != nil {
		return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
	}

	taskID, _ := asynq.GetTaskID(ctx)
	attempt, _ := asynq.GetRetryCount(ctx)
	if h.processor == nil {
		h.logger.Info("notification job received without configured processor",
			"job_type", task.Type(),
			"job_id", taskID,
			"attempt", attempt+1,
			"organization_id", payload.OrganizationID,
			"user_id", payload.UserID,
			"notification_type", payload.Type,
		)
		return nil
	}

	return h.processor.ProcessNotification(ctx, payload)
}

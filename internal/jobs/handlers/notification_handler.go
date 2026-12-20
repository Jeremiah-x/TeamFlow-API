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
		return runWithObservability(ctx, h.logger, task, "", "", func() error {
			return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
		})
	}

	recordID := payload.EntityID
	if recordID == "" {
		recordID = payload.OutboxEventID
	}

	if h.processor == nil {
		return runWithObservability(ctx, h.logger, task, recordID, payload.OrganizationID, func() error {
			return nil
		})
	}

	return runWithObservability(ctx, h.logger, task, recordID, payload.OrganizationID, func() error {
		return h.processor.ProcessNotification(ctx, payload)
	})
}

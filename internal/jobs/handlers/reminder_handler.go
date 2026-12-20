package handlers

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// ReminderProcessor executes due-date reminder deliveries after re-checking task eligibility.
type ReminderProcessor interface {
	ProcessTaskDueReminder(ctx context.Context, payload jobs.TaskDueReminderPayload) error
}

// ReminderHandler handles jobs of type task:due_reminder.
type ReminderHandler struct {
	processor ReminderProcessor
	logger    *slog.Logger
}

// NewReminderHandler creates a ReminderHandler.
func NewReminderHandler(processor ReminderProcessor, logger *slog.Logger) *ReminderHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &ReminderHandler{
		processor: processor,
		logger:    logger,
	}
}

// ProcessTask decodes and processes a task:due_reminder Asynq task.
func (h *ReminderHandler) ProcessTask(ctx context.Context, task *asynq.Task) error {
	payload, err := jobs.DecodePayload[jobs.TaskDueReminderPayload](task.Payload())
	if err != nil {
		return runWithObservability(ctx, h.logger, task, "", "", func() error {
			return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
		})
	}

	if h.processor == nil {
		return runWithObservability(ctx, h.logger, task, payload.ReminderID, "", func() error {
			return nil
		})
	}

	return runWithObservability(ctx, h.logger, task, payload.ReminderID, "", func() error {
		return h.processor.ProcessTaskDueReminder(ctx, payload)
	})
}

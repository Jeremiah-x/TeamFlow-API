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
		return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
	}

	taskID, _ := asynq.GetTaskID(ctx)
	attempt, _ := asynq.GetRetryCount(ctx)
	if h.processor == nil {
		h.logger.Info("task reminder job received without configured processor",
			"job_type", task.Type(),
			"job_id", taskID,
			"attempt", attempt+1,
			"reminder_id", payload.ReminderID,
		)
		return nil
	}

	return h.processor.ProcessTaskDueReminder(ctx, payload)
}

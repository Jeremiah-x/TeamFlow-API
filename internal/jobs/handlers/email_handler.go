package handlers

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// EmailProcessor delivers transactional email messages for generic email jobs.
type EmailProcessor interface {
	ProcessEmailSend(ctx context.Context, payload jobs.SendEmailPayload) error
}

// EmailHandler handles jobs of type email:send.
type EmailHandler struct {
	processor EmailProcessor
	logger    *slog.Logger
}

// NewEmailHandler creates an EmailHandler.
func NewEmailHandler(processor EmailProcessor, logger *slog.Logger) *EmailHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &EmailHandler{
		processor: processor,
		logger:    logger,
	}
}

// ProcessTask decodes and processes an email:send Asynq task.
func (h *EmailHandler) ProcessTask(ctx context.Context, task *asynq.Task) error {
	payload, err := jobs.DecodePayload[jobs.SendEmailPayload](task.Payload())
	if err != nil {
		return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
	}

	taskID, _ := asynq.GetTaskID(ctx)
	attempt, _ := asynq.GetRetryCount(ctx)
	if h.processor == nil {
		h.logger.Info("email job received without configured processor",
			"job_type", task.Type(),
			"job_id", taskID,
			"attempt", attempt+1,
			"outbox_event_id", payload.OutboxEventID,
		)
		return nil
	}

	return h.processor.ProcessEmailSend(ctx, payload)
}

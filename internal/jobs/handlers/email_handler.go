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
		return runWithObservability(ctx, h.logger, task, "", "", func() error {
			return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
		})
	}

	if h.processor == nil {
		return runWithObservability(ctx, h.logger, task, payload.OutboxEventID, "", func() error {
			return nil
		})
	}

	return runWithObservability(ctx, h.logger, task, payload.OutboxEventID, "", func() error {
		return h.processor.ProcessEmailSend(ctx, payload)
	})
}

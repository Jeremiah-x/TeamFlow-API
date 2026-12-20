package handlers

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// InvitationProcessor handles sending organization invitation emails.
type InvitationProcessor interface {
	ProcessInvitationSend(ctx context.Context, payload jobs.SendInvitationEmailPayload) error
}

// InvitationHandler handles jobs of type invitation:send.
type InvitationHandler struct {
	processor InvitationProcessor
	logger    *slog.Logger
}

// NewInvitationHandler creates an InvitationHandler.
func NewInvitationHandler(processor InvitationProcessor, logger *slog.Logger) *InvitationHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &InvitationHandler{
		processor: processor,
		logger:    logger,
	}
}

// ProcessTask decodes and processes an invitation:send Asynq task.
func (h *InvitationHandler) ProcessTask(ctx context.Context, task *asynq.Task) error {
	payload, err := jobs.DecodePayload[jobs.SendInvitationEmailPayload](task.Payload())
	if err != nil {
		return runWithObservability(ctx, h.logger, task, "", "", func() error {
			return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
		})
	}

	if h.processor == nil {
		return runWithObservability(ctx, h.logger, task, payload.InvitationID, "", func() error {
			return nil
		})
	}

	return runWithObservability(ctx, h.logger, task, payload.InvitationID, "", func() error {
		return h.processor.ProcessInvitationSend(ctx, payload)
	})
}

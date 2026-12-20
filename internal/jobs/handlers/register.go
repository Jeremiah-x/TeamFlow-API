package handlers

import (
	"context"
	"log/slog"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// Dependencies wires domain processors into the centralized Asynq job handlers.
type Dependencies struct {
	EmailProcessor        EmailProcessor
	NotificationProcessor NotificationProcessor
	InvitationProcessor   InvitationProcessor
	ReminderProcessor     ReminderProcessor
	Logger                *slog.Logger
}

// Register creates a ServeMux with all TeamFlow background job handlers mounted.
func Register(deps Dependencies) *asynq.ServeMux {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	mux := asynq.NewServeMux()
	mux.Handle(jobs.TypeEmailSend, NewEmailHandler(deps.EmailProcessor, logger))
	mux.Handle(jobs.TypeNotificationProcess, NewNotificationHandler(deps.NotificationProcessor, logger))
	mux.Handle(jobs.TypeInvitationSend, NewInvitationHandler(deps.InvitationProcessor, logger))
	mux.Handle(jobs.TypeTaskDueReminder, NewReminderHandler(deps.ReminderProcessor, logger))
	return mux
}

func runWithObservability(
	ctx context.Context,
	logger *slog.Logger,
	task *asynq.Task,
	recordID string,
	organizationID string,
	fn func() error,
) error {
	taskID, _ := asynq.GetTaskID(ctx)
	retried, _ := asynq.GetRetryCount(ctx)
	attempt := retried + 1

	err := fn()
	if err != nil {
		logger.Error("background job handler failed",
			"job_type", task.Type(),
			"job_id", taskID,
			"record_id", recordID,
			"organization_id", organizationID,
			"attempt", attempt,
			"error_classification", jobs.ClassifyError(err),
			"error", err,
		)
		return err
	}

	logger.Info("background job completed",
		"job_type", task.Type(),
		"job_id", taskID,
		"record_id", recordID,
		"organization_id", organizationID,
		"attempt", attempt,
	)
	return nil
}

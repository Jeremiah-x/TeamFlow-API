package handlers

import (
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

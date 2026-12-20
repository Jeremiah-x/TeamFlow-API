package jobs

// Centralized Asynq job type identifiers.
const (
	TypeEmailSend           = "email:send"
	TypeNotificationProcess = "notification:process"
	TypeInvitationSend      = "invitation:send"
	TypeTaskDueReminder     = "task:due_reminder"
)

// Queue priority names configured on the Asynq server.
const (
	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueLow      = "low"
)

// DefaultQueueWeights defines relative Asynq queue priorities (critical > default > low).
var DefaultQueueWeights = map[string]int{
	QueueCritical: 6,
	QueueDefault:  3,
	QueueLow:      1,
}

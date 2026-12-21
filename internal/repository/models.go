package repository

import "github.com/jackc/pgx/v5/pgtype"

type User struct {
	ID           pgtype.UUID
	Email        string
	PasswordHash string
	FullName     string
	CreatedAt    pgtype.Timestamptz
	UpdatedAt    pgtype.Timestamptz
}

type Project struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	Name           string
	Description    string
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}

type Organization struct {
	ID        pgtype.UUID
	Name      string
	Slug      string
	CreatedAt pgtype.Timestamptz
	UpdatedAt pgtype.Timestamptz
}

type OrganizationMember struct {
	OrganizationID pgtype.UUID
	UserID         pgtype.UUID
	Email          string
	FullName       string
	Role           string
	JoinedAt       pgtype.Timestamptz
}

const (
	InvitationDeliveryPending    = "pending"
	InvitationDeliveryProcessing = "processing"
	InvitationDeliverySent       = "sent"
	InvitationDeliveryFailed     = "failed"
)

type OrganizationInvitation struct {
	ID                  pgtype.UUID
	OrganizationID      pgtype.UUID
	OrganizationName    string
	Email               string
	Role                string
	TokenHash           string
	InvitedBy           pgtype.UUID
	ExpiresAt           pgtype.Timestamptz
	AcceptedAt          pgtype.Timestamptz
	RevokedAt           pgtype.Timestamptz
	DeliveryStatus      string
	ProviderMessageID   pgtype.Text
	DeliveryError       pgtype.Text
	DeliveryAttemptedAt pgtype.Timestamptz
	DeliveredAt         pgtype.Timestamptz
	CreatedAt           pgtype.Timestamptz
	UpdatedAt           pgtype.Timestamptz
}

type TaskComment struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	TaskID         pgtype.UUID
	UserID         pgtype.UUID
	AuthorName     string
	Content        string
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}

type OrganizationActivity struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	ActorID        pgtype.UUID
	ActorName      string
	EntityType     string
	EntityID       pgtype.UUID
	Action         string
	Metadata       []byte
	CreatedAt      pgtype.Timestamptz
}

type RefreshToken struct {
	ID         pgtype.UUID
	UserID     pgtype.UUID
	TokenHash  string
	ExpiresAt  pgtype.Timestamptz
	RevokedAt  pgtype.Timestamptz
	ReplacedBy pgtype.UUID
	CreatedAt  pgtype.Timestamptz
}

type PasswordResetToken struct {
	ID        pgtype.UUID
	UserID    pgtype.UUID
	TokenHash string
	ExpiresAt pgtype.Timestamptz
	UsedAt    pgtype.Timestamptz
	CreatedAt pgtype.Timestamptz
}

type ProjectMetrics struct {
	Total  int
	Active int
}

type TaskStatusMetrics struct {
	Todo       int
	InProgress int
	InReview   int
	Completed  int
	Cancelled  int
}

type TaskPriorityMetrics struct {
	Low    int
	Medium int
	High   int
	Urgent int
}

type TaskMetrics struct {
	Total      int
	Overdue    int
	DueToday   int
	ByStatus   TaskStatusMetrics
	ByPriority TaskPriorityMetrics
}

type TeamMetrics struct {
	TotalMembers int
}

type OrganizationDashboardMetrics struct {
	Projects ProjectMetrics
	Tasks    TaskMetrics
	Team     TeamMetrics
}

type OutboxEvent struct {
	ID             pgtype.UUID
	EventType      string
	AggregateType  string
	AggregateID    pgtype.UUID
	OrganizationID pgtype.UUID
	Payload        []byte
	Status         string
	Attempts       int
	MaxAttempts    int
	AvailableAt    pgtype.Timestamptz
	LockedAt       pgtype.Timestamptz
	LockedBy       pgtype.Text
	CreatedAt      pgtype.Timestamptz
	PublishedAt    pgtype.Timestamptz
	LastError      pgtype.Text
}

type Notification struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	UserID         pgtype.UUID
	SourceEventID  pgtype.UUID
	Type           string
	Title          string
	Body           string
	Data           []byte
	ReadAt         pgtype.Timestamptz
	CreatedAt      pgtype.Timestamptz
}

type NotificationListFilter struct {
	OrganizationID string
	UserID         string
	UnreadOnly     bool
	Limit          int
	Offset         int
}

const (
	ReminderTypeDue24h = "due_24h"

	ReminderStatusPending   = "pending"
	ReminderStatusQueued    = "queued"
	ReminderStatusSent      = "sent"
	ReminderStatusCancelled = "cancelled"
	ReminderStatusFailed    = "failed"
)

type TaskReminder struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	TaskID         pgtype.UUID
	UserID         pgtype.UUID
	ReminderType   string
	ScheduledAt    pgtype.Timestamptz
	ExpectedDueAt  pgtype.Timestamptz
	Status         string
	QueuedAt       pgtype.Timestamptz
	SentAt         pgtype.Timestamptz
	LastError      pgtype.Text
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}

type ReminderDeliveryContext struct {
	Reminder         TaskReminder
	TaskTitle        string
	TaskStatus       string
	TaskAssigneeID   pgtype.UUID
	TaskDueDate      pgtype.Timestamptz
	TaskExists       bool
	OrganizationName string
	RecipientEmail   string
	RecipientName    string
	IsOrgMember      bool
}

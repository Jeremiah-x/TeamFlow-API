package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInvalidPayload = errors.New("invalid job payload")
)

// SendEmailPayload carries the reference ID and delivery metadata for an outbound email job.
type SendEmailPayload struct {
	OutboxEventID string `json:"outbox_event_id,omitempty"`
	To            string `json:"to"`
	Subject       string `json:"subject"`
	Body          string `json:"body,omitempty"`
	HTML          string `json:"html,omitempty"`
}

// Validate checks that required fields are present.
func (p SendEmailPayload) Validate() error {
	if strings.TrimSpace(p.To) == "" || strings.TrimSpace(p.Subject) == "" {
		return fmt.Errorf("%w: to and subject are required", ErrInvalidPayload)
	}
	return nil
}

// ProcessNotificationPayload identifies a notification event to persist for an organization member.
type ProcessNotificationPayload struct {
	OutboxEventID  string `json:"outbox_event_id,omitempty"`
	OrganizationID string `json:"organization_id"`
	UserID         string `json:"user_id"`
	Type           string `json:"type"`
	Title          string `json:"title,omitempty"`
	Body           string `json:"body,omitempty"`
	EntityID       string `json:"entity_id,omitempty"`
	ActorUserID    string `json:"actor_user_id,omitempty"`
}

// Validate checks that required tenant, user, and notification type fields are set.
func (p ProcessNotificationPayload) Validate() error {
	if strings.TrimSpace(p.OrganizationID) == "" ||
		strings.TrimSpace(p.UserID) == "" ||
		strings.TrimSpace(p.Type) == "" {
		return fmt.Errorf("%w: organization_id, user_id, and type are required", ErrInvalidPayload)
	}
	return nil
}

// SendInvitationEmailPayload references the persisted organization_invitations record by ID.
type SendInvitationEmailPayload struct {
	InvitationID string `json:"invitation_id"`
	RawToken     string `json:"raw_token,omitempty"`
}

// Validate checks that InvitationID is present.
func (p SendInvitationEmailPayload) Validate() error {
	if strings.TrimSpace(p.InvitationID) == "" {
		return fmt.Errorf("%w: invitation_id is required", ErrInvalidPayload)
	}
	return nil
}

// TaskDueReminderPayload references a persisted task_reminders record by ID.
type TaskDueReminderPayload struct {
	ReminderID string `json:"reminder_id"`
}

// Validate checks that ReminderID is present.
func (p TaskDueReminderPayload) Validate() error {
	if strings.TrimSpace(p.ReminderID) == "" {
		return fmt.Errorf("%w: reminder_id is required", ErrInvalidPayload)
	}
	return nil
}

// DecodePayload unmarshals a JSON task payload into dest and validates it when applicable.
func DecodePayload[T interface{ Validate() error }](raw []byte) (T, error) {
	var payload T
	if len(raw) == 0 {
		return payload, fmt.Errorf("%w: empty payload", ErrInvalidPayload)
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return payload, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}
	if err := payload.Validate(); err != nil {
		return payload, err
	}
	return payload, nil
}

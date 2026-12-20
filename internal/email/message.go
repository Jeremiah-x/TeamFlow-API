package email

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"strings"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

var (
	invitationTmpl = template.Must(template.ParseFS(templateFS, "templates/invitation.html"))
	reminderTmpl   = template.Must(template.ParseFS(templateFS, "templates/reminder.html"))
)

// Message represents an outbound email delivered through an email.Provider.
type Message struct {
	From           string
	To             string
	Subject        string
	HTML           string
	Text           string
	IdempotencyKey string
}

// InvitationTemplateData holds values rendered into the organization invitation email.
type InvitationTemplateData struct {
	OrganizationName string
	Role             string
	AcceptURL        string
	ExpiresAt        string
}

// RenderInvitationEmail builds the HTML and plain-text bodies for an invitation email.
func RenderInvitationEmail(orgName, role, acceptURL string, expiresAt time.Time) (htmlBody string, textBody string, err error) {
	orgName = strings.TrimSpace(orgName)
	if orgName == "" {
		orgName = "a TeamFlow organization"
	}

	expiresFormatted := expiresAt.UTC().Format("2006-01-02 15:04 UTC")
	data := InvitationTemplateData{
		OrganizationName: orgName,
		Role:             role,
		AcceptURL:        acceptURL,
		ExpiresAt:        expiresFormatted,
	}

	var buf bytes.Buffer
	if err := invitationTmpl.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("render invitation template: %w", err)
	}

	textBody = fmt.Sprintf(
		"You have been invited to join %s as %s on TeamFlow.\n\nAccept your invitation: %s\n\nThis invitation expires on %s.",
		orgName,
		role,
		acceptURL,
		expiresFormatted,
	)

	return buf.String(), textBody, nil
}

// ReminderTemplateData holds values rendered into a task due-date reminder email.
type ReminderTemplateData struct {
	OrganizationName string
	TaskTitle        string
	DueAt            string
}

// RenderTaskReminderEmail builds the HTML and plain-text bodies for a task due-date reminder.
func RenderTaskReminderEmail(orgName, taskTitle string, dueAt time.Time) (htmlBody string, textBody string, err error) {
	orgName = strings.TrimSpace(orgName)
	if orgName == "" {
		orgName = "your TeamFlow organization"
	}

	dueFormatted := dueAt.UTC().Format("2006-01-02 15:04 UTC")
	data := ReminderTemplateData{
		OrganizationName: orgName,
		TaskTitle:        taskTitle,
		DueAt:            dueFormatted,
	}

	var buf bytes.Buffer
	if err := reminderTmpl.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("render reminder template: %w", err)
	}

	textBody = fmt.Sprintf(
		"Reminder: your task %q in %s is due on %s.",
		taskTitle,
		orgName,
		dueFormatted,
	)

	return buf.String(), textBody, nil
}

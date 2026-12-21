package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// EmailService executes generic email:send background jobs idempotently through email.Provider.
type EmailService struct {
	provider  email.Provider
	emailFrom string
}

// NewEmailService creates an EmailService.
func NewEmailService(provider email.Provider, emailFrom string) *EmailService {
	from := strings.TrimSpace(emailFrom)
	if from == "" {
		from = "onboarding@resend.dev"
	}
	return &EmailService{
		provider:  provider,
		emailFrom: from,
	}
}

// ProcessEmailSend delivers a generic transactional email and classifies permanent vs retryable errors.
func (s *EmailService) ProcessEmailSend(ctx context.Context, payload jobs.SendEmailPayload) error {
	if s == nil || s.provider == nil {
		return fmt.Errorf("%w: email provider is not configured", asynq.SkipRetry)
	}

	var idemKey string
	if strings.TrimSpace(payload.OutboxEventID) != "" {
		idemKey = "email:" + strings.TrimSpace(payload.OutboxEventID)
	}

	if _, err := s.provider.Send(ctx, email.Message{
		From:           s.emailFrom,
		To:             payload.To,
		Subject:        payload.Subject,
		HTML:           payload.HTML,
		Text:           payload.Body,
		IdempotencyKey: idemKey,
	}); err != nil {
		if email.IsPermanent(err) {
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

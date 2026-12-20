package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

func TestEmailService_ProcessEmailSend(t *testing.T) {
	ctx := context.Background()

	t.Run("sends email with outbox idempotency key", func(t *testing.T) {
		provider := &fakeEmailProvider{result: email.SendResult{ProviderMessageID: "re_1"}}
		svc := service.NewEmailService(provider, "noreply@teamflow.dev")

		err := svc.ProcessEmailSend(ctx, jobs.SendEmailPayload{
			OutboxEventID: "ev-1",
			To:            "user@example.com",
			Subject:       "Hello",
			Body:          "Welcome",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(provider.sentMessages) != 1 || provider.sentMessages[0].IdempotencyKey != "email:ev-1" {
			t.Fatalf("unexpected sent messages: %+v", provider.sentMessages)
		}
	})

	t.Run("classifies permanent vs temporary provider errors", func(t *testing.T) {
		svcPerm := service.NewEmailService(&fakeEmailProvider{err: fmt.Errorf("%w: 422", email.ErrPermanent)}, "")
		if err := svcPerm.ProcessEmailSend(ctx, jobs.SendEmailPayload{To: "a@b.com", Subject: "Hi"}); !errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected SkipRetry on permanent error, got %v", err)
		}

		svcTemp := service.NewEmailService(&fakeEmailProvider{err: fmt.Errorf("%w: 503", email.ErrTemporary)}, "")
		if err := svcTemp.ProcessEmailSend(ctx, jobs.SendEmailPayload{To: "a@b.com", Subject: "Hi"}); err == nil || errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected retryable error on temporary failure, got %v", err)
		}
	})
}

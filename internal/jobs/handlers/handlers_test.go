package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs/handlers"
)

type fakeProcessors struct {
	emailPayloads        []jobs.SendEmailPayload
	notificationPayloads []jobs.ProcessNotificationPayload
	invitationPayloads   []jobs.SendInvitationEmailPayload
	reminderPayloads     []jobs.TaskDueReminderPayload
	err                  error
}

func (f *fakeProcessors) ProcessEmailSend(ctx context.Context, p jobs.SendEmailPayload) error {
	f.emailPayloads = append(f.emailPayloads, p)
	return f.err
}

func (f *fakeProcessors) ProcessNotification(ctx context.Context, p jobs.ProcessNotificationPayload) error {
	f.notificationPayloads = append(f.notificationPayloads, p)
	return f.err
}

func (f *fakeProcessors) ProcessInvitationSend(ctx context.Context, p jobs.SendInvitationEmailPayload) error {
	f.invitationPayloads = append(f.invitationPayloads, p)
	return f.err
}

func (f *fakeProcessors) ProcessTaskDueReminder(ctx context.Context, p jobs.TaskDueReminderPayload) error {
	f.reminderPayloads = append(f.reminderPayloads, p)
	return f.err
}

func TestRegisterAndHandlers_Success(t *testing.T) {
	procs := &fakeProcessors{}
	mux := handlers.Register(handlers.Dependencies{
		EmailProcessor:        procs,
		NotificationProcessor: procs,
		InvitationProcessor:   procs,
		ReminderProcessor:     procs,
	})

	ctx := context.Background()

	mustTask := func(taskType string, payload any) *asynq.Task {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", taskType, err)
		}
		return asynq.NewTask(taskType, raw)
	}

	if err := mux.ProcessTask(ctx, mustTask(jobs.TypeEmailSend, jobs.SendEmailPayload{To: "a@b.com", Subject: "Hi"})); err != nil {
		t.Fatalf("email:send failed: %v", err)
	}
	if err := mux.ProcessTask(ctx, mustTask(jobs.TypeNotificationProcess, jobs.ProcessNotificationPayload{OrganizationID: "o1", UserID: "u1", Type: "task.assigned"})); err != nil {
		t.Fatalf("notification:process failed: %v", err)
	}
	if err := mux.ProcessTask(ctx, mustTask(jobs.TypeInvitationSend, jobs.SendInvitationEmailPayload{InvitationID: "inv-1"})); err != nil {
		t.Fatalf("invitation:send failed: %v", err)
	}
	if err := mux.ProcessTask(ctx, mustTask(jobs.TypeTaskDueReminder, jobs.TaskDueReminderPayload{ReminderID: "rem-1"})); err != nil {
		t.Fatalf("task:due_reminder failed: %v", err)
	}

	if len(procs.emailPayloads) != 1 || len(procs.notificationPayloads) != 1 || len(procs.invitationPayloads) != 1 || len(procs.reminderPayloads) != 1 {
		t.Fatalf("expected all 4 processors to be invoked once, got %+v", procs)
	}
}

func TestHandlers_InvalidPayloadSkipsRetry(t *testing.T) {
	mux := handlers.Register(handlers.Dependencies{})
	ctx := context.Background()

	for _, taskType := range []string{
		jobs.TypeEmailSend,
		jobs.TypeNotificationProcess,
		jobs.TypeInvitationSend,
		jobs.TypeTaskDueReminder,
	} {
		task := asynq.NewTask(taskType, []byte(`{invalid-json`))
		err := mux.ProcessTask(ctx, task)
		if !errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("%s: expected asynq.SkipRetry for invalid payload, got %v", taskType, err)
		}
	}
}

func TestHandlers_RetryableVsPermanentProcessorErrors(t *testing.T) {
	ctx := context.Background()
	raw, _ := json.Marshal(jobs.SendInvitationEmailPayload{InvitationID: "inv-1"})

	t.Run("transient error remains retryable", func(t *testing.T) {
		procs := &fakeProcessors{err: errors.New("temporary network failure")}
		mux := handlers.Register(handlers.Dependencies{InvitationProcessor: procs})

		err := mux.ProcessTask(ctx, asynq.NewTask(jobs.TypeInvitationSend, raw))
		if err == nil || errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected retryable error, got %v", err)
		}
	})

	t.Run("permanent error wraps SkipRetry", func(t *testing.T) {
		procs := &fakeProcessors{err: fmt.Errorf("%w: revoked invitation", asynq.SkipRetry)}
		mux := handlers.Register(handlers.Dependencies{InvitationProcessor: procs})

		err := mux.ProcessTask(ctx, asynq.NewTask(jobs.TypeInvitationSend, raw))
		if !errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected SkipRetry error, got %v", err)
		}
	})
}

func TestHandlers_NilProcessorsDoNotFail(t *testing.T) {
	mux := handlers.Register(handlers.Dependencies{})
	ctx := context.Background()

	raw, _ := json.Marshal(jobs.TaskDueReminderPayload{ReminderID: "rem-1"})
	if err := mux.ProcessTask(ctx, asynq.NewTask(jobs.TypeTaskDueReminder, raw)); err != nil {
		t.Fatalf("expected nil processor stub to succeed cleanly, got %v", err)
	}
}

package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeReminderRepo struct {
	upserted      []repository.TaskReminder
	cancelledIDs  []string
	exceptUserIDs []string
	deliveryCtx   *repository.ReminderDeliveryContext
	loadErr       error
	sentIDs       []string
	cancelledMsgs []string
	failedMsgs    []string
	attemptErrs   []string
}

func (f *fakeReminderRepo) UpsertTaskReminder(ctx context.Context, rem repository.TaskReminder) (*repository.TaskReminder, error) {
	f.upserted = append(f.upserted, rem)
	return &rem, nil
}

func (f *fakeReminderRepo) CancelTaskReminders(ctx context.Context, organizationID, taskID string) error {
	f.cancelledIDs = append(f.cancelledIDs, taskID)
	return nil
}

func (f *fakeReminderRepo) CancelTaskRemindersExceptUser(ctx context.Context, organizationID, taskID, keepUserID, reminderType string) error {
	f.exceptUserIDs = append(f.exceptUserIDs, keepUserID)
	return nil
}

func (f *fakeReminderRepo) GetReminderDeliveryContext(ctx context.Context, reminderID string) (*repository.ReminderDeliveryContext, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	if f.deliveryCtx == nil {
		return nil, repository.ErrReminderNotFound
	}
	return f.deliveryCtx, nil
}

func (f *fakeReminderRepo) MarkReminderSent(ctx context.Context, reminderID string) error {
	f.sentIDs = append(f.sentIDs, reminderID)
	return nil
}

func (f *fakeReminderRepo) MarkReminderCancelled(ctx context.Context, reminderID, reason string) error {
	f.cancelledMsgs = append(f.cancelledMsgs, reason)
	return nil
}

func (f *fakeReminderRepo) MarkReminderFailed(ctx context.Context, reminderID, errMsg string) error {
	f.failedMsgs = append(f.failedMsgs, errMsg)
	return nil
}

func (f *fakeReminderRepo) RecordReminderAttemptError(ctx context.Context, reminderID, errMsg string) error {
	f.attemptErrs = append(f.attemptErrs, errMsg)
	return nil
}

func TestTaskService_ReminderLifecycleIntegration(t *testing.T) {
	ctx := context.Background()
	orgID := "11111111-1111-1111-1111-111111111111"
	projID := "22222222-2222-2222-2222-222222222222"
	taskID := "33333333-3333-3333-3333-333333333333"
	userID := "44444444-4444-4444-4444-444444444444"

	var orgUUID, projUUID, taskUUID, userUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = projUUID.Scan(projID)
	_ = taskUUID.Scan(taskID)
	_ = userUUID.Scan(userID)

	due1 := time.Now().UTC().Add(48 * time.Hour)
	due2 := time.Now().UTC().Add(72 * time.Hour)

	remRepo := &fakeReminderRepo{}
	remSvc := service.NewReminderService(remRepo)

	taskRepo := &FakeTaskRepository{
		Task: &repository.Task{
			ID:             taskUUID,
			OrganizationID: orgUUID,
			ProjectID:      projUUID,
			Title:          "Prepare Release",
			Status:         "todo",
			Priority:       "high",
			AssigneeID:     userUUID,
			DueDate:        pgtype.Timestamptz{Time: due1, Valid: true},
		},
	}
	projRepo := &FakeProjectRepository{Project: &repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Core"}}
	orgRepo := &FakeOrganizationRepository{Role: "member"}

	taskSvc := service.NewTaskService(taskRepo, projRepo, orgRepo).WithReminders(nil, remSvc)

	// 1. CreateTask schedules reminder 24h before due_date.
	if _, err := taskSvc.CreateTask(ctx, service.CreateTaskInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		Title:          "Prepare Release",
		AssigneeID:     &userID,
		DueDate:        &due1,
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if len(remRepo.upserted) != 1 || !remRepo.upserted[0].ScheduledAt.Time.Equal(due1.UTC().Add(-24*time.Hour)) {
		t.Fatalf("expected 1 reminder scheduled 24h before due1, got %+v", remRepo.upserted)
	}

	// 2. Due-date update reschedules reminder.
	taskRepo.Task.DueDate = pgtype.Timestamptz{Time: due2, Valid: true}
	if _, err := taskSvc.UpdateTask(ctx, orgID, projID, taskID, service.UpdateTaskInput{
		DueDate: service.Optional[time.Time]{Set: true, Valid: true, Value: due2},
	}); err != nil {
		t.Fatalf("UpdateTask due date: %v", err)
	}
	if len(remRepo.upserted) != 2 || !remRepo.upserted[1].ScheduledAt.Time.Equal(due2.UTC().Add(-24*time.Hour)) {
		t.Fatalf("expected reminder rescheduled for due2, got %+v", remRepo.upserted)
	}

	// 3. Completing task cancels outstanding reminder.
	taskRepo.Task.Status = "completed"
	if _, err := taskSvc.UpdateTaskStatus(ctx, orgID, projID, taskID, "completed"); err != nil {
		t.Fatalf("UpdateTaskStatus completed: %v", err)
	}
	if len(remRepo.cancelledIDs) != 1 {
		t.Fatalf("expected reminder cancelled on completion, cancelled=%v", remRepo.cancelledIDs)
	}

	// 4. Cancelling or deleting task also cancels reminders.
	if err := taskSvc.DeleteTask(ctx, orgID, projID, taskID); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if len(remRepo.cancelledIDs) != 2 {
		t.Fatalf("expected reminder cancelled on delete, cancelled=%v", remRepo.cancelledIDs)
	}
}

func TestReminderService_ProcessTaskDueReminder(t *testing.T) {
	ctx := context.Background()
	remID := "11111111-1111-1111-1111-111111111111"
	orgID := "22222222-2222-2222-2222-222222222222"
	taskID := "33333333-3333-3333-3333-333333333333"
	userID := "44444444-4444-4444-4444-444444444444"

	var remUUID, orgUUID, taskUUID, userUUID pgtype.UUID
	_ = remUUID.Scan(remID)
	_ = orgUUID.Scan(orgID)
	_ = taskUUID.Scan(taskID)
	_ = userUUID.Scan(userID)

	dueAt := time.Now().UTC().Add(20 * time.Hour).Truncate(time.Second)
	newEligibleCtx := func() *repository.ReminderDeliveryContext {
		return &repository.ReminderDeliveryContext{
			Reminder: repository.TaskReminder{
				ID:             remUUID,
				OrganizationID: orgUUID,
				TaskID:         taskUUID,
				UserID:         userUUID,
				ReminderType:   repository.ReminderTypeDue24h,
				ExpectedDueAt:  pgtype.Timestamptz{Time: dueAt, Valid: true},
				Status:         repository.ReminderStatusQueued,
			},
			TaskExists:       true,
			TaskTitle:        "Quarterly Review",
			TaskStatus:       "in_progress",
			TaskAssigneeID:   userUUID,
			TaskDueDate:      pgtype.Timestamptz{Time: dueAt, Valid: true},
			OrganizationName: "Acme Corp",
			RecipientEmail:   "owner@example.com",
			IsOrgMember:      true,
		}
	}

	t.Run("eligible reminder sends email, marks sent, and writes notification", func(t *testing.T) {
		remRepo := &fakeReminderRepo{deliveryCtx: newEligibleCtx()}
		notifRepo := &fakeNotificationRepo{}
		provider := &fakeEmailProvider{result: email.SendResult{ProviderMessageID: "re_rem_1"}}
		svc := service.NewReminderService(remRepo).WithEmail(provider, "noreply@teamflow.dev").WithNotifications(notifRepo)

		if err := svc.ProcessTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: remID}); err != nil {
			t.Fatalf("ProcessTaskDueReminder: %v", err)
		}
		if len(provider.sentMessages) != 1 || provider.sentMessages[0].To != "owner@example.com" {
			t.Fatalf("expected 1 reminder email, got %+v", provider.sentMessages)
		}
		if len(remRepo.sentIDs) != 1 || len(notifRepo.created) != 1 {
			t.Fatalf("expected reminder marked sent and 1 notification created, sent=%v notifs=%d", remRepo.sentIDs, len(notifRepo.created))
		}
	})

	t.Run("already sent reminder is idempotent no-op", func(t *testing.T) {
		dctx := newEligibleCtx()
		dctx.Reminder.Status = repository.ReminderStatusSent
		remRepo := &fakeReminderRepo{deliveryCtx: dctx}
		provider := &fakeEmailProvider{}
		svc := service.NewReminderService(remRepo).WithEmail(provider, "noreply@teamflow.dev")

		if err := svc.ProcessTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: remID}); err != nil {
			t.Fatalf("expected nil on duplicate delivery, got %v", err)
		}
		if len(provider.sentMessages) != 0 {
			t.Fatalf("expected 0 sends for already-sent reminder")
		}
	})

	t.Run("worker rechecks completed, cancelled, changed due date, and deleted tasks", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*repository.ReminderDeliveryContext)
		}{
			{"task completed", func(c *repository.ReminderDeliveryContext) { c.TaskStatus = "completed" }},
			{"task cancelled", func(c *repository.ReminderDeliveryContext) { c.TaskStatus = "cancelled" }},
			{"task deleted", func(c *repository.ReminderDeliveryContext) { c.TaskExists = false }},
			{"due date changed", func(c *repository.ReminderDeliveryContext) {
				c.TaskDueDate = pgtype.Timestamptz{Time: dueAt.Add(24 * time.Hour), Valid: true}
			}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dctx := newEligibleCtx()
				tc.mutate(dctx)
				remRepo := &fakeReminderRepo{deliveryCtx: dctx}
				provider := &fakeEmailProvider{}
				svc := service.NewReminderService(remRepo).WithEmail(provider, "noreply@teamflow.dev")

				err := svc.ProcessTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: remID})
				if !errors.Is(err, asynq.SkipRetry) || len(provider.sentMessages) != 0 || len(remRepo.cancelledMsgs) != 1 {
					t.Fatalf("%s: expected SkipRetry, 0 sends, 1 cancel; err=%v sends=%d cancels=%v", tc.name, err, len(provider.sentMessages), remRepo.cancelledMsgs)
				}
			})
		}
	})

	t.Run("temporary email failure retries without marking sent while permanent fails cleanly", func(t *testing.T) {
		remRepoTemp := &fakeReminderRepo{deliveryCtx: newEligibleCtx()}
		providerTemp := &fakeEmailProvider{err: fmt.Errorf("%w: 503", email.ErrTemporary)}
		svcTemp := service.NewReminderService(remRepoTemp).WithEmail(providerTemp, "noreply@teamflow.dev")

		err := svcTemp.ProcessTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: remID})
		if err == nil || errors.Is(err, asynq.SkipRetry) || len(remRepoTemp.sentIDs) != 0 || len(remRepoTemp.attemptErrs) != 1 {
			t.Fatalf("expected retryable error without sent update, err=%v sent=%v errs=%v", err, remRepoTemp.sentIDs, remRepoTemp.attemptErrs)
		}

		remRepoPerm := &fakeReminderRepo{deliveryCtx: newEligibleCtx()}
		providerPerm := &fakeEmailProvider{err: fmt.Errorf("%w: 422", email.ErrPermanent)}
		svcPerm := service.NewReminderService(remRepoPerm).WithEmail(providerPerm, "noreply@teamflow.dev")

		err = svcPerm.ProcessTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: remID})
		if !errors.Is(err, asynq.SkipRetry) || len(remRepoPerm.failedMsgs) != 1 {
			t.Fatalf("expected SkipRetry and MarkReminderFailed, err=%v failed=%v", err, remRepoPerm.failedMsgs)
		}
	})
}

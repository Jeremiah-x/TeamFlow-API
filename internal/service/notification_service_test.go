package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeNotificationRepo struct {
	created   []repository.Notification
	createErr error
	listRes   []repository.Notification
	listTotal int
	listErr   error
	readNotif *repository.Notification
	readErr   error
}

func (f *fakeNotificationRepo) CreateNotification(ctx context.Context, notif repository.Notification) (*repository.Notification, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, notif)
	return &notif, nil
}

func (f *fakeNotificationRepo) ListUserNotifications(ctx context.Context, filter repository.NotificationListFilter) ([]repository.Notification, int, error) {
	return f.listRes, f.listTotal, f.listErr
}

func (f *fakeNotificationRepo) MarkNotificationRead(ctx context.Context, organizationID, userID, notificationID string) (*repository.Notification, error) {
	return f.readNotif, f.readErr
}

type fakeOutboxRecorder struct {
	events []repository.OutboxEvent
	err    error
}

func (f *fakeOutboxRecorder) EnqueueOutboxEvent(ctx context.Context, event repository.OutboxEvent) (*repository.OutboxEvent, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.events = append(f.events, event)
	return &event, nil
}

func TestNotificationService_ProcessNotification(t *testing.T) {
	ctx := context.Background()
	orgID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	eventID := "33333333-3333-3333-3333-333333333333"

	t.Run("persists notification for active member", func(t *testing.T) {
		repo := &fakeNotificationRepo{}
		orgRepo := &FakeOrganizationRepository{Role: "member"}
		svc := service.NewNotificationService(repo, orgRepo)

		err := svc.ProcessNotification(ctx, jobs.ProcessNotificationPayload{
			OutboxEventID:  eventID,
			OrganizationID: orgID,
			UserID:         userID,
			Type:           "task.assigned",
			Title:          "Task assigned",
			Body:           "Assigned",
			EntityID:       "44444444-4444-4444-4444-444444444444",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(repo.created) != 1 || repo.created[0].SourceEventID.String() != eventID {
			t.Fatalf("expected 1 persisted notification with source_event_id=%s, got %+v", eventID, repo.created)
		}
	})

	t.Run("skips retry when user is no longer an organization member", func(t *testing.T) {
		repo := &fakeNotificationRepo{}
		orgRepo := &FakeOrganizationRepository{Err: repository.ErrMembershipNotFound}
		svc := service.NewNotificationService(repo, orgRepo)

		err := svc.ProcessNotification(ctx, jobs.ProcessNotificationPayload{
			OutboxEventID:  eventID,
			OrganizationID: orgID,
			UserID:         userID,
			Type:           "task.assigned",
		})
		if !errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected asynq.SkipRetry for non-member recipient, got %v", err)
		}
	})

	t.Run("transient repository failure remains retryable", func(t *testing.T) {
		repo := &fakeNotificationRepo{createErr: errors.New("db timeout")}
		orgRepo := &FakeOrganizationRepository{Role: "member"}
		svc := service.NewNotificationService(repo, orgRepo)

		err := svc.ProcessNotification(ctx, jobs.ProcessNotificationPayload{
			OutboxEventID:  eventID,
			OrganizationID: orgID,
			UserID:         userID,
			Type:           "task.assigned",
		})
		if err == nil || errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected retryable error, got %v", err)
		}
	})
}

func TestTaskService_AssignmentEnqueuesOutboxEvent(t *testing.T) {
	ctx := context.Background()
	orgID := "11111111-1111-1111-1111-111111111111"
	projID := "22222222-2222-2222-2222-222222222222"
	taskID := "33333333-3333-3333-3333-333333333333"
	assigneeID := "44444444-4444-4444-4444-444444444444"

	var orgUUID, projUUID, taskUUID, assigneeUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = projUUID.Scan(projID)
	_ = taskUUID.Scan(taskID)
	_ = assigneeUUID.Scan(assigneeID)

	taskRepo := &FakeTaskRepository{
		Task: &repository.Task{
			ID:             taskUUID,
			OrganizationID: orgUUID,
			ProjectID:      projUUID,
			Title:          "Assigned task",
			Status:         "todo",
			Priority:       "medium",
			AssigneeID:     assigneeUUID,
		},
	}
	projRepo := &FakeProjectRepository{
		Project: &repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Core"},
	}
	orgRepo := &FakeOrganizationRepository{Role: "member"}
	outboxRec := &fakeOutboxRecorder{}

	svc := service.NewTaskService(taskRepo, projRepo, orgRepo).WithOutbox(nil, outboxRec)

	if _, err := svc.CreateTask(ctx, service.CreateTaskInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		Title:          "Assigned task",
		AssigneeID:     &assigneeID,
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if len(outboxRec.events) != 1 || outboxRec.events[0].EventType != jobs.TypeNotificationProcess {
		t.Fatalf("expected 1 outbox event on assigned CreateTask, got %+v", outboxRec.events)
	}

	var payload jobs.ProcessNotificationPayload
	if err := json.Unmarshal(outboxRec.events[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.UserID != assigneeID || payload.Type != "task.assigned" {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	if _, err := svc.UpdateTaskAssignee(ctx, orgID, projID, taskID, service.Optional[string]{Set: true, Valid: true, Value: assigneeID}); err != nil {
		t.Fatalf("UpdateTaskAssignee: %v", err)
	}
	if len(outboxRec.events) != 2 {
		t.Fatalf("expected 2nd outbox event on UpdateTaskAssignee, got %d", len(outboxRec.events))
	}
}

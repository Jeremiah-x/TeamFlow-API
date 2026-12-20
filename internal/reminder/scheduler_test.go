package reminder_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/reminder"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type fakeReminderStore struct {
	dueReminders []repository.TaskReminder
	claimErr     error
	requeuedIDs  []string
	reclaimed    int64
}

func (f *fakeReminderStore) ClaimDueReminders(ctx context.Context, limit int) ([]repository.TaskReminder, error) {
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	return f.dueReminders, nil
}

func (f *fakeReminderStore) RequeueReminder(ctx context.Context, reminderID, errMsg string) error {
	f.requeuedIDs = append(f.requeuedIDs, reminderID)
	return nil
}

func (f *fakeReminderStore) ReclaimStaleQueuedReminders(ctx context.Context, staleAfter time.Duration) (int64, error) {
	return f.reclaimed, nil
}

type fakeReminderEnqueuer struct {
	err      error
	payloads []jobs.TaskDueReminderPayload
}

func (f *fakeReminderEnqueuer) EnqueueEmailSend(ctx context.Context, payload jobs.SendEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{}, f.err
}

func (f *fakeReminderEnqueuer) EnqueueNotificationProcess(ctx context.Context, payload jobs.ProcessNotificationPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{}, f.err
}

func (f *fakeReminderEnqueuer) EnqueueInvitationSend(ctx context.Context, payload jobs.SendInvitationEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{}, f.err
}

func (f *fakeReminderEnqueuer) EnqueueTaskDueReminder(ctx context.Context, payload jobs.TaskDueReminderPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.payloads = append(f.payloads, payload)
	return &asynq.TaskInfo{ID: "rem-task"}, nil
}

func TestScheduler_ScheduleDueBatch(t *testing.T) {
	ctx := context.Background()
	var remID, taskID, orgID pgtype.UUID
	_ = remID.Scan("11111111-1111-1111-1111-111111111111")
	_ = taskID.Scan("22222222-2222-2222-2222-222222222222")
	_ = orgID.Scan("33333333-3333-3333-3333-333333333333")

	rem := repository.TaskReminder{
		ID:             remID,
		OrganizationID: orgID,
		TaskID:         taskID,
		ExpectedDueAt:  pgtype.Timestamptz{Time: time.Now().UTC().Add(12 * time.Hour), Valid: true},
	}

	t.Run("enqueues claimed reminders", func(t *testing.T) {
		store := &fakeReminderStore{dueReminders: []repository.TaskReminder{rem}}
		enq := &fakeReminderEnqueuer{}
		sched, err := reminder.NewScheduler(store, enq, reminder.Config{})
		if err != nil {
			t.Fatalf("NewScheduler: %v", err)
		}

		count, err := sched.ScheduleDueBatch(ctx)
		if err != nil {
			t.Fatalf("ScheduleDueBatch: %v", err)
		}
		if count != 1 || len(enq.payloads) != 1 || enq.payloads[0].ReminderID != remID.String() {
			t.Fatalf("expected 1 enqueued reminder, count=%d payloads=%+v", count, enq.payloads)
		}
	})

	t.Run("requeues reminder when enqueue fails", func(t *testing.T) {
		store := &fakeReminderStore{dueReminders: []repository.TaskReminder{rem}}
		enq := &fakeReminderEnqueuer{err: errors.New("redis down")}
		sched, err := reminder.NewScheduler(store, enq, reminder.Config{})
		if err != nil {
			t.Fatalf("NewScheduler: %v", err)
		}

		count, err := sched.ScheduleDueBatch(ctx)
		if err != nil {
			t.Fatalf("ScheduleDueBatch: %v", err)
		}
		if count != 0 || len(store.requeuedIDs) != 1 || store.requeuedIDs[0] != remID.String() {
			t.Fatalf("expected reminder requeued on enqueue failure, count=%d requeued=%v", count, store.requeuedIDs)
		}
	})
}

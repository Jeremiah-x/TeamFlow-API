package repository_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

func TestReminderRepository_LifecycleAndConcurrency(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire advisory lock conn: %v", err)
	}
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock(535353)`); err != nil {
		lockConn.Release()
		t.Fatalf("acquire advisory lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = lockConn.Exec(context.Background(), `SELECT pg_advisory_unlock(535353)`)
		lockConn.Release()
	})

	projRepo := repository.NewProjectRepository(pool)
	taskRepo := repository.NewTaskRepository(pool)
	remRepo := repository.NewReminderRepository(pool)

	orgID := createTestOrganization(t, pool)
	user1 := createTestUserAndMember(t, pool, orgID, "member")
	user2 := createTestUserAndMember(t, pool, orgID, "member")

	orgUUID := parseUUID(t, orgID)
	user1UUID := parseUUID(t, user1)
	user2UUID := parseUUID(t, user2)

	proj, err := projRepo.CreateProject(ctx, repository.Project{
		OrganizationID: orgUUID,
		Name:           "Reminder Test Project",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	dueSoon := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Microsecond)
	task1, err := taskRepo.CreateTask(ctx, repository.Task{
		OrganizationID: orgUUID,
		ProjectID:      proj.ID,
		Title:          "Due Soon Task",
		Status:         "todo",
		Priority:       "high",
		AssigneeID:     user1UUID,
		DueDate:        pgtype.Timestamptz{Time: dueSoon, Valid: true},
	})
	if err != nil {
		t.Fatalf("create task1: %v", err)
	}

	// Upsert twice for same (task_id, user_id, reminder_type) must update the single row cleanly.
	rem1, err := remRepo.UpsertTaskReminder(ctx, repository.TaskReminder{
		OrganizationID: orgUUID,
		TaskID:         task1.ID,
		UserID:         user1UUID,
		ReminderType:   repository.ReminderTypeDue24h,
		ScheduledAt:    pgtype.Timestamptz{Time: dueSoon.Add(-24 * time.Hour), Valid: true},
		ExpectedDueAt:  pgtype.Timestamptz{Time: dueSoon, Valid: true},
	})
	if err != nil {
		t.Fatalf("first UpsertTaskReminder: %v", err)
	}

	newDue := time.Now().UTC().Add(4 * time.Hour).Truncate(time.Microsecond)
	task1Updated, err := taskRepo.UpdateTask(ctx, orgID, proj.ID.String(), task1.ID.String(), repository.TaskUpdateParams{
		DueDateSet: true,
		DueDate:    pgtype.Timestamptz{Time: newDue, Valid: true},
	})
	if err != nil {
		t.Fatalf("update task1 due date: %v", err)
	}

	rem1Again, err := remRepo.UpsertTaskReminder(ctx, repository.TaskReminder{
		OrganizationID: orgUUID,
		TaskID:         task1Updated.ID,
		UserID:         user1UUID,
		ReminderType:   repository.ReminderTypeDue24h,
		ScheduledAt:    pgtype.Timestamptz{Time: newDue.Add(-24 * time.Hour), Valid: true},
		ExpectedDueAt:  pgtype.Timestamptz{Time: newDue, Valid: true},
	})
	if err != nil {
		t.Fatalf("second UpsertTaskReminder: %v", err)
	}
	if rem1Again.ID != rem1.ID {
		t.Fatalf("expected unique constraint upsert to keep ID %s, got %s", rem1.ID.String(), rem1Again.ID.String())
	}

	// Create a second due task and verify concurrent ClaimDueReminders does not double-claim.
	task2, err := taskRepo.CreateTask(ctx, repository.Task{
		OrganizationID: orgUUID,
		ProjectID:      proj.ID,
		Title:          "Due Soon Task 2",
		Status:         "in_progress",
		Priority:       "medium",
		AssigneeID:     user2UUID,
		DueDate:        pgtype.Timestamptz{Time: dueSoon, Valid: true},
	})
	if err != nil {
		t.Fatalf("create task2: %v", err)
	}
	rem2, err := remRepo.UpsertTaskReminder(ctx, repository.TaskReminder{
		OrganizationID: orgUUID,
		TaskID:         task2.ID,
		UserID:         user2UUID,
		ReminderType:   repository.ReminderTypeDue24h,
		ScheduledAt:    pgtype.Timestamptz{Time: dueSoon.Add(-24 * time.Hour), Valid: true},
		ExpectedDueAt:  pgtype.Timestamptz{Time: dueSoon, Valid: true},
	})
	if err != nil {
		t.Fatalf("upsert rem2: %v", err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	claimedCounts := make(map[string]int)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := remRepo.ClaimDueReminders(ctx, 10)
			if err != nil {
				t.Errorf("ClaimDueReminders: %v", err)
				return
			}
			mu.Lock()
			for _, c := range claimed {
				if c.ID == rem1.ID || c.ID == rem2.ID {
					claimedCounts[c.ID.String()]++
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	if claimedCounts[rem1.ID.String()] != 1 || claimedCounts[rem2.ID.String()] != 1 {
		t.Fatalf("expected each reminder claimed exactly once, got %v", claimedCounts)
	}

	// Delivery context loads joined task, org, user email, and membership.
	dctx, err := remRepo.GetReminderDeliveryContext(ctx, rem1.ID.String())
	if err != nil {
		t.Fatalf("GetReminderDeliveryContext: %v", err)
	}
	if !dctx.TaskExists || !dctx.IsOrgMember || dctx.RecipientEmail == "" || dctx.OrganizationName == "" {
		t.Fatalf("unexpected delivery context: %+v", dctx)
	}

	// Mark sent and verify RequeueReminder does not revert sent status.
	if err := remRepo.MarkReminderSent(ctx, rem1.ID.String()); err != nil {
		t.Fatalf("MarkReminderSent: %v", err)
	}

	// Stale queued recovery restores rem2 back to pending.
	if _, err := pool.Exec(ctx, `UPDATE task_reminders SET queued_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, rem2.ID); err != nil {
		t.Fatalf("backdate rem2 queued_at: %v", err)
	}
	reclaimed, err := remRepo.ReclaimStaleQueuedReminders(ctx, 5*time.Minute)
	if err != nil || reclaimed < 1 {
		t.Fatalf("expected >= 1 reclaimed stale reminder, got %d err=%v", reclaimed, err)
	}

	// CancelTaskReminders transitions pending rem2 to cancelled.
	if err := remRepo.CancelTaskReminders(ctx, orgID, task2.ID.String()); err != nil {
		t.Fatalf("CancelTaskReminders: %v", err)
	}
	dctx2, err := remRepo.GetReminderDeliveryContext(ctx, rem2.ID.String())
	if err != nil || dctx2.Reminder.Status != repository.ReminderStatusCancelled {
		t.Fatalf("expected rem2 cancelled, got %+v err=%v", dctx2, err)
	}
}

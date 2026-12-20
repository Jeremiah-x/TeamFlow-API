package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

func TestOutboxRepository_AtomicCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	txManager := database.NewTxManager(pool)
	taskRepo := repository.NewTaskRepository(pool)
	projectRepo := repository.NewProjectRepository(pool)
	outboxRepo := repository.NewOutboxRepository(pool)

	orgID := createTestOrganization(t, pool)
	userID := createTestUserAndMember(t, pool, orgID, "member")

	var orgUUID, userUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = userUUID.Scan(userID)

	proj, err := projectRepo.CreateProject(ctx, repository.Project{
		OrganizationID: orgUUID,
		Name:           "Outbox Atomic Project",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// 1. Committed transaction persists both task and outbox event.
	var committedOutboxID pgtype.UUID
	err = txManager.RunInTx(ctx, func(txCtx context.Context) error {
		createdTask, err := taskRepo.CreateTask(txCtx, repository.Task{
			OrganizationID: orgUUID,
			ProjectID:      proj.ID,
			Title:          "Committed Task",
			Status:         "todo",
			Priority:       "medium",
			AssigneeID:     userUUID,
		})
		if err != nil {
			return err
		}

		payload, _ := json.Marshal(jobs.ProcessNotificationPayload{
			OrganizationID: orgID,
			UserID:         userID,
			Type:           "task.assigned",
			EntityID:       createdTask.ID.String(),
		})
		ev, err := outboxRepo.EnqueueOutboxEvent(txCtx, repository.OutboxEvent{
			EventType:      jobs.TypeNotificationProcess,
			AggregateType:  "task",
			AggregateID:    createdTask.ID,
			OrganizationID: orgUUID,
			Payload:        payload,
		})
		if err != nil {
			return err
		}
		committedOutboxID = ev.ID
		return nil
	})
	if err != nil {
		t.Fatalf("committed tx failed: %v", err)
	}

	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM outbox_events WHERE id = $1`, committedOutboxID).Scan(&status); err != nil {
		t.Fatalf("expected committed outbox event to exist: %v", err)
	}
	if status != repository.OutboxStatusPending {
		t.Fatalf("expected pending status, got %q", status)
	}

	// 2. Rolled-back transaction prevents outbox event from persisting.
	var rolledBackAggregateID pgtype.UUID
	_ = rolledBackAggregateID.Scan("99999999-9999-9999-9999-999999999999")
	rollbackSentinel := errors.New("force rollback")
	err = txManager.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := outboxRepo.EnqueueOutboxEvent(txCtx, repository.OutboxEvent{
			EventType:      jobs.TypeNotificationProcess,
			AggregateType:  "task",
			AggregateID:    rolledBackAggregateID,
			OrganizationID: orgUUID,
			Payload:        []byte(`{"organization_id":"` + orgID + `","user_id":"` + userID + `","type":"task.assigned"}`),
		}); err != nil {
			return err
		}
		return rollbackSentinel
	})
	if !errors.Is(err, rollbackSentinel) {
		t.Fatalf("expected rollback sentinel, got %v", err)
	}

	var rolledBackCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events WHERE aggregate_id = $1`, rolledBackAggregateID).Scan(&rolledBackCount); err != nil {
		t.Fatalf("query rolled back outbox count: %v", err)
	}
	if rolledBackCount != 0 {
		t.Fatalf("expected 0 outbox events after rollback, got %d", rolledBackCount)
	}
}

func TestOutboxRepository_ConcurrentClaimSkipLockedAndStaleRecovery(t *testing.T) {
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
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock(424242)`); err != nil {
		lockConn.Release()
		t.Fatalf("acquire advisory lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = lockConn.Exec(context.Background(), `SELECT pg_advisory_unlock(424242)`)
		lockConn.Release()
	})

	outboxRepo := repository.NewOutboxRepository(pool)
	orgID := createTestOrganization(t, pool)

	var orgUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)

	const totalEvents = 6
	createdIDs := make(map[string]bool, totalEvents)
	for i := 0; i < totalEvents; i++ {
		var aggID pgtype.UUID
		_ = aggID.Scan("10000000-0000-0000-0000-00000000000" + string(rune('1'+i)))
		ev, err := outboxRepo.EnqueueOutboxEvent(ctx, repository.OutboxEvent{
			EventType:      jobs.TypeNotificationProcess,
			AggregateType:  "task",
			AggregateID:    aggID,
			OrganizationID: orgUUID,
			Payload:        []byte(`{"organization_id":"` + orgID + `","user_id":"11111111-1111-1111-1111-111111111111","type":"task.assigned"}`),
		})
		if err != nil {
			t.Fatalf("enqueue event %d: %v", i, err)
		}
		createdIDs[ev.ID.String()] = true
	}

	// Claim concurrently from two publisher instances; each row should be claimed by at most one worker.
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimedByWorker := make(map[string]int)

	for _, locker := range []string{"worker-a", "worker-b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			events, err := outboxRepo.ClaimPendingEvents(ctx, id, 4)
			if err != nil {
				t.Errorf("%s claim failed: %v", id, err)
				return
			}
			mu.Lock()
			for _, ev := range events {
				if createdIDs[ev.ID.String()] {
					claimedByWorker[ev.ID.String()]++
				}
			}
			mu.Unlock()
		}(locker)
	}
	wg.Wait()

	// Drain any remaining pending rows belonging to this test org.
	rest, err := outboxRepo.ClaimPendingEvents(ctx, "worker-c", 20)
	if err != nil {
		t.Fatalf("drain remaining events: %v", err)
	}
	for _, ev := range rest {
		if createdIDs[ev.ID.String()] {
			claimedByWorker[ev.ID.String()]++
		}
	}

	if len(claimedByWorker) != totalEvents {
		t.Fatalf("expected all %d events claimed, got %d", totalEvents, len(claimedByWorker))
	}
	for id, count := range claimedByWorker {
		if count != 1 {
			t.Fatalf("event %s claimed %d times concurrently", id, count)
		}
	}

	// Verify failure retry transition and eventual failed state, plus stale processing lock recovery.
	var firstID string
	for id := range createdIDs {
		firstID = id
		break
	}
	// Simulate stale processing lock 10 minutes old.
	if _, err := pool.Exec(ctx, `UPDATE outbox_events SET status = 'processing', locked_at = NOW() - INTERVAL '10 minutes', locked_by = 'dead-worker' WHERE id = $1`, firstID); err != nil {
		t.Fatalf("seed stale lock: %v", err)
	}
	reclaimed, err := outboxRepo.ReclaimStaleEvents(ctx, 2*time.Minute)
	if err != nil {
		t.Fatalf("ReclaimStaleEvents: %v", err)
	}
	if reclaimed < 1 {
		t.Fatalf("expected at least 1 reclaimed event, got %d", reclaimed)
	}

	var reclaimedStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM outbox_events WHERE id = $1`, firstID).Scan(&reclaimedStatus); err != nil {
		t.Fatalf("query reclaimed status: %v", err)
	}
	if reclaimedStatus != repository.OutboxStatusPending {
		t.Fatalf("expected reclaimed event status pending, got %q", reclaimedStatus)
	}

	// Permanent failure flips status to failed immediately.
	if err := outboxRepo.RecordFailure(ctx, firstID, "bad payload", time.Second, true); err != nil {
		t.Fatalf("RecordFailure permanent: %v", err)
	}
	var failedStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM outbox_events WHERE id = $1`, firstID).Scan(&failedStatus); err != nil {
		t.Fatalf("query failed status: %v", err)
	}
	if failedStatus != repository.OutboxStatusFailed {
		t.Fatalf("expected failed status, got %q", failedStatus)
	}
}

func TestNotificationRepository_IdempotencyIsolationAndRead(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	notifRepo := repository.NewNotificationRepository(pool)

	org1 := createTestOrganization(t, pool)
	org2 := createTestOrganization(t, pool)
	user1 := createTestUserAndMember(t, pool, org1, "member")
	user2 := createTestUserAndMember(t, pool, org1, "member")
	_ = createTestUserAndMember(t, pool, org2, "member")

	var org1UUID, org2UUID, user1UUID, user2UUID, sourceEventUUID pgtype.UUID
	_ = org1UUID.Scan(org1)
	_ = org2UUID.Scan(org2)
	_ = user1UUID.Scan(user1)
	_ = user2UUID.Scan(user2)
	_ = sourceEventUUID.Scan("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")

	first, err := notifRepo.CreateNotification(ctx, repository.Notification{
		OrganizationID: org1UUID,
		UserID:         user1UUID,
		SourceEventID:  sourceEventUUID,
		Type:           "task.assigned",
		Title:          "Task assigned",
		Body:           "Assigned task A",
	})
	if err != nil {
		t.Fatalf("create first notification: %v", err)
	}

	// Duplicate insert for the same (source_event_id, user_id) must be idempotent.
	dup, err := notifRepo.CreateNotification(ctx, repository.Notification{
		OrganizationID: org1UUID,
		UserID:         user1UUID,
		SourceEventID:  sourceEventUUID,
		Type:           "task.assigned",
		Title:          "Task assigned",
		Body:           "Assigned task A",
	})
	if err != nil {
		t.Fatalf("idempotent duplicate create failed: %v", err)
	}
	if dup.ID != first.ID {
		t.Fatalf("expected existing notification ID %s on duplicate delivery, got %s", first.ID.String(), dup.ID.String())
	}

	// Create second notification for user1 and one for user2 & org2.
	second, err := notifRepo.CreateNotification(ctx, repository.Notification{
		OrganizationID: org1UUID,
		UserID:         user1UUID,
		Type:           "task.assigned",
		Title:          "Task assigned B",
		Body:           "Assigned task B",
	})
	if err != nil {
		t.Fatalf("create second notification: %v", err)
	}
	if _, err := notifRepo.CreateNotification(ctx, repository.Notification{
		OrganizationID: org1UUID,
		UserID:         user2UUID,
		Type:           "task.assigned",
		Title:          "Other user",
		Body:           "Other user body",
	}); err != nil {
		t.Fatalf("create user2 notification: %v", err)
	}
	if _, err := notifRepo.CreateNotification(ctx, repository.Notification{
		OrganizationID: org2UUID,
		UserID:         user1UUID,
		Type:           "task.assigned",
		Title:          "Other org",
		Body:           "Other org body",
	}); err != nil {
		t.Fatalf("create org2 notification: %v", err)
	}

	// Another user cannot mark user1's notification read.
	if _, err := notifRepo.MarkNotificationRead(ctx, org1, user2, first.ID.String()); !errors.Is(err, repository.ErrNotificationNotFound) {
		t.Fatalf("expected ErrNotificationNotFound when user2 marks user1 notification, got %v", err)
	}

	// Another org cannot mark org1's notification read.
	if _, err := notifRepo.MarkNotificationRead(ctx, org2, user1, first.ID.String()); !errors.Is(err, repository.ErrNotificationNotFound) {
		t.Fatalf("expected ErrNotificationNotFound across org boundary, got %v", err)
	}

	// User1 marks first notification read.
	readNotif, err := notifRepo.MarkNotificationRead(ctx, org1, user1, first.ID.String())
	if err != nil {
		t.Fatalf("MarkNotificationRead: %v", err)
	}
	if !readNotif.ReadAt.Valid {
		t.Fatal("expected read_at to be populated")
	}

	// All notifications for user1 in org1 = 2, unread_only = 1 (second).
	allItems, allTotal, err := notifRepo.ListUserNotifications(ctx, repository.NotificationListFilter{
		OrganizationID: org1,
		UserID:         user1,
		Limit:          10,
		Offset:         0,
	})
	if err != nil {
		t.Fatalf("ListUserNotifications all: %v", err)
	}
	if allTotal != 2 || len(allItems) != 2 {
		t.Fatalf("expected 2 org1 notifications for user1, got total=%d len=%d", allTotal, len(allItems))
	}

	unreadItems, unreadTotal, err := notifRepo.ListUserNotifications(ctx, repository.NotificationListFilter{
		OrganizationID: org1,
		UserID:         user1,
		UnreadOnly:     true,
		Limit:          10,
		Offset:         0,
	})
	if err != nil {
		t.Fatalf("ListUserNotifications unread: %v", err)
	}
	if unreadTotal != 1 || len(unreadItems) != 1 || unreadItems[0].ID != second.ID {
		t.Fatalf("expected 1 unread notification (%s), got total=%d items=%+v", second.ID.String(), unreadTotal, unreadItems)
	}
}

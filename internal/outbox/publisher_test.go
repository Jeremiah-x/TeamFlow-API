package outbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	jobhandlers "github.com/jeremiah-x2/teamflow-api/internal/jobs/handlers"
	"github.com/jeremiah-x2/teamflow-api/internal/outbox"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeOutboxStore struct {
	events       []repository.OutboxEvent
	publishedIDs []string
	failedIDs    []string
	lastPerm     bool
}

func (f *fakeOutboxStore) ClaimPendingEvents(ctx context.Context, lockerID string, limit int) ([]repository.OutboxEvent, error) {
	return f.events, nil
}

func (f *fakeOutboxStore) MarkPublished(ctx context.Context, eventID string) error {
	f.publishedIDs = append(f.publishedIDs, eventID)
	return nil
}

func (f *fakeOutboxStore) RecordFailure(ctx context.Context, eventID string, errMsg string, retryDelay time.Duration, permanent bool) error {
	f.failedIDs = append(f.failedIDs, eventID)
	f.lastPerm = permanent
	return nil
}

func (f *fakeOutboxStore) ReclaimStaleEvents(ctx context.Context, staleAfter time.Duration) (int64, error) {
	return 0, nil
}

type fakeEnqueuer struct {
	err                  error
	notificationPayloads []jobs.ProcessNotificationPayload
}

func (f *fakeEnqueuer) EnqueueEmailSend(ctx context.Context, payload jobs.SendEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{ID: "mock-email"}, f.err
}

func (f *fakeEnqueuer) EnqueueNotificationProcess(ctx context.Context, payload jobs.ProcessNotificationPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.notificationPayloads = append(f.notificationPayloads, payload)
	return &asynq.TaskInfo{ID: "mock-notif"}, nil
}

func (f *fakeEnqueuer) EnqueueInvitationSend(ctx context.Context, payload jobs.SendInvitationEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{ID: "mock-inv"}, f.err
}

func (f *fakeEnqueuer) EnqueueTaskDueReminder(ctx context.Context, payload jobs.TaskDueReminderPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{ID: "mock-rem"}, f.err
}

func TestPublisher_PublishBatchUnit(t *testing.T) {
	ctx := context.Background()
	var evID pgtype.UUID
	_ = evID.Scan("11111111-1111-1111-1111-111111111111")

	payload, _ := json.Marshal(jobs.ProcessNotificationPayload{
		OrganizationID: "22222222-2222-2222-2222-222222222222",
		UserID:         "33333333-3333-3333-3333-333333333333",
		Type:           "task.assigned",
	})

	t.Run("successfully enqueued event is marked published", func(t *testing.T) {
		store := &fakeOutboxStore{
			events: []repository.OutboxEvent{{
				ID:        evID,
				EventType: jobs.TypeNotificationProcess,
				Payload:   payload,
			}},
		}
		enq := &fakeEnqueuer{}
		pub, err := outbox.NewPublisher(store, enq, outbox.Config{LockerID: "test-pub"})
		if err != nil {
			t.Fatalf("NewPublisher: %v", err)
		}

		count, err := pub.PublishBatch(ctx)
		if err != nil {
			t.Fatalf("PublishBatch: %v", err)
		}
		if count != 1 || len(store.publishedIDs) != 1 || store.publishedIDs[0] != evID.String() {
			t.Fatalf("expected 1 published event, count=%d published=%v", count, store.publishedIDs)
		}
		if len(enq.notificationPayloads) != 1 || enq.notificationPayloads[0].OutboxEventID != evID.String() {
			t.Fatalf("expected OutboxEventID attached to payload, got %+v", enq.notificationPayloads)
		}
	})

	t.Run("enqueue failure records non-permanent failure for retry", func(t *testing.T) {
		store := &fakeOutboxStore{
			events: []repository.OutboxEvent{{
				ID:        evID,
				EventType: jobs.TypeNotificationProcess,
				Payload:   payload,
			}},
		}
		enq := &fakeEnqueuer{err: errors.New("redis unavailable")}
		pub, err := outbox.NewPublisher(store, enq, outbox.Config{LockerID: "test-pub"})
		if err != nil {
			t.Fatalf("NewPublisher: %v", err)
		}

		count, err := pub.PublishBatch(ctx)
		if err != nil {
			t.Fatalf("PublishBatch: %v", err)
		}
		if count != 0 || len(store.failedIDs) != 1 || store.lastPerm {
			t.Fatalf("expected recoverable failure recorded, count=%d failed=%v perm=%v", count, store.failedIDs, store.lastPerm)
		}
	})
}

func TestOutboxEndToEnd_TaskAssignmentToNotification(t *testing.T) {
	ctx := context.Background()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"
	}
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	t.Cleanup(pool.Close)
	lockOutboxTestDB(t, pool)

	redisClient, err := cache.NewRedisClient(ctx, redisAddr, os.Getenv("REDIS_PASSWORD"), 13)
	if err != nil {
		t.Fatalf("connect test redis: %v", err)
	}
	_ = redisClient.FlushDB(ctx).Err()
	t.Cleanup(func() {
		_ = redisClient.FlushDB(context.Background()).Err()
		_ = redisClient.Close()
	})

	// Clear stale test outbox rows so publisher only picks up this test's event cleanly.
	txManager := database.NewTxManager(pool)
	orgRepo := repository.NewOrganizationRepository(pool)
	projRepo := repository.NewProjectRepository(pool)
	taskRepo := repository.NewTaskRepository(pool)
	outboxRepo := repository.NewOutboxRepository(pool)
	notifRepo := repository.NewNotificationRepository(pool)
	actRepo := repository.NewActivityRepository(pool)

	var userID pgtype.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, full_name) VALUES ($1, 'hash', 'Assignee User') RETURNING id`,
		"outbox-e2e-"+time.Now().Format("150405.000000")+"@example.com",
	).Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}

	org, err := orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
		Name: "Outbox E2E Org",
		Slug: "outbox-e2e-" + time.Now().Format("150405000000"),
	}, userID.String())
	if err != nil {
		t.Fatalf("create org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM organizations WHERE id = $1`, org.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	})

	proj, err := projRepo.CreateProject(ctx, repository.Project{
		OrganizationID: org.ID,
		Name:           "Outbox E2E Project",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	taskSvc := service.NewTaskService(taskRepo, projRepo, orgRepo).
		WithActivity(txManager, actRepo).
		WithOutbox(txManager, outboxRepo)

	assigneeStr := userID.String()
	createdTask, err := taskSvc.CreateTask(ctx, service.CreateTaskInput{
		OrganizationID: org.ID.String(),
		ProjectID:      proj.ID.String(),
		Title:          "Ship outbox notifications",
		AssigneeID:     &assigneeStr,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	jobsClient, err := jobs.NewClient(redisClient)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = jobsClient.Close() }()

	pub, err := outbox.NewPublisher(outboxRepo, jobsClient, outbox.Config{
		LockerID: "e2e-pub",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	publishedCount, err := pub.PublishBatch(ctx)
	if err != nil {
		t.Fatalf("PublishBatch: %v", err)
	}
	if publishedCount < 1 {
		t.Fatalf("expected >= 1 published outbox event, got %d", publishedCount)
	}

	notifSvc := service.NewNotificationService(notifRepo, orgRepo)
	mux := jobhandlers.Register(jobhandlers.Dependencies{
		NotificationProcessor: notifSvc,
	})

	// Intercept notification processing completion cleanly.
	doneCh := make(chan struct{})
	var once sync.Once
	wrappedMux := asynq.NewServeMux()
	wrappedMux.HandleFunc(jobs.TypeNotificationProcess, func(ctx context.Context, task *asynq.Task) error {
		if err := mux.ProcessTask(ctx, task); err != nil {
			return err
		}
		var p jobs.ProcessNotificationPayload
		if _ = json.Unmarshal(task.Payload(), &p); p.OrganizationID == org.ID.String() {
			once.Do(func() { close(doneCh) })
		}
		return nil
	})

	srv, err := jobs.NewServer(redisClient, jobs.ServerConfig{
		Concurrency:       2,
		ShutdownTimeout:   2 * time.Second,
		TaskCheckInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	srvErrCh := make(chan error, 1)
	go func() { srvErrCh <- jobs.RunServer(runCtx, srv, wrappedMux, nil) }()

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		cancel()
		<-srvErrCh
		t.Fatal("timed out waiting for worker to persist task assignment notification")
	}
	cancel()
	if err := <-srvErrCh; err != nil {
		t.Fatalf("RunServer exited with error: %v", err)
	}

	listRes, err := notifSvc.ListNotifications(ctx, service.ListNotificationsInput{
		OrganizationID: org.ID.String(),
		UserID:         userID.String(),
	})
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if listRes.Total != 1 || len(listRes.Items) != 1 {
		t.Fatalf("expected 1 persisted notification for assigned user, got total=%d len=%d", listRes.Total, len(listRes.Items))
	}
	if listRes.Items[0].Type != "task.assigned" || string(listRes.Items[0].Data) == "" {
		t.Fatalf("unexpected notification record: %+v (task=%s)", listRes.Items[0], createdTask.ID.String())
	}
}

func lockOutboxTestDB(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire lock conn: %v", err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(424242)`); err != nil {
		conn.Release()
		t.Fatalf("acquire advisory lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(424242)`)
		conn.Release()
	})
}

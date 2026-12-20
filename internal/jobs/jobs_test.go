package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/redis/go-redis/v9"
)

func setupJobsRedis(t *testing.T) *redis.Client {
	t.Helper()

	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	ctx := context.Background()
	client, err := cache.NewRedisClient(ctx, addr, os.Getenv("REDIS_PASSWORD"), 14)
	if err != nil {
		t.Fatalf("connect test redis at %s: %v", addr, err)
	}

	if err := client.FlushDB(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("flush test redis db: %v", err)
	}

	t.Cleanup(func() {
		_ = client.FlushDB(context.Background()).Err()
		_ = client.Close()
	})

	return client
}

func TestDecodePayload(t *testing.T) {
	t.Run("valid invitation payload", func(t *testing.T) {
		raw := []byte(`{"invitation_id":"inv-123"}`)
		got, err := jobs.DecodePayload[jobs.SendInvitationEmailPayload](raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.InvitationID != "inv-123" {
			t.Fatalf("expected inv-123, got %q", got.InvitationID)
		}
	})

	t.Run("empty and malformed payloads fail with ErrInvalidPayload", func(t *testing.T) {
		if _, err := jobs.DecodePayload[jobs.TaskDueReminderPayload](nil); !errors.Is(err, jobs.ErrInvalidPayload) {
			t.Fatalf("expected ErrInvalidPayload for empty input, got %v", err)
		}
		if _, err := jobs.DecodePayload[jobs.TaskDueReminderPayload]([]byte(`{bad`)); !errors.Is(err, jobs.ErrInvalidPayload) {
			t.Fatalf("expected ErrInvalidPayload for malformed json, got %v", err)
		}
		if _, err := jobs.DecodePayload[jobs.TaskDueReminderPayload]([]byte(`{"reminder_id":"  "}`)); !errors.Is(err, jobs.ErrInvalidPayload) {
			t.Fatalf("expected ErrInvalidPayload for blank reminder_id, got %v", err)
		}
		if _, err := jobs.DecodePayload[jobs.ProcessNotificationPayload]([]byte(`{"organization_id":"o1"}`)); !errors.Is(err, jobs.ErrInvalidPayload) {
			t.Fatalf("expected ErrInvalidPayload for incomplete notification payload, got %v", err)
		}
		if _, err := jobs.DecodePayload[jobs.SendEmailPayload]([]byte(`{"to":"a@b.com"}`)); !errors.Is(err, jobs.ErrInvalidPayload) {
			t.Fatalf("expected ErrInvalidPayload for missing subject, got %v", err)
		}
	})
}

func TestClientEnqueueAndServerLifecycle(t *testing.T) {
	redisClient := setupJobsRedis(t)
	ctx := context.Background()

	client, err := jobs.NewClient(redisClient)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if err := client.Ping(); err != nil {
		t.Fatalf("client Ping failed: %v", err)
	}

	// Invalid payload should fail fast without enqueuing.
	if _, err := client.EnqueueInvitationSend(ctx, jobs.SendInvitationEmailPayload{}); !errors.Is(err, jobs.ErrInvalidPayload) {
		t.Fatalf("expected ErrInvalidPayload on blank invitation_id, got %v", err)
	}

	// Enqueue tasks across queues and verify TaskInfo metadata.
	invInfo, err := client.EnqueueInvitationSend(ctx, jobs.SendInvitationEmailPayload{InvitationID: "inv-1"})
	if err != nil {
		t.Fatalf("EnqueueInvitationSend: %v", err)
	}
	if invInfo.Queue != jobs.QueueDefault || invInfo.Type != jobs.TypeInvitationSend {
		t.Fatalf("unexpected invitation TaskInfo: %+v", invInfo)
	}

	remInfo, err := client.EnqueueTaskDueReminder(ctx, jobs.TaskDueReminderPayload{ReminderID: "rem-1"})
	if err != nil {
		t.Fatalf("EnqueueTaskDueReminder: %v", err)
	}
	if remInfo.Queue != jobs.QueueLow || remInfo.Type != jobs.TypeTaskDueReminder {
		t.Fatalf("unexpected reminder TaskInfo: %+v", remInfo)
	}

	// Run server with fast TaskCheckInterval and verify both tasks execute before graceful shutdown.
	srv, err := jobs.NewServer(redisClient, jobs.ServerConfig{
		Concurrency:       2,
		ShutdownTimeout:   2 * time.Second,
		TaskCheckInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	var mu sync.Mutex
	processed := make(map[string]bool)
	doneCh := make(chan struct{})

	mux := asynq.NewServeMux()
	mux.HandleFunc(jobs.TypeInvitationSend, func(ctx context.Context, task *asynq.Task) error {
		var p jobs.SendInvitationEmailPayload
		if err := json.Unmarshal(task.Payload(), &p); err != nil {
			return err
		}
		mu.Lock()
		processed[p.InvitationID] = true
		if len(processed) == 2 {
			close(doneCh)
		}
		mu.Unlock()
		return nil
	})
	mux.HandleFunc(jobs.TypeTaskDueReminder, func(ctx context.Context, task *asynq.Task) error {
		var p jobs.TaskDueReminderPayload
		if err := json.Unmarshal(task.Payload(), &p); err != nil {
			return err
		}
		mu.Lock()
		processed[p.ReminderID] = true
		if len(processed) == 2 {
			close(doneCh)
		}
		mu.Unlock()
		return nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- jobs.RunServer(runCtx, srv, mux, nil)
	}()

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatalf("timed out waiting for asynq tasks to process; processed=%v", processed)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("RunServer exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for graceful worker shutdown")
	}
}

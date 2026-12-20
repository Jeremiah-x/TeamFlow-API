package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

func TestErrorClassificationAndExponentialBackoff(t *testing.T) {
	if got := jobs.ClassifyError(errors.New("timeout")); got != jobs.ErrorClassTemporary {
		t.Fatalf("expected temporary classification, got %q", got)
	}
	if got := jobs.ClassifyError(fmt.Errorf("%w: bad address", asynq.SkipRetry)); got != jobs.ErrorClassPermanent {
		t.Fatalf("expected permanent classification for SkipRetry, got %q", got)
	}
	if got := jobs.ClassifyError(jobs.ErrInvalidPayload); got != jobs.ErrorClassPermanent {
		t.Fatalf("expected permanent classification for ErrInvalidPayload, got %q", got)
	}

	d0 := jobs.CalculateExponentialBackoff(0, 10*time.Second, 2*time.Minute)
	d1 := jobs.CalculateExponentialBackoff(1, 10*time.Second, 2*time.Minute)
	d2 := jobs.CalculateExponentialBackoff(2, 10*time.Second, 2*time.Minute)
	d9 := jobs.CalculateExponentialBackoff(9, 10*time.Second, 2*time.Minute)

	if d0 != 10*time.Second || d1 != 20*time.Second || d2 != 40*time.Second || d9 != 2*time.Minute {
		t.Fatalf("unexpected backoff progression: d0=%v d1=%v d2=%v d9=%v", d0, d1, d2, d9)
	}

	jittered := jobs.ExponentialRetryDelayFunc(1, errors.New("tmp"), nil)
	if jittered < 24*time.Second || jittered > 36*time.Second {
		t.Fatalf("expected attempt 1 jittered backoff within [24s, 36s], got %v", jittered)
	}
}

func TestExtractSafeLogFields(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"invitation_id":   "inv-123",
		"organization_id": "org-456",
		"raw_token":       "super-secret-token",
	})
	safe := jobs.ExtractSafeLogFields(raw)
	if safe.RecordID != "inv-123" || safe.OrganizationID != "org-456" {
		t.Fatalf("unexpected safe log fields: %+v", safe)
	}
}

func TestInspector_ArchivedFailedJobAndRetry(t *testing.T) {
	redisClient := setupJobsRedis(t)
	ctx := context.Background()

	client, err := jobs.NewClient(redisClient)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	inspector, err := jobs.NewInspector(redisClient)
	if err != nil {
		t.Fatalf("NewInspector: %v", err)
	}
	t.Cleanup(func() { _ = inspector.Close() })

	// Enqueue an invitation job containing a sensitive raw_token and fail permanently once so it lands in archived.
	info, err := client.EnqueueInvitationSend(ctx, jobs.SendInvitationEmailPayload{
		InvitationID: "inv-failed-1",
		RawToken:     "do-not-expose-token",
	}, asynq.MaxRetry(1))
	if err != nil {
		t.Fatalf("EnqueueInvitationSend: %v", err)
	}

	srv, err := jobs.NewServer(redisClient, jobs.ServerConfig{
		Concurrency:       1,
		ShutdownTimeout:   2 * time.Second,
		TaskCheckInterval: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	var mu sync.Mutex
	attempts := 0
	archivedCh := make(chan struct{})
	retriedCh := make(chan struct{})

	mux := asynq.NewServeMux()
	mux.HandleFunc(jobs.TypeInvitationSend, func(ctx context.Context, task *asynq.Task) error {
		mu.Lock()
		attempts++
		cur := attempts
		mu.Unlock()
		if cur == 1 {
			return fmt.Errorf("%w: simulated permanent failure", asynq.SkipRetry)
		}
		close(retriedCh)
		return nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	srvErrCh := make(chan error, 1)
	go func() { srvErrCh <- jobs.RunServer(runCtx, srv, mux, nil) }()

	// Poll inspector briefly for archived task appearance.
	go func() {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			failed, err := inspector.ListFailedJobs(ctx, jobs.QueueDefault, 1, 20)
			if err == nil && len(failed) > 0 {
				close(archivedCh)
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}()

	select {
	case <-archivedCh:
	case <-time.After(5 * time.Second):
		cancel()
		<-srvErrCh
		t.Fatal("timed out waiting for archived failed job")
	}

	queues, err := inspector.ListQueues(ctx)
	if err != nil || len(queues) == 0 {
		t.Fatalf("ListQueues failed: queues=%+v err=%v", queues, err)
	}

	failed, err := inspector.ListFailedJobs(ctx, jobs.QueueDefault, 1, 20)
	if err != nil || len(failed) != 1 {
		t.Fatalf("ListFailedJobs unexpected: failed=%+v err=%v", failed, err)
	}
	if failed[0].ID != info.ID || failed[0].RecordID != "inv-failed-1" {
		t.Fatalf("unexpected failed job metadata: %+v", failed[0])
	}

	if err := inspector.RetryFailedJob(ctx, jobs.QueueDefault, info.ID); err != nil {
		t.Fatalf("RetryFailedJob: %v", err)
	}

	select {
	case <-retriedCh:
	case <-time.After(5 * time.Second):
		cancel()
		<-srvErrCh
		t.Fatal("timed out waiting for manually retried failed job")
	}

	cancel()
	if err := <-srvErrCh; err != nil {
		t.Fatalf("RunServer exited with error: %v", err)
	}
}

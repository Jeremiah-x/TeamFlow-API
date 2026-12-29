package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeCleaner struct {
	results []int64
	calls   int
	err     error
}

func (f *fakeCleaner) PurgePublishedEvents(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	return f.next()
}

func (f *fakeCleaner) PurgeExpiredTokens(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	return f.next()
}

func (f *fakeCleaner) PurgeCompletedReminders(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	return f.next()
}

func (f *fakeCleaner) next() (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	idx := f.calls
	f.calls++
	if idx < len(f.results) {
		return f.results[idx], nil
	}
	return 0, nil
}

type fakeMetrics struct {
	counts map[string]int64
}

func (f *fakeMetrics) AddRetentionPurged(table string, count int64) {
	f.counts[table] += count
}

func TestNewRunner_Validation(t *testing.T) {
	if _, err := NewRunner(Stores{}, Config{}); err == nil {
		t.Fatal("expected error when no stores provided")
	}
}

func TestRunner_RunOnce_BatchingAndMetrics(t *testing.T) {
	outbox := &fakeCleaner{results: []int64{10, 10, 3}}
	refresh := &fakeCleaner{results: []int64{4}}
	reset := &fakeCleaner{results: []int64{0}}
	rem := &fakeCleaner{results: []int64{2}}
	metrics := &fakeMetrics{counts: make(map[string]int64)}

	runner, err := NewRunner(
		Stores{
			Outbox:        outbox,
			RefreshTokens: refresh,
			PasswordReset: reset,
			Reminders:     rem,
		},
		Config{
			BatchSize:       10,
			MaxBatches:      5,
			Logger:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
			MetricsRecorder: metrics,
		},
	)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	summary, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if summary.OutboxEvents != 23 || outbox.calls != 3 {
		t.Fatalf("unexpected outbox cleanup: summary=%+v calls=%d", summary, outbox.calls)
	}
	if summary.RefreshTokens != 4 || summary.PasswordResetTokens != 0 || summary.TaskReminders != 2 {
		t.Fatalf("unexpected cleanup summary: %+v", summary)
	}
	if metrics.counts["outbox_events"] != 23 || metrics.counts["refresh_tokens"] != 4 || metrics.counts["task_reminders"] != 2 {
		t.Fatalf("unexpected retention metrics: %+v", metrics.counts)
	}
}

func TestRunner_RunOnce_ErrorAndCancellation(t *testing.T) {
	runner, err := NewRunner(
		Stores{Outbox: &fakeCleaner{err: errors.New("db error")}},
		Config{Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))},
	)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	if _, err := runner.RunOnce(context.Background()); err == nil {
		t.Fatal("expected error from RunOnce")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.RunOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

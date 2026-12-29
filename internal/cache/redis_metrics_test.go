package cache_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
)

type recordedCacheMetric struct {
	op     string
	result string
}

type fakeCacheMetrics struct {
	events []recordedCacheMetric
}

func (f *fakeCacheMetrics) ObserveCacheOperation(op, result string) {
	f.events = append(f.events, recordedCacheMetric{op: op, result: result})
}

func TestRedisCache_MetricsRecording(t *testing.T) {
	_, baseCache := setupTestRedis(t)
	metrics := &fakeCacheMetrics{}
	c := baseCache.WithMetrics(metrics)
	ctx := context.Background()

	key := fmt.Sprintf("org:metrics-test:%d", time.Now().UnixNano())
	var out string

	if err := c.Get(ctx, key, &out); !errors.Is(err, cache.ErrCacheMiss) {
		t.Fatalf("expected ErrCacheMiss, got %v", err)
	}
	if err := c.Set(ctx, key, "ok", time.Minute); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := c.Get(ctx, key, &out); err != nil || out != "ok" {
		t.Fatalf("Get hit failed: out=%q err=%v", out, err)
	}
	if err := c.Delete(ctx, key); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	want := []recordedCacheMetric{
		{op: "get", result: "miss"},
		{op: "set", result: "ok"},
		{op: "get", result: "hit"},
		{op: "delete", result: "ok"},
	}
	if len(metrics.events) != len(want) {
		t.Fatalf("expected %d cache metric events, got %d: %+v", len(want), len(metrics.events), metrics.events)
	}
	for i := range want {
		if metrics.events[i] != want[i] {
			t.Fatalf("metric[%d] = %+v, want %+v", i, metrics.events[i], want[i])
		}
	}
}

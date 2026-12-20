package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// QueueSummary exposes queue-level depth and failure counters without leaking raw Redis internals.
type QueueSummary struct {
	Queue     string `json:"queue"`
	Size      int    `json:"size"`
	Pending   int    `json:"pending"`
	Active    int    `json:"active"`
	Scheduled int    `json:"scheduled"`
	Retry     int    `json:"retry"`
	Archived  int    `json:"archived"`
	Completed int    `json:"completed"`
	Paused    bool   `json:"paused"`
}

// FailedJobInfo summarizes an archived (dead-lettered) task with redacted identifier metadata only.
type FailedJobInfo struct {
	ID             string    `json:"id"`
	Type           string    `json:"type"`
	Queue          string    `json:"queue"`
	RecordID       string    `json:"record_id,omitempty"`
	OrganizationID string    `json:"organization_id,omitempty"`
	Retried        int       `json:"retried"`
	MaxRetry       int       `json:"max_retry"`
	LastErr        string    `json:"last_error"`
	LastFailedAt   time.Time `json:"last_failed_at"`
}

// Inspector provides protected operational access to Asynq queue stats and failed (archived) tasks.
type Inspector struct {
	inspector *asynq.Inspector
}

// NewInspector creates an Inspector sharing the application's Redis client.
func NewInspector(redisClient redis.UniversalClient) (*Inspector, error) {
	if redisClient == nil {
		return nil, errors.New("redis client is required")
	}
	return &Inspector{
		inspector: asynq.NewInspectorFromRedisClient(redisClient),
	}, nil
}

// Close releases Inspector resources.
func (i *Inspector) Close() error {
	if i == nil || i.inspector == nil {
		return nil
	}
	return i.inspector.Close()
}

// IsValidQueue reports whether queue matches a known TeamFlow queue name.
func IsValidQueue(queue string) bool {
	return queue == QueueCritical || queue == QueueDefault || queue == QueueLow
}

// ListQueues returns queue counters across configured queues.
func (i *Inspector) ListQueues(ctx context.Context) ([]QueueSummary, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	known := []string{QueueCritical, QueueDefault, QueueLow}
	existing, err := i.inspector.Queues()
	if err != nil {
		return nil, fmt.Errorf("list asynq queues: %w", err)
	}

	seen := make(map[string]bool, len(known)+len(existing))
	order := make([]string, 0, len(known)+len(existing))
	for _, q := range known {
		if slices.Contains(existing, q) && !seen[q] {
			seen[q] = true
			order = append(order, q)
		}
	}
	for _, q := range existing {
		if !seen[q] {
			seen[q] = true
			order = append(order, q)
		}
	}

	summaries := make([]QueueSummary, 0, len(order))
	for _, q := range order {
		info, err := i.inspector.GetQueueInfo(q)
		if err != nil {
			if errors.Is(err, asynq.ErrQueueNotFound) {
				continue
			}
			return nil, fmt.Errorf("get queue info for %q: %w", q, err)
		}
		summaries = append(summaries, QueueSummary{
			Queue:     info.Queue,
			Size:      info.Size,
			Pending:   info.Pending,
			Active:    info.Active,
			Scheduled: info.Scheduled,
			Retry:     info.Retry,
			Archived:  info.Archived,
			Completed: info.Completed,
			Paused:    info.Paused,
		})
	}
	return summaries, nil
}

// ListFailedJobs lists archived tasks in the requested queue without returning raw payloads or secrets.
func (i *Inspector) ListFailedJobs(ctx context.Context, queue string, page, pageSize int) ([]FailedJobInfo, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if queue == "" {
		queue = QueueDefault
	}
	if !IsValidQueue(queue) {
		return nil, fmt.Errorf("unsupported queue %q", queue)
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	tasks, err := i.inspector.ListArchivedTasks(queue, asynq.Page(page), asynq.PageSize(pageSize))
	if err != nil {
		if errors.Is(err, asynq.ErrQueueNotFound) {
			return []FailedJobInfo{}, nil
		}
		return nil, fmt.Errorf("list archived tasks in %q: %w", queue, err)
	}

	items := make([]FailedJobInfo, 0, len(tasks))
	for _, t := range tasks {
		safe := ExtractSafeLogFields(t.Payload)
		items = append(items, FailedJobInfo{
			ID:             t.ID,
			Type:           t.Type,
			Queue:          t.Queue,
			RecordID:       safe.RecordID,
			OrganizationID: safe.OrganizationID,
			Retried:        t.Retried,
			MaxRetry:       t.MaxRetry,
			LastErr:        t.LastErr,
			LastFailedAt:   t.LastFailedAt,
		})
	}
	return items, nil
}

// RetryFailedJob schedules an archived failed task for immediate execution.
func (i *Inspector) RetryFailedJob(ctx context.Context, queue, taskID string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !IsValidQueue(queue) {
		return fmt.Errorf("unsupported queue %q", queue)
	}
	if taskID == "" {
		return errors.New("task ID is required")
	}

	if err := i.inspector.RunTask(queue, taskID); err != nil {
		return fmt.Errorf("retry task %q in queue %q: %w", taskID, queue, err)
	}
	return nil
}

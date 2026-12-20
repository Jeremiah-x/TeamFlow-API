package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	defaultJobMaxRetry = 5
	defaultJobTimeout  = 30 * time.Second
)

// Enqueuer defines the job-producing operations exposed to application services and publishers.
type Enqueuer interface {
	EnqueueEmailSend(ctx context.Context, payload SendEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error)
	EnqueueNotificationProcess(ctx context.Context, payload ProcessNotificationPayload, opts ...asynq.Option) (*asynq.TaskInfo, error)
	EnqueueInvitationSend(ctx context.Context, payload SendInvitationEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error)
	EnqueueTaskDueReminder(ctx context.Context, payload TaskDueReminderPayload, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// Client wraps an Asynq client configured against shared Redis infrastructure.
type Client struct {
	client *asynq.Client
}

// NewClient creates a job Client backed by an initialized Redis client.
func NewClient(redisClient redis.UniversalClient) (*Client, error) {
	if redisClient == nil {
		return nil, errors.New("redis client is required")
	}
	return &Client{
		client: asynq.NewClientFromRedisClient(redisClient),
	}, nil
}

// Close releases Asynq client resources.
func (c *Client) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}

// Ping verifies Redis connectivity through the underlying Asynq client.
func (c *Client) Ping() error {
	if c == nil || c.client == nil {
		return errors.New("jobs client is not initialized")
	}
	return c.client.Ping()
}

// EnqueueEmailSend enqueues a generic transactional email job on the default queue.
func (c *Client) EnqueueEmailSend(ctx context.Context, payload SendEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	baseOpts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.MaxRetry(defaultJobMaxRetry),
		asynq.Timeout(defaultJobTimeout),
	}
	return c.enqueue(ctx, TypeEmailSend, payload, append(baseOpts, opts...)...)
}

// EnqueueNotificationProcess enqueues an in-app notification persistence job.
func (c *Client) EnqueueNotificationProcess(ctx context.Context, payload ProcessNotificationPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	baseOpts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.MaxRetry(defaultJobMaxRetry),
		asynq.Timeout(defaultJobTimeout),
	}
	return c.enqueue(ctx, TypeNotificationProcess, payload, append(baseOpts, opts...)...)
}

// EnqueueInvitationSend enqueues an organization invitation email delivery job.
func (c *Client) EnqueueInvitationSend(ctx context.Context, payload SendInvitationEmailPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	baseOpts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.MaxRetry(defaultJobMaxRetry),
		asynq.Timeout(defaultJobTimeout),
	}
	return c.enqueue(ctx, TypeInvitationSend, payload, append(baseOpts, opts...)...)
}

// EnqueueTaskDueReminder enqueues a due-date reminder job on the low-priority queue.
func (c *Client) EnqueueTaskDueReminder(ctx context.Context, payload TaskDueReminderPayload, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	baseOpts := []asynq.Option{
		asynq.Queue(QueueLow),
		asynq.MaxRetry(defaultJobMaxRetry),
		asynq.Timeout(defaultJobTimeout),
	}
	return c.enqueue(ctx, TypeTaskDueReminder, payload, append(baseOpts, opts...)...)
}

func (c *Client) enqueue(
	ctx context.Context,
	taskType string,
	payload interface{ Validate() error },
	opts ...asynq.Option,
) (*asynq.TaskInfo, error) {
	if c == nil || c.client == nil {
		return nil, errors.New("jobs client is not initialized")
	}
	if err := payload.Validate(); err != nil {
		return nil, err
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal %s payload: %w", taskType, err)
	}

	task := asynq.NewTask(taskType, raw)
	info, err := c.client.EnqueueContext(ctx, task, opts...)
	if err != nil {
		return nil, fmt.Errorf("enqueue %s task: %w", taskType, err)
	}
	return info, nil
}

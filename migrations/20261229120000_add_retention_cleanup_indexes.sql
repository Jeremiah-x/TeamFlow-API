-- +goose Up

CREATE INDEX idx_outbox_events_published_cleanup
    ON outbox_events (published_at ASC)
    WHERE status = 'published';

CREATE INDEX idx_refresh_tokens_expires_at
    ON refresh_tokens (expires_at ASC);

CREATE INDEX idx_password_reset_tokens_expires_at
    ON password_reset_tokens (expires_at ASC);

CREATE INDEX idx_task_reminders_cleanup
    ON task_reminders (updated_at ASC)
    WHERE status IN ('sent', 'cancelled');

-- +goose Down

DROP INDEX IF EXISTS idx_task_reminders_cleanup;
DROP INDEX IF EXISTS idx_password_reset_tokens_expires_at;
DROP INDEX IF EXISTS idx_refresh_tokens_expires_at;
DROP INDEX IF EXISTS idx_outbox_events_published_cleanup;

-- +goose Up

CREATE TABLE task_reminders (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    task_id UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reminder_type VARCHAR(50) NOT NULL DEFAULT 'due_24h',
    scheduled_at TIMESTAMPTZ NOT NULL,
    expected_due_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    queued_at TIMESTAMPTZ,
    sent_at TIMESTAMPTZ,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT task_reminders_status_check
        CHECK (status IN ('pending', 'queued', 'sent', 'cancelled', 'failed')),
    CONSTRAINT task_reminders_unique_task_user_type
        UNIQUE (task_id, user_id, reminder_type)
);

CREATE INDEX idx_task_reminders_pending_scheduled
    ON task_reminders (scheduled_at ASC, id ASC)
    WHERE status = 'pending';

CREATE INDEX idx_task_reminders_queued_at
    ON task_reminders (queued_at ASC)
    WHERE status = 'queued';

CREATE INDEX idx_task_reminders_org_task
    ON task_reminders (organization_id, task_id);

-- +goose Down

DROP TABLE IF EXISTS task_reminders;

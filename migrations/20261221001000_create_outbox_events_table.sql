-- +goose Up

CREATE TABLE outbox_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_type VARCHAR(100) NOT NULL,
    aggregate_type VARCHAR(100) NOT NULL,
    aggregate_id UUID NOT NULL,
    organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
    payload JSONB NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    locked_at TIMESTAMPTZ,
    locked_by VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at TIMESTAMPTZ,
    last_error TEXT,
    CONSTRAINT outbox_events_status_check CHECK (status IN ('pending', 'processing', 'published', 'failed')),
    CONSTRAINT outbox_events_attempts_check CHECK (attempts >= 0 AND max_attempts > 0)
);

CREATE INDEX idx_outbox_events_pending_available
    ON outbox_events (available_at ASC, created_at ASC, id ASC)
    WHERE status = 'pending';

CREATE INDEX idx_outbox_events_processing_locked
    ON outbox_events (locked_at ASC)
    WHERE status = 'processing';

CREATE INDEX idx_outbox_events_org_created
    ON outbox_events (organization_id, created_at DESC)
    WHERE organization_id IS NOT NULL;

-- +goose Down

DROP TABLE IF EXISTS outbox_events;

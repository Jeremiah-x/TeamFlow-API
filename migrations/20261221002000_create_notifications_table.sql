-- +goose Up

CREATE TABLE notifications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source_event_id UUID,
    type VARCHAR(100) NOT NULL,
    title VARCHAR(255) NOT NULL,
    body TEXT NOT NULL,
    data JSONB NOT NULL DEFAULT '{}',
    read_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_notifications_source_event_user
    ON notifications (source_event_id, user_id)
    WHERE source_event_id IS NOT NULL;

CREATE INDEX idx_notifications_org_user_created
    ON notifications (organization_id, user_id, created_at DESC, id DESC);

CREATE INDEX idx_notifications_org_user_unread
    ON notifications (organization_id, user_id, created_at DESC, id DESC)
    WHERE read_at IS NULL;

-- +goose Down

DROP TABLE IF EXISTS notifications;

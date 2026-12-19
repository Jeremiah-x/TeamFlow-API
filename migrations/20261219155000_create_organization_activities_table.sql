-- +goose Up

CREATE TABLE organization_activities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,
    actor_id UUID REFERENCES users(id) ON DELETE SET NULL,
    entity_type VARCHAR(50) NOT NULL,
    entity_id UUID NOT NULL,
    action VARCHAR(100) NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_organization_activities_org_created
    ON organization_activities (organization_id, created_at DESC, id DESC);

CREATE INDEX idx_organization_activities_org_entity
    ON organization_activities (organization_id, entity_type, entity_id);

-- +goose Down

DROP TABLE IF EXISTS organization_activities;

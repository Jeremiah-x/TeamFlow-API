-- +goose Up

ALTER TABLE organization_invitations
    ADD COLUMN delivery_status VARCHAR(20) NOT NULL DEFAULT 'pending',
    ADD COLUMN provider_message_id TEXT,
    ADD COLUMN delivery_error TEXT,
    ADD COLUMN delivery_attempted_at TIMESTAMPTZ,
    ADD COLUMN delivered_at TIMESTAMPTZ,
    ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD CONSTRAINT organization_invitations_delivery_status_check
        CHECK (delivery_status IN ('pending', 'processing', 'sent', 'failed'));

CREATE INDEX idx_organization_invitations_delivery_status
    ON organization_invitations (delivery_status, created_at DESC);

-- +goose Down

DROP INDEX IF EXISTS idx_organization_invitations_delivery_status;

ALTER TABLE organization_invitations
    DROP CONSTRAINT IF EXISTS organization_invitations_delivery_status_check,
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS delivered_at,
    DROP COLUMN IF EXISTS delivery_attempted_at,
    DROP COLUMN IF EXISTS delivery_error,
    DROP COLUMN IF EXISTS provider_message_id,
    DROP COLUMN IF EXISTS delivery_status;

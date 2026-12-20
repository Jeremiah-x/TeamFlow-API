-- +goose Up

CREATE INDEX idx_tasks_organization_created
    ON tasks (organization_id, created_at DESC, id DESC);

CREATE INDEX idx_tasks_organization_due_date
    ON tasks (organization_id, due_date)
    WHERE due_date IS NOT NULL;

-- +goose Down

DROP INDEX IF EXISTS idx_tasks_organization_due_date;
DROP INDEX IF EXISTS idx_tasks_organization_created;

-- +goose Up

ALTER TABLE tasks
ADD CONSTRAINT unique_tasks_organization_id_id
UNIQUE (organization_id, id);

CREATE TABLE task_comments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL,
    task_id UUID NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT task_comments_task_fk
        FOREIGN KEY (organization_id, task_id)
        REFERENCES tasks (organization_id, id)
        ON DELETE CASCADE
);

CREATE INDEX idx_task_comments_org_task_created
    ON task_comments (organization_id, task_id, created_at ASC, id ASC);

CREATE TRIGGER task_comments_updated_at
BEFORE UPDATE ON task_comments
FOR EACH ROW
EXECUTE FUNCTION update_updated_at();

-- +goose Down

DROP TRIGGER IF EXISTS task_comments_updated_at ON task_comments;
DROP TABLE IF EXISTS task_comments;

ALTER TABLE tasks
DROP CONSTRAINT IF EXISTS unique_tasks_organization_id_id;

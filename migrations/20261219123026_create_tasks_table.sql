
-- +goose Up

CREATE TABLE tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    organization_id UUID NOT NULL,
    project_id UUID NOT NULL,

    title VARCHAR(255) NOT NULL,
    description TEXT,

    status VARCHAR(20) NOT NULL DEFAULT 'todo',
    priority VARCHAR(20) NOT NULL DEFAULT 'medium',

    assignee_id UUID,
    due_date TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT tasks_valid_status
        CHECK (status IN (
            'todo',
            'in_progress',
            'in_review',
            'completed',
            'cancelled'
        )),

    CONSTRAINT tasks_valid_priority
        CHECK (priority IN (
            'low',
            'medium',
            'high',
            'urgent'
        )),

    CONSTRAINT tasks_project_organization_fk
        FOREIGN KEY (organization_id, project_id)
        REFERENCES projects (organization_id, id)
        ON DELETE CASCADE,

    CONSTRAINT tasks_assignee_organization_fk
        FOREIGN KEY (organization_id, assignee_id)
        REFERENCES organization_members (organization_id, user_id)
        ON DELETE SET NULL (assignee_id)
);

CREATE INDEX idx_tasks_organization_project
    ON tasks (organization_id, project_id);

CREATE INDEX idx_tasks_assignee
    ON tasks (organization_id, assignee_id)
    WHERE assignee_id IS NOT NULL;

CREATE INDEX idx_tasks_status
    ON tasks (organization_id, project_id, status);

CREATE TRIGGER tasks_updated_at
BEFORE UPDATE ON tasks
FOR EACH ROW
EXECUTE FUNCTION update_updated_at();


-- +goose Down

DROP TABLE IF EXISTS tasks;

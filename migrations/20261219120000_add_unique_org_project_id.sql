-- +goose Up

ALTER TABLE projects
ADD CONSTRAINT unique_projects_organization_id_id
UNIQUE (organization_id, id);


-- +goose Down

ALTER TABLE projects
DROP CONSTRAINT IF EXISTS unique_projects_organization_id_id;
package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

var ErrProjectNotFound = errors.New("project not found")

type ProjectRepository struct {
	pool *pgxpool.Pool
}

func NewProjectRepository(pool *pgxpool.Pool) *ProjectRepository {
	return &ProjectRepository{
		pool: pool,
	}
}

func (r *ProjectRepository) CreateProject(ctx context.Context, project Project) (*Project, error) {
	query := `
		INSERT INTO projects (organization_id, name, description) VALUES ($1, $2, $3) RETURNING id, created_at, updated_at
	`

	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, project.OrganizationID, project.Name, project.Description).Scan(&project.ID, &project.CreatedAt, &project.UpdatedAt)

	if err != nil {
		return nil, fmt.Errorf("error creating project: %w", err)
	}

	return &project, nil

}

func (r *ProjectRepository) GetProjectByID(ctx context.Context, organizationID, projectID string) (*Project, error) {
	var project Project
	query := `
		SELECT id, organization_id, name, description, created_at, updated_at FROM projects WHERE organization_id = $1 AND id = $2
	`

	err := database.Conn(ctx, r.pool).QueryRow(
		ctx,
		query,
		organizationID,
		projectID,
	).Scan(
		&project.ID,
		&project.OrganizationID,
		&project.Name,
		&project.Description,
		&project.CreatedAt,
		&project.UpdatedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProjectNotFound
		}
		return nil, fmt.Errorf("error getting project: %w", err)
	}

	return &project, nil
}

func (r *ProjectRepository) ListProjects(ctx context.Context, organizationID string) ([]Project, error) {
	query := `SELECT id, organization_id, name, description, created_at, updated_at FROM projects WHERE organization_id = $1 ORDER BY created_at DESC`

	rows, err := database.Conn(ctx, r.pool).Query(ctx, query, organizationID)

	if err != nil {
		return nil, fmt.Errorf("error getting projects: %w", err)
	}
	defer rows.Close()

	projects := make([]Project, 0)

	for rows.Next() {
		var project Project
		if err := rows.Scan(
			&project.ID,
			&project.OrganizationID,
			&project.Name,
			&project.Description,
			&project.CreatedAt,
			&project.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("error getting projects: %w", err)
		}

		projects = append(projects, project)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error getting projects: %w", err)
	}

	return projects, nil
}

func (r *ProjectRepository) UpdateProject(
	ctx context.Context,
	organizationID, projectID, name, description string,
) (*Project, error) {
	query := `
		UPDATE projects
		SET name = $1, description = $2
		WHERE organization_id = $3 AND id = $4
		RETURNING id, organization_id, name, description, created_at, updated_at
	`

	var project Project

	err := database.Conn(ctx, r.pool).QueryRow(
		ctx,
		query,
		name,
		description,
		organizationID,
		projectID,
	).Scan(
		&project.ID,
		&project.OrganizationID,
		&project.Name,
		&project.Description,
		&project.CreatedAt,
		&project.UpdatedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProjectNotFound
		}

		return nil, fmt.Errorf("error updating project: %w", err)
	}

	return &project, nil
}

func (r *ProjectRepository) DeleteProject(
	ctx context.Context,
	organizationID, projectID string,
) error {
	query := `
		DELETE FROM projects
		WHERE organization_id = $1 AND id = $2
	`

	result, err := database.Conn(ctx, r.pool).Exec(
		ctx,
		query,
		organizationID,
		projectID,
	)

	if err != nil {
		return fmt.Errorf("error deleting project: %w", err)
	}

	if result.RowsAffected() == 0 {
		return ErrProjectNotFound
	}

	return nil
}

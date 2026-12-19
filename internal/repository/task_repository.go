package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Task struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	ProjectID      pgtype.UUID
	Title          string
	Description    string
	Status         string
	Priority       string
	AssigneeID     pgtype.UUID
	DueDate        pgtype.Timestamptz
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}

var ErrTaskNotFound = errors.New("task not found")

type TaskRepository struct {
	pool *pgxpool.Pool
}

func NewTaskRepository(pool *pgxpool.Pool) *TaskRepository {
	return &TaskRepository{
		pool: pool,
	}
}

func (r *TaskRepository) CreateTask(
	ctx context.Context,
	task Task,
) (*Task, error) {
	query := `
        INSERT INTO tasks (
            organization_id,
            project_id,
            title,
            description,
            status,
            priority,
            assignee_id,
            due_date
        )
        VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
        RETURNING
            id,
            organization_id,
            project_id,
            title,
            description,
            status,
            priority,
            assignee_id,
            due_date,
            created_at,
            updated_at
    `

	createdTask := &Task{}

	err := r.pool.QueryRow(
		ctx,
		query,
		task.OrganizationID,
		task.ProjectID,
		task.Title,
		task.Description,
		task.Status,
		task.Priority,
		task.AssigneeID,
		task.DueDate,
	).Scan(
		&createdTask.ID,
		&createdTask.OrganizationID,
		&createdTask.ProjectID,
		&createdTask.Title,
		&createdTask.Description,
		&createdTask.Status,
		&createdTask.Priority,
		&createdTask.AssigneeID,
		&createdTask.DueDate,
		&createdTask.CreatedAt,
		&createdTask.UpdatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to create task: %w", err)
	}

	return createdTask, nil
}

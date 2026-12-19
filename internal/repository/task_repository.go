package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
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

type TaskListFilter struct {
	OrganizationID string
	ProjectID      string
	Status         string
	Priority       string
	AssigneeID     string
	Search         string
	Limit          int
	Offset         int
}

type TaskUpdateParams struct {
	TitleSet       bool
	Title          string
	DescriptionSet bool
	Description    pgtype.Text
	StatusSet      bool
	Status         string
	PrioritySet    bool
	Priority       string
	AssigneeIDSet  bool
	AssigneeID     pgtype.UUID
	DueDateSet     bool
	DueDate        pgtype.Timestamptz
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

func scanTask(row pgx.Row) (*Task, error) {
	var task Task

	err := row.Scan(
		&task.ID,
		&task.OrganizationID,
		&task.ProjectID,
		&task.Title,
		&task.Description,
		&task.Status,
		&task.Priority,
		&task.AssigneeID,
		&task.DueDate,
		&task.CreatedAt,
		&task.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	return &task, nil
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
            COALESCE(description, ''),
            status,
            priority,
            assignee_id,
            due_date,
            created_at,
            updated_at
    `

	createdTask, err := scanTask(database.Conn(ctx, r.pool).QueryRow(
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
	))
	if err != nil {
		return nil, fmt.Errorf("failed to create task: %w", err)
	}

	return createdTask, nil
}

// GetTaskByID retrieves a single task scoped by organization and project ID.
func (r *TaskRepository) GetTaskByID(
	ctx context.Context,
	organizationID, projectID, taskID string,
) (*Task, error) {
	query := `
        SELECT
            id,
            organization_id,
            project_id,
            title,
            COALESCE(description, ''),
            status,
            priority,
            assignee_id,
            due_date,
            created_at,
            updated_at
        FROM tasks
        WHERE organization_id = $1
          AND project_id = $2
          AND id = $3
    `

	task, err := scanTask(database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID, projectID, taskID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTaskNotFound
		}
		return nil, fmt.Errorf("failed to get task: %w", err)
	}

	return task, nil
}

var searchReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ListTasks retrieves filtered and paginated tasks scoped to an organization and project.
func (r *TaskRepository) ListTasks(
	ctx context.Context,
	filter TaskListFilter,
) ([]Task, int, error) {
	conditions := []string{
		"organization_id = $1",
		"project_id = $2",
	}
	args := []any{
		filter.OrganizationID,
		filter.ProjectID,
	}

	if filter.Status != "" {
		args = append(args, filter.Status)
		conditions = append(conditions, fmt.Sprintf("status = $%d", len(args)))
	}

	if filter.Priority != "" {
		args = append(args, filter.Priority)
		conditions = append(conditions, fmt.Sprintf("priority = $%d", len(args)))
	}

	if filter.AssigneeID != "" {
		args = append(args, filter.AssigneeID)
		conditions = append(conditions, fmt.Sprintf("assignee_id = $%d", len(args)))
	}

	if filter.Search != "" {
		escaped := searchReplacer.Replace(filter.Search)
		args = append(args, "%"+escaped+"%")
		conditions = append(conditions, fmt.Sprintf(`title ILIKE $%d ESCAPE '\'`, len(args)))
	}

	whereClause := strings.Join(conditions, " AND ")

	countQuery := "SELECT COUNT(*) FROM tasks WHERE " + whereClause

	var total int
	if err := database.Conn(ctx, r.pool).QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count tasks: %w", err)
	}

	if total == 0 {
		return make([]Task, 0), 0, nil
	}

	limitArgPos := len(args) + 1
	offsetArgPos := len(args) + 2
	listArgs := append(args, filter.Limit, filter.Offset)

	listQuery := fmt.Sprintf(`
        SELECT
            id,
            organization_id,
            project_id,
            title,
            COALESCE(description, ''),
            status,
            priority,
            assignee_id,
            due_date,
            created_at,
            updated_at
        FROM tasks
        WHERE %s
        ORDER BY created_at DESC, id DESC
        LIMIT $%d OFFSET $%d
    `, whereClause, limitArgPos, offsetArgPos)

	rows, err := database.Conn(ctx, r.pool).Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan task: %w", err)
		}
		tasks = append(tasks, *task)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate tasks: %w", err)
	}

	return tasks, total, nil
}

// UpdateTask atomically updates specified task fields scoped by organization, project, and task ID.
func (r *TaskRepository) UpdateTask(
	ctx context.Context,
	organizationID, projectID, taskID string,
	params TaskUpdateParams,
) (*Task, error) {
	query := `
        UPDATE tasks
        SET
            title       = CASE WHEN $4::boolean THEN $5 ELSE title END,
            description = CASE WHEN $6::boolean THEN $7 ELSE description END,
            status      = CASE WHEN $8::boolean THEN $9 ELSE status END,
            priority    = CASE WHEN $10::boolean THEN $11 ELSE priority END,
            assignee_id = CASE WHEN $12::boolean THEN $13 ELSE assignee_id END,
            due_date    = CASE WHEN $14::boolean THEN $15 ELSE due_date END
        WHERE organization_id = $1
          AND project_id = $2
          AND id = $3
        RETURNING
            id,
            organization_id,
            project_id,
            title,
            COALESCE(description, ''),
            status,
            priority,
            assignee_id,
            due_date,
            created_at,
            updated_at
    `

	task, err := scanTask(database.Conn(ctx, r.pool).QueryRow(
		ctx,
		query,
		organizationID,
		projectID,
		taskID,
		params.TitleSet,
		params.Title,
		params.DescriptionSet,
		params.Description,
		params.StatusSet,
		params.Status,
		params.PrioritySet,
		params.Priority,
		params.AssigneeIDSet,
		params.AssigneeID,
		params.DueDateSet,
		params.DueDate,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTaskNotFound
		}
		return nil, fmt.Errorf("failed to update task: %w", err)
	}

	return task, nil
}

// DeleteTask removes a task scoped by organization, project, and task ID.
func (r *TaskRepository) DeleteTask(
	ctx context.Context,
	organizationID, projectID, taskID string,
) error {
	query := `
        DELETE FROM tasks
        WHERE organization_id = $1
          AND project_id = $2
          AND id = $3
    `

	result, err := database.Conn(ctx, r.pool).Exec(ctx, query, organizationID, projectID, taskID)
	if err != nil {
		return fmt.Errorf("failed to delete task: %w", err)
	}

	if result.RowsAffected() == 0 {
		return ErrTaskNotFound
	}

	return nil
}

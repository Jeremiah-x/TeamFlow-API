package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

type TaskProjectSummary struct {
	ID   pgtype.UUID
	Name string
}

type OrganizationTask struct {
	Task
	Project TaskProjectSummary
}

type TaskListFilter struct {
	OrganizationID string
	ProjectID      string
	Status         string
	Priority       string
	AssigneeID     string
	Search         string
	DueBefore      *time.Time
	DueAfter       *time.Time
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

func buildTaskFilterConditions(filter TaskListFilter, alias string) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}

	conditions := []string{
		prefix + "organization_id = $1",
	}
	args := []any{
		filter.OrganizationID,
	}

	if filter.ProjectID != "" {
		args = append(args, filter.ProjectID)
		conditions = append(conditions, fmt.Sprintf("%sproject_id = $%d", prefix, len(args)))
	}

	if filter.Status != "" {
		args = append(args, filter.Status)
		conditions = append(conditions, fmt.Sprintf("%sstatus = $%d", prefix, len(args)))
	}

	if filter.Priority != "" {
		args = append(args, filter.Priority)
		conditions = append(conditions, fmt.Sprintf("%spriority = $%d", prefix, len(args)))
	}

	if filter.AssigneeID != "" {
		args = append(args, filter.AssigneeID)
		conditions = append(conditions, fmt.Sprintf("%sassignee_id = $%d", prefix, len(args)))
	}

	if filter.Search != "" {
		escaped := searchReplacer.Replace(filter.Search)
		args = append(args, "%"+escaped+"%")
		conditions = append(conditions, fmt.Sprintf(`%stitle ILIKE $%d ESCAPE '\'`, prefix, len(args)))
	}

	if filter.DueBefore != nil {
		args = append(args, *filter.DueBefore)
		conditions = append(conditions, fmt.Sprintf("%sdue_date < $%d", prefix, len(args)))
	}

	if filter.DueAfter != nil {
		args = append(args, *filter.DueAfter)
		conditions = append(conditions, fmt.Sprintf("%sdue_date > $%d", prefix, len(args)))
	}

	return strings.Join(conditions, " AND "), args
}

// ListTasks retrieves filtered and paginated tasks scoped to an organization and project.
func (r *TaskRepository) ListTasks(
	ctx context.Context,
	filter TaskListFilter,
) ([]Task, int, error) {
	whereClause, args := buildTaskFilterConditions(filter, "")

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

// ListOrganizationTasks retrieves filtered and paginated tasks across all projects in an organization,
// joined with each task's owning project summary.
func (r *TaskRepository) ListOrganizationTasks(
	ctx context.Context,
	filter TaskListFilter,
) ([]OrganizationTask, int, error) {
	whereClause, args := buildTaskFilterConditions(filter, "t")

	countQuery := "SELECT COUNT(*) FROM tasks t WHERE " + whereClause

	var total int
	if err := database.Conn(ctx, r.pool).QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count organization tasks: %w", err)
	}

	if total == 0 {
		return make([]OrganizationTask, 0), 0, nil
	}

	limitArgPos := len(args) + 1
	offsetArgPos := len(args) + 2
	listArgs := append(args, filter.Limit, filter.Offset)

	listQuery := fmt.Sprintf(`
        SELECT
            t.id,
            t.organization_id,
            t.project_id,
            p.id,
            p.name,
            t.title,
            COALESCE(t.description, ''),
            t.status,
            t.priority,
            t.assignee_id,
            t.due_date,
            t.created_at,
            t.updated_at
        FROM tasks t
        INNER JOIN projects p
            ON p.organization_id = t.organization_id
           AND p.id = t.project_id
        WHERE %s
        ORDER BY t.created_at DESC, t.id DESC
        LIMIT $%d OFFSET $%d
    `, whereClause, limitArgPos, offsetArgPos)

	rows, err := database.Conn(ctx, r.pool).Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list organization tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]OrganizationTask, 0)
	for rows.Next() {
		var item OrganizationTask
		if err := rows.Scan(
			&item.ID,
			&item.OrganizationID,
			&item.ProjectID,
			&item.Project.ID,
			&item.Project.Name,
			&item.Title,
			&item.Description,
			&item.Status,
			&item.Priority,
			&item.AssigneeID,
			&item.DueDate,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("failed to scan organization task: %w", err)
		}
		tasks = append(tasks, item)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate organization tasks: %w", err)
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

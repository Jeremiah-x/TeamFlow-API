package repository

import (
"context"
"errors"
"fmt"
"strings"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgtype"
    "github.com/jackc/pgx/v5/pgxpool"

)

type Task struct {
ID pgtype.UUID
OrganizationID pgtype.UUID
ProjectID pgtype.UUID
Title string
Description string
Status string
Priority string
AssigneeID pgtype.UUID
DueDate pgtype.Timestamptz
CreatedAt pgtype.Timestamptz
UpdatedAt pgtype.Timestamptz
}

type TaskListFilter struct {
OrganizationID string
ProjectID string
Status string
Priority string
AssigneeID string
Search string
Limit int
Offset int
}

type TaskUpdateParams struct {
TitleSet bool
Title string
DescriptionSet bool
Description pgtype.Text
StatusSet bool
Status string
PrioritySet bool
Priority string
AssigneeIDSet bool
AssigneeID pgtype.UUID
DueDateSet bool
DueDate pgtype.Timestamptz
}

var ErrTaskNotFound = errors.New("task not found")

type TaskRepository struct {
pool \*pgxpool.Pool
}

func NewTaskRepository(pool *pgxpool.Pool) *TaskRepository {
return &TaskRepository{
pool: pool,
}
}

func scanTask(row pgx.Row) (\*Task, error) {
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
query := `         INSERT INTO tasks (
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

    createdTask, err := scanTask(r.pool.QueryRow(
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
query := `         SELECT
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

    task, err := scanTask(r.pool.QueryRow(ctx, query, organizationID, projectID, taskID))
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
func (r \*TaskRepository) ListTasks(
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
    if err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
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

    rows, err := r.pool.Query(ctx, listQuery, listArgs...)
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
query := `         UPDATE tasks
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

    task, err := scanTask(r.pool.QueryRow(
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
func (r \*TaskRepository) DeleteTask(
ctx context.Context,
organizationID, projectID, taskID string,
) error {
query := `         DELETE FROM tasks
        WHERE organization_id = $1
          AND project_id = $2
          AND id = $3
    `

    result, err := r.pool.Exec(ctx, query, organizationID, projectID, taskID)
    if err != nil {
    	return fmt.Errorf("failed to delete task: %w", err)
    }

    if result.RowsAffected() == 0 {
    	return ErrTaskNotFound
    }

    return nil

}

package repository_test

import (
"context"
"errors"
"fmt"
"testing"
"time"

    "github.com/jackc/pgx/v5/pgtype"
    "github.com/jackc/pgx/v5/pgxpool"

    "github.com/jeremiah-x2/teamflow-api/internal/database"
    "github.com/jeremiah-x2/teamflow-api/internal/repository"

)

type taskTestEnv struct {
pool *pgxpool.Pool
taskRepo *repository.TaskRepository
projectRepo \*repository.ProjectRepository
}

func setupTaskTestEnv(t *testing.T) *taskTestEnv {
t.Helper()

    ctx := context.Background()
    pool, err := database.NewPostgresPool(ctx, dbURL)
    if err != nil {
    	t.Fatalf("failed to create database pool: %v", err)
    }
    t.Cleanup(pool.Close)

    return &taskTestEnv{
    	pool:        pool,
    	taskRepo:    repository.NewTaskRepository(pool),
    	projectRepo: repository.NewProjectRepository(pool),
    }

}

func createTestUserAndMember(t *testing.T, pool *pgxpool.Pool, orgID string, role string) string {
t.Helper()

    email := fmt.Sprintf("task-test-user-%d@example.com", time.Now().UnixNano())
    var userID pgtype.UUID

    err := pool.QueryRow(
    	context.Background(),
    	`INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, $3) RETURNING id`,
    	email,
    	"fake_hash",
    	"Task Test User",
    ).Scan(&userID)
    if err != nil {
    	t.Fatalf("failed to create test user: %v", err)
    }

    t.Cleanup(func() {
    	if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", userID); err != nil {
    		t.Errorf("failed to clean up test user: %v", err)
    	}
    })

    if orgID != "" {
    	_, err = pool.Exec(
    		context.Background(),
    		`INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, $3)`,
    		orgID,
    		userID,
    		role,
    	)
    	if err != nil {
    		t.Fatalf("failed to add organization member: %v", err)
    	}
    }

    return userID.String()

}

func parseUUID(t \*testing.T, raw string) pgtype.UUID {
t.Helper()
var id pgtype.UUID
if err := id.Scan(raw); err != nil {
t.Fatalf("failed to scan UUID %q: %v", raw, err)
}
return id
}

func createTestTask(
t *testing.T,
repo *repository.TaskRepository,
orgID, projectID, title, status, priority string,
assigneeID pgtype.UUID,
dueDate pgtype.Timestamptz,
) \*repository.Task {
t.Helper()

    task := repository.Task{
    	OrganizationID: parseUUID(t, orgID),
    	ProjectID:      parseUUID(t, projectID),
    	Title:          title,
    	Description:    "Test task description",
    	Status:         status,
    	Priority:       priority,
    	AssigneeID:     assigneeID,
    	DueDate:        dueDate,
    }

    created, err := repo.CreateTask(context.Background(), task)
    if err != nil {
    	t.Fatalf("failed to create test task: %v", err)
    }
    return created

}

func TestCreateTask(t \*testing.T) {
env := setupTaskTestEnv(t)
orgID := createTestOrganization(t, env.pool)
proj := createTestProject(t, env.projectRepo, orgID, "Task Test Project")
userID := createTestUserAndMember(t, env.pool, orgID, "member")

    due := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

    t.Run("with assignee and due date", func(t *testing.T) {
    	task := repository.Task{
    		OrganizationID: parseUUID(t, orgID),
    		ProjectID:      proj.ID,
    		Title:          "Implement task CRUD",
    		Description:    "Build all endpoints",
    		Status:         "todo",
    		Priority:       "high",
    		AssigneeID:     parseUUID(t, userID),
    		DueDate:        pgtype.Timestamptz{Time: due, Valid: true},
    	}

    	created, err := env.taskRepo.CreateTask(context.Background(), task)
    	if err != nil {
    		t.Fatalf("CreateTask failed: %v", err)
    	}

    	if !created.ID.Valid {
    		t.Fatal("expected valid task ID")
    	}
    	if !created.CreatedAt.Valid || !created.UpdatedAt.Valid {
    		t.Fatal("expected valid timestamps")
    	}
    	if created.Title != task.Title || created.Description != task.Description {
    		t.Errorf("unexpected title/description: %+v", created)
    	}
    	if created.Status != "todo" || created.Priority != "high" {
    		t.Errorf("unexpected status/priority: %s/%s", created.Status, created.Priority)
    	}
    	if !created.AssigneeID.Valid || created.AssigneeID.String() != userID {
    		t.Errorf("expected assignee %s, got %+v", userID, created.AssigneeID)
    	}
    	if !created.DueDate.Valid || !created.DueDate.Time.Equal(due) {
    		t.Errorf("expected due date %v, got %+v", due, created.DueDate)
    	}
    })

    t.Run("with nullable assignee and due date omitted", func(t *testing.T) {
    	task := repository.Task{
    		OrganizationID: parseUUID(t, orgID),
    		ProjectID:      proj.ID,
    		Title:          "Unassigned task",
    		Status:         "in_progress",
    		Priority:       "medium",
    	}

    	created, err := env.taskRepo.CreateTask(context.Background(), task)
    	if err != nil {
    		t.Fatalf("CreateTask failed: %v", err)
    	}

    	if created.AssigneeID.Valid {
    		t.Errorf("expected invalid/null AssigneeID, got %v", created.AssigneeID)
    	}
    	if created.DueDate.Valid {
    		t.Errorf("expected invalid/null DueDate, got %v", created.DueDate)
    	}
    })

    t.Run("rejects project from another organization", func(t *testing.T) {
    	otherOrgID := createTestOrganization(t, env.pool)
    	otherProj := createTestProject(t, env.projectRepo, otherOrgID, "Other Org Project")

    	task := repository.Task{
    		OrganizationID: parseUUID(t, orgID),
    		ProjectID:      otherProj.ID,
    		Title:          "Cross-tenant task",
    		Status:         "todo",
    		Priority:       "medium",
    	}

    	_, err := env.taskRepo.CreateTask(context.Background(), task)
    	constraint, ok := database.ForeignKeyViolation(err)
    	if !ok || constraint != "tasks_project_organization_fk" {
    		t.Fatalf("expected tasks_project_organization_fk violation, got err=%v", err)
    	}
    })

    t.Run("rejects assignee who is not an organization member", func(t *testing.T) {
    	outsiderID := createTestUserAndMember(t, env.pool, "", "")

    	task := repository.Task{
    		OrganizationID: parseUUID(t, orgID),
    		ProjectID:      proj.ID,
    		Title:          "Cross-org assignee task",
    		Status:         "todo",
    		Priority:       "medium",
    		AssigneeID:     parseUUID(t, outsiderID),
    	}

    	_, err := env.taskRepo.CreateTask(context.Background(), task)
    	constraint, ok := database.ForeignKeyViolation(err)
    	if !ok || constraint != "tasks_assignee_organization_fk" {
    		t.Fatalf("expected tasks_assignee_organization_fk violation, got err=%v", err)
    	}
    })

}

func TestGetTaskByID(t \*testing.T) {
env := setupTaskTestEnv(t)
orgAID := createTestOrganization(t, env.pool)
orgBID := createTestOrganization(t, env.pool)
projA1 := createTestProject(t, env.projectRepo, orgAID, "Project A1")
projA2 := createTestProject(t, env.projectRepo, orgAID, "Project A2")
projB := createTestProject(t, env.projectRepo, orgBID, "Project B")

    created := createTestTask(
    	t,
    	env.taskRepo,
    	orgAID,
    	projA1.ID.String(),
    	"Scoped task",
    	"todo",
    	"medium",
    	pgtype.UUID{},
    	pgtype.Timestamptz{},
    )

    t.Run("retrieves task within org and project", func(t *testing.T) {
    	got, err := env.taskRepo.GetTaskByID(context.Background(), orgAID, projA1.ID.String(), created.ID.String())
    	if err != nil {
    		t.Fatalf("GetTaskByID failed: %v", err)
    	}
    	if got.ID != created.ID || got.Title != created.Title {
    		t.Errorf("unexpected task: %+v", got)
    	}
    })

    t.Run("returns ErrTaskNotFound for wrong project in same org", func(t *testing.T) {
    	_, err := env.taskRepo.GetTaskByID(context.Background(), orgAID, projA2.ID.String(), created.ID.String())
    	if !errors.Is(err, repository.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound, got %v", err)
    	}
    })

    t.Run("returns ErrTaskNotFound for wrong organization", func(t *testing.T) {
    	_, err := env.taskRepo.GetTaskByID(context.Background(), orgBID, projB.ID.String(), created.ID.String())
    	if !errors.Is(err, repository.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound, got %v", err)
    	}
    })

    t.Run("returns ErrTaskNotFound for nonexistent task ID", func(t *testing.T) {
    	_, err := env.taskRepo.GetTaskByID(context.Background(), orgAID, projA1.ID.String(), "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c")
    	if !errors.Is(err, repository.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound, got %v", err)
    	}
    })

}

func TestListTasks(t \*testing.T) {
env := setupTaskTestEnv(t)
orgAID := createTestOrganization(t, env.pool)
orgBID := createTestOrganization(t, env.pool)
projA1 := createTestProject(t, env.projectRepo, orgAID, "Project A1")
projA2 := createTestProject(t, env.projectRepo, orgAID, "Project A2")
projB := createTestProject(t, env.projectRepo, orgBID, "Project B")

    user1 := createTestUserAndMember(t, env.pool, orgAID, "member")
    user2 := createTestUserAndMember(t, env.pool, orgAID, "admin")

    createTestTask(t, env.taskRepo, orgAID, projA1.ID.String(), "Auth middleware 100% done", "in_progress", "high", parseUUID(t, user1), pgtype.Timestamptz{})
    time.Sleep(5 * time.Millisecond)
    createTestTask(t, env.taskRepo, orgAID, projA1.ID.String(), "Implement auth login", "in_progress", "urgent", parseUUID(t, user1), pgtype.Timestamptz{})
    time.Sleep(5 * time.Millisecond)
    createTestTask(t, env.taskRepo, orgAID, projA1.ID.String(), "Write project docs", "todo", "low", parseUUID(t, user2), pgtype.Timestamptz{})
    time.Sleep(5 * time.Millisecond)
    newest := createTestTask(t, env.taskRepo, orgAID, projA1.ID.String(), "Auth token refresh", "completed", "high", pgtype.UUID{}, pgtype.Timestamptz{})

    // Tasks in another project / another org must never leak.
    createTestTask(t, env.taskRepo, orgAID, projA2.ID.String(), "Auth other project", "in_progress", "high", parseUUID(t, user1), pgtype.Timestamptz{})
    createTestTask(t, env.taskRepo, orgBID, projB.ID.String(), "Auth other org", "in_progress", "high", pgtype.UUID{}, pgtype.Timestamptz{})

    t.Run("lists all tasks in project newest first with pagination", func(t *testing.T) {
    	tasks, total, err := env.taskRepo.ListTasks(context.Background(), repository.TaskListFilter{
    		OrganizationID: orgAID,
    		ProjectID:      projA1.ID.String(),
    		Limit:          2,
    		Offset:         0,
    	})
    	if err != nil {
    		t.Fatalf("ListTasks failed: %v", err)
    	}
    	if total != 4 {
    		t.Fatalf("expected total 4, got %d", total)
    	}
    	if len(tasks) != 2 {
    		t.Fatalf("expected 2 tasks, got %d", len(tasks))
    	}
    	if tasks[0].ID != newest.ID {
    		t.Errorf("expected newest task first (%s), got %s", newest.ID.String(), tasks[0].ID.String())
    	}
    })

    t.Run("combines status, priority, assignee, and search filters", func(t *testing.T) {
    	tasks, total, err := env.taskRepo.ListTasks(context.Background(), repository.TaskListFilter{
    		OrganizationID: orgAID,
    		ProjectID:      projA1.ID.String(),
    		Status:         "in_progress",
    		Priority:       "urgent",
    		AssigneeID:     user1,
    		Search:         "login",
    		Limit:          20,
    		Offset:         0,
    	})
    	if err != nil {
    		t.Fatalf("ListTasks failed: %v", err)
    	}
    	if total != 1 || len(tasks) != 1 {
    		t.Fatalf("expected 1 matching task, got total=%d len=%d", total, len(tasks))
    	}
    	if tasks[0].Title != "Implement auth login" {
    		t.Errorf("unexpected task title: %q", tasks[0].Title)
    	}
    })

    t.Run("escapes LIKE wildcards in search", func(t *testing.T) {
    	tasks, total, err := env.taskRepo.ListTasks(context.Background(), repository.TaskListFilter{
    		OrganizationID: orgAID,
    		ProjectID:      projA1.ID.String(),
    		Search:         "100%",
    		Limit:          20,
    		Offset:         0,
    	})
    	if err != nil {
    		t.Fatalf("ListTasks failed: %v", err)
    	}
    	if total != 1 || len(tasks) != 1 {
    		t.Fatalf("expected 1 task matching literal 100%%, got total=%d len=%d", total, len(tasks))
    	}
    })

    t.Run("returns empty slice when no tasks match", func(t *testing.T) {
    	tasks, total, err := env.taskRepo.ListTasks(context.Background(), repository.TaskListFilter{
    		OrganizationID: orgAID,
    		ProjectID:      projA1.ID.String(),
    		Status:         "cancelled",
    		Limit:          20,
    		Offset:         0,
    	})
    	if err != nil {
    		t.Fatalf("ListTasks failed: %v", err)
    	}
    	if tasks == nil || len(tasks) != 0 || total != 0 {
    		t.Fatalf("expected empty non-nil slice and total=0, got tasks=%v total=%d", tasks, total)
    	}
    })

}

func TestUpdateTask(t \*testing.T) {
env := setupTaskTestEnv(t)
orgID := createTestOrganization(t, env.pool)
otherOrgID := createTestOrganization(t, env.pool)
proj := createTestProject(t, env.projectRepo, orgID, "Update Project")
otherProj := createTestProject(t, env.projectRepo, orgID, "Other Project")
userID := createTestUserAndMember(t, env.pool, orgID, "member")

    due := time.Date(2027, 2, 1, 9, 30, 0, 0, time.UTC)
    created := createTestTask(
    	t,
    	env.taskRepo,
    	orgID,
    	proj.ID.String(),
    	"Original title",
    	"todo",
    	"low",
    	parseUUID(t, userID),
    	pgtype.Timestamptz{Time: due, Valid: true},
    )

    t.Run("updates supplied fields and preserves omitted fields", func(t *testing.T) {
    	time.Sleep(10 * time.Millisecond)

    	updated, err := env.taskRepo.UpdateTask(
    		context.Background(),
    		orgID,
    		proj.ID.String(),
    		created.ID.String(),
    		repository.TaskUpdateParams{
    			TitleSet:  true,
    			Title:     "Updated title",
    			StatusSet: true,
    			Status:    "in_progress",
    		},
    	)
    	if err != nil {
    		t.Fatalf("UpdateTask failed: %v", err)
    	}

    	if updated.Title != "Updated title" || updated.Status != "in_progress" {
    		t.Errorf("unexpected updated fields: %+v", updated)
    	}
    	if updated.Priority != "low" {
    		t.Errorf("expected omitted priority to remain low, got %q", updated.Priority)
    	}
    	if !updated.AssigneeID.Valid || updated.AssigneeID.String() != userID {
    		t.Errorf("expected omitted assignee to remain %s, got %+v", userID, updated.AssigneeID)
    	}
    	if !updated.DueDate.Valid || !updated.DueDate.Time.Equal(due) {
    		t.Errorf("expected omitted due_date to remain %v, got %+v", due, updated.DueDate)
    	}
    	if !updated.UpdatedAt.Time.After(created.UpdatedAt.Time) {
    		t.Errorf("expected updated_at to advance")
    	}
    })

    t.Run("clears nullable assignee_id, due_date, and description", func(t *testing.T) {
    	updated, err := env.taskRepo.UpdateTask(
    		context.Background(),
    		orgID,
    		proj.ID.String(),
    		created.ID.String(),
    		repository.TaskUpdateParams{
    			DescriptionSet: true,
    			Description:    pgtype.Text{Valid: false},
    			AssigneeIDSet:  true,
    			AssigneeID:     pgtype.UUID{Valid: false},
    			DueDateSet:     true,
    			DueDate:        pgtype.Timestamptz{Valid: false},
    		},
    	)
    	if err != nil {
    		t.Fatalf("UpdateTask failed: %v", err)
    	}

    	if updated.Description != "" {
    		t.Errorf("expected cleared description to scan as empty string, got %q", updated.Description)
    	}
    	if updated.AssigneeID.Valid {
    		t.Errorf("expected assignee_id to be cleared, got %+v", updated.AssigneeID)
    	}
    	if updated.DueDate.Valid {
    		t.Errorf("expected due_date to be cleared, got %+v", updated.DueDate)
    	}
    })

    t.Run("enforces organization and project scoping", func(t *testing.T) {
    	_, err := env.taskRepo.UpdateTask(
    		context.Background(),
    		orgID,
    		otherProj.ID.String(),
    		created.ID.String(),
    		repository.TaskUpdateParams{TitleSet: true, Title: "Hacked"},
    	)
    	if !errors.Is(err, repository.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound for wrong project, got %v", err)
    	}

    	_, err = env.taskRepo.UpdateTask(
    		context.Background(),
    		otherOrgID,
    		proj.ID.String(),
    		created.ID.String(),
    		repository.TaskUpdateParams{TitleSet: true, Title: "Hacked"},
    	)
    	if !errors.Is(err, repository.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound for wrong org, got %v", err)
    	}
    })

}

func TestDeleteTask_AndCascades(t \*testing.T) {
env := setupTaskTestEnv(t)
orgID := createTestOrganization(t, env.pool)
otherOrgID := createTestOrganization(t, env.pool)
proj := createTestProject(t, env.projectRepo, orgID, "Delete Project")
userID := createTestUserAndMember(t, env.pool, orgID, "member")

    task := createTestTask(
    	t,
    	env.taskRepo,
    	orgID,
    	proj.ID.String(),
    	"Task to delete",
    	"todo",
    	"medium",
    	parseUUID(t, userID),
    	pgtype.Timestamptz{},
    )

    // Deleting member from organization_members sets assignee_id to NULL rather than deleting task.
    if _, err := env.pool.Exec(context.Background(), "DELETE FROM organization_members WHERE organization_id = $1 AND user_id = $2", orgID, userID); err != nil {
    	t.Fatalf("failed to remove member: %v", err)
    }

    got, err := env.taskRepo.GetTaskByID(context.Background(), orgID, proj.ID.String(), task.ID.String())
    if err != nil {
    	t.Fatalf("expected task to remain after member removal: %v", err)
    }
    if got.AssigneeID.Valid {
    	t.Errorf("expected assignee_id to be set NULL when member removed, got %+v", got.AssigneeID)
    }

    // Wrong org cannot delete.
    err = env.taskRepo.DeleteTask(context.Background(), otherOrgID, proj.ID.String(), task.ID.String())
    if !errors.Is(err, repository.ErrTaskNotFound) {
    	t.Fatalf("expected ErrTaskNotFound for wrong org delete, got %v", err)
    }

    // Correct org and project deletes successfully.
    if err := env.taskRepo.DeleteTask(context.Background(), orgID, proj.ID.String(), task.ID.String()); err != nil {
    	t.Fatalf("DeleteTask failed: %v", err)
    }

    err = env.taskRepo.DeleteTask(context.Background(), orgID, proj.ID.String(), task.ID.String())
    if !errors.Is(err, repository.ErrTaskNotFound) {
    	t.Fatalf("expected ErrTaskNotFound on second delete, got %v", err)
    }

    // Deleting project cascades tasks.
    task2 := createTestTask(t, env.taskRepo, orgID, proj.ID.String(), "Cascaded task", "todo", "low", pgtype.UUID{}, pgtype.Timestamptz{})
    if err := env.projectRepo.DeleteProject(context.Background(), orgID, proj.ID.String()); err != nil {
    	t.Fatalf("DeleteProject failed: %v", err)
    }
    _, err = env.taskRepo.GetTaskByID(context.Background(), orgID, proj.ID.String(), task2.ID.String())
    if !errors.Is(err, repository.ErrTaskNotFound) {
    	t.Fatalf("expected cascaded task to be deleted, got %v", err)
    }

}

package service

import (
"context"
"errors"
"fmt"
"slices"
"strings"
"time"
"unicode/utf8"

    "github.com/jackc/pgx/v5/pgtype"
    "github.com/jeremiah-x2/teamflow-api/internal/database"
    "github.com/jeremiah-x2/teamflow-api/internal/repository"

)

const (
DefaultTaskStatus = "todo"
DefaultTaskPriority = "medium"
DefaultTaskLimit = 20
MaxTaskLimit = 100
)

var validTaskStatuses = []string{
"todo",
"in_progress",
"in_review",
"completed",
"cancelled",
}

var validTaskPriorities = []string{
"low",
"medium",
"high",
"urgent",
}

var (
ErrInvalidTaskID = errors.New("invalid task ID")
ErrTaskNotFound = errors.New("task not found")
ErrInvalidTaskTitle = errors.New("invalid task title")
ErrInvalidTaskStatus = errors.New("invalid task status")
ErrInvalidTaskPriority = errors.New("invalid task priority")
ErrInvalidAssigneeID = errors.New("invalid assignee ID")
ErrAssigneeNotMember = errors.New("assignee is not a member of this organization")
ErrInvalidPagination = errors.New("invalid pagination parameters")
ErrNoTaskFieldsToUpdate = errors.New("at least one field must be provided")
)

// Optional represents a JSON field that distinguishes omitted, explicit null, and non-null values.
type Optional[T any] struct {
Set bool
Valid bool
Value T
}

type TaskRepository interface {
CreateTask(ctx context.Context, task repository.Task) (*repository.Task, error)
GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
ListTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.Task, int, error)
UpdateTask(ctx context.Context, organizationID, projectID, taskID string, params repository.TaskUpdateParams) (\*repository.Task, error)
DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error
}

type TaskProjectReader interface {
GetProjectByID(ctx context.Context, organizationID, projectID string) (\*repository.Project, error)
}

type TaskOrganizationReader interface {
GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type TaskService struct {
taskRepo TaskRepository
projectRepo TaskProjectReader
orgRepo TaskOrganizationReader
}

func NewTaskService(
taskRepo TaskRepository,
projectRepo TaskProjectReader,
orgRepo TaskOrganizationReader,
) \*TaskService {
return &TaskService{
taskRepo: taskRepo,
projectRepo: projectRepo,
orgRepo: orgRepo,
}
}

type CreateTaskInput struct {
OrganizationID string
ProjectID string
Title string
Description string
Status string
Priority string
AssigneeID *string
DueDate *time.Time
}

type ListTasksInput struct {
OrganizationID string
ProjectID string
Status string
Priority string
AssigneeID string
Search string
Limit *int
Offset *int
}

type TaskListResult struct {
Tasks []repository.Task
Limit int
Offset int
Total int
}

type UpdateTaskInput struct {
Title Optional[string]
Description Optional[string]
Status Optional[string]
Priority Optional[string]
AssigneeID Optional[string]
DueDate Optional[time.Time]
}

func parseUUIDString(raw string, sentinel error) (pgtype.UUID, error) {
var id pgtype.UUID
if err := id.Scan(strings.TrimSpace(raw)); err != nil {
return pgtype.UUID{}, fmt.Errorf("%w: %v", sentinel, err)
}
return id, nil
}

func isValidTaskStatus(status string) bool {
return slices.Contains(validTaskStatuses, status)
}

func isValidTaskPriority(priority string) bool {
return slices.Contains(validTaskPriorities, priority)
}

func (s \*TaskService) validateAssignee(ctx context.Context, organizationID, assigneeID string) (pgtype.UUID, error) {
parsedAssigneeID, err := parseUUIDString(assigneeID, ErrInvalidAssigneeID)
if err != nil {
return pgtype.UUID{}, err
}

    if _, err := s.orgRepo.GetMemberRole(ctx, parsedAssigneeID.String(), organizationID); err != nil {
    	if errors.Is(err, repository.ErrMembershipNotFound) {
    		return pgtype.UUID{}, ErrAssigneeNotMember
    	}
    	return pgtype.UUID{}, fmt.Errorf("verify task assignee membership: %w", err)
    }

    return parsedAssigneeID, nil

}

func (s \*TaskService) verifyProjectExists(ctx context.Context, organizationID, projectID string) error {
if \_, err := s.projectRepo.GetProjectByID(ctx, organizationID, projectID); err != nil {
if errors.Is(err, repository.ErrProjectNotFound) {
return ErrProjectNotFound
}
return fmt.Errorf("verify project existence: %w", err)
}
return nil
}

func (s *TaskService) CreateTask(ctx context.Context, input CreateTaskInput) (*repository.Task, error) {
orgID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
if err != nil {
return nil, err
}

    projID, err := parseUUIDString(input.ProjectID, ErrInvalidProjectID)
    if err != nil {
    	return nil, err
    }

    title := strings.TrimSpace(input.Title)
    if title == "" || utf8.RuneCountInString(title) > 255 {
    	return nil, ErrInvalidTaskTitle
    }

    status := strings.TrimSpace(input.Status)
    if status == "" {
    	status = DefaultTaskStatus
    } else if !isValidTaskStatus(status) {
    	return nil, ErrInvalidTaskStatus
    }

    priority := strings.TrimSpace(input.Priority)
    if priority == "" {
    	priority = DefaultTaskPriority
    } else if !isValidTaskPriority(priority) {
    	return nil, ErrInvalidTaskPriority
    }

    if err := s.verifyProjectExists(ctx, orgID.String(), projID.String()); err != nil {
    	return nil, err
    }

    var assigneeID pgtype.UUID
    if input.AssigneeID != nil {
    	assigneeID, err = s.validateAssignee(ctx, orgID.String(), *input.AssigneeID)
    	if err != nil {
    		return nil, err
    	}
    }

    var dueDate pgtype.Timestamptz
    if input.DueDate != nil {
    	dueDate = pgtype.Timestamptz{
    		Time:  *input.DueDate,
    		Valid: true,
    	}
    }

    task := repository.Task{
    	OrganizationID: orgID,
    	ProjectID:      projID,
    	Title:          title,
    	Description:    input.Description,
    	Status:         status,
    	Priority:       priority,
    	AssigneeID:     assigneeID,
    	DueDate:        dueDate,
    }

    createdTask, err := s.taskRepo.CreateTask(ctx, task)
    if err != nil {
    	if constraint, ok := database.ForeignKeyViolation(err); ok {
    		switch constraint {
    		case "tasks_project_organization_fk":
    			return nil, ErrProjectNotFound
    		case "tasks_assignee_organization_fk":
    			return nil, ErrAssigneeNotMember
    		}
    	}
    	return nil, fmt.Errorf("create task: %w", err)
    }

    return createdTask, nil

}

func (s *TaskService) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
if err != nil {
return nil, err
}

    projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
    if err != nil {
    	return nil, err
    }

    tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
    if err != nil {
    	return nil, err
    }

    task, err := s.taskRepo.GetTaskByID(ctx, orgID.String(), projID.String(), tID.String())
    if err != nil {
    	if errors.Is(err, repository.ErrTaskNotFound) {
    		return nil, ErrTaskNotFound
    	}
    	return nil, fmt.Errorf("get task: %w", err)
    }

    return task, nil

}

func (s *TaskService) ListTasks(ctx context.Context, input ListTasksInput) (*TaskListResult, error) {
orgID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
if err != nil {
return nil, err
}

    projID, err := parseUUIDString(input.ProjectID, ErrInvalidProjectID)
    if err != nil {
    	return nil, err
    }

    status := strings.TrimSpace(input.Status)
    if status != "" && !isValidTaskStatus(status) {
    	return nil, ErrInvalidTaskStatus
    }

    priority := strings.TrimSpace(input.Priority)
    if priority != "" && !isValidTaskPriority(priority) {
    	return nil, ErrInvalidTaskPriority
    }

    assigneeIDStr := strings.TrimSpace(input.AssigneeID)
    if assigneeIDStr != "" {
    	parsedAssignee, err := parseUUIDString(assigneeIDStr, ErrInvalidAssigneeID)
    	if err != nil {
    		return nil, err
    	}
    	assigneeIDStr = parsedAssignee.String()
    }

    limit := DefaultTaskLimit
    if input.Limit != nil {
    	if *input.Limit <= 0 || *input.Limit > MaxTaskLimit {
    		return nil, ErrInvalidPagination
    	}
    	limit = *input.Limit
    }

    offset := 0
    if input.Offset != nil {
    	if *input.Offset < 0 {
    		return nil, ErrInvalidPagination
    	}
    	offset = *input.Offset
    }

    if err := s.verifyProjectExists(ctx, orgID.String(), projID.String()); err != nil {
    	return nil, err
    }

    tasks, total, err := s.taskRepo.ListTasks(ctx, repository.TaskListFilter{
    	OrganizationID: orgID.String(),
    	ProjectID:      projID.String(),
    	Status:         status,
    	Priority:       priority,
    	AssigneeID:     assigneeIDStr,
    	Search:         strings.TrimSpace(input.Search),
    	Limit:          limit,
    	Offset:         offset,
    })
    if err != nil {
    	return nil, fmt.Errorf("list tasks: %w", err)
    }

    return &TaskListResult{
    	Tasks:  tasks,
    	Limit:  limit,
    	Offset: offset,
    	Total:  total,
    }, nil

}

func (s *TaskService) UpdateTask(
ctx context.Context,
organizationID, projectID, taskID string,
input UpdateTaskInput,
) (*repository.Task, error) {
orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
if err != nil {
return nil, err
}

    projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
    if err != nil {
    	return nil, err
    }

    tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
    if err != nil {
    	return nil, err
    }

    if !input.Title.Set &&
    	!input.Description.Set &&
    	!input.Status.Set &&
    	!input.Priority.Set &&
    	!input.AssigneeID.Set &&
    	!input.DueDate.Set {
    	return nil, ErrNoTaskFieldsToUpdate
    }

    var params repository.TaskUpdateParams

    if input.Title.Set {
    	if !input.Title.Valid {
    		return nil, ErrInvalidTaskTitle
    	}
    	title := strings.TrimSpace(input.Title.Value)
    	if title == "" || utf8.RuneCountInString(title) > 255 {
    		return nil, ErrInvalidTaskTitle
    	}
    	params.TitleSet = true
    	params.Title = title
    }

    if input.Description.Set {
    	params.DescriptionSet = true
    	if input.Description.Valid {
    		params.Description = pgtype.Text{String: input.Description.Value, Valid: true}
    	}
    }

    if input.Status.Set {
    	if !input.Status.Valid {
    		return nil, ErrInvalidTaskStatus
    	}
    	status := strings.TrimSpace(input.Status.Value)
    	if !isValidTaskStatus(status) {
    		return nil, ErrInvalidTaskStatus
    	}
    	params.StatusSet = true
    	params.Status = status
    }

    if input.Priority.Set {
    	if !input.Priority.Valid {
    		return nil, ErrInvalidTaskPriority
    	}
    	priority := strings.TrimSpace(input.Priority.Value)
    	if !isValidTaskPriority(priority) {
    		return nil, ErrInvalidTaskPriority
    	}
    	params.PrioritySet = true
    	params.Priority = priority
    }

    if input.AssigneeID.Set {
    	params.AssigneeIDSet = true
    	if input.AssigneeID.Valid {
    		assigneeUUID, err := s.validateAssignee(ctx, orgID.String(), input.AssigneeID.Value)
    		if err != nil {
    			return nil, err
    		}
    		params.AssigneeID = assigneeUUID
    	}
    }

    if input.DueDate.Set {
    	params.DueDateSet = true
    	if input.DueDate.Valid {
    		params.DueDate = pgtype.Timestamptz{Time: input.DueDate.Value, Valid: true}
    	}
    }

    updated, err := s.taskRepo.UpdateTask(ctx, orgID.String(), projID.String(), tID.String(), params)
    if err != nil {
    	if errors.Is(err, repository.ErrTaskNotFound) {
    		return nil, ErrTaskNotFound
    	}
    	if constraint, ok := database.ForeignKeyViolation(err); ok && constraint == "tasks_assignee_organization_fk" {
    		return nil, ErrAssigneeNotMember
    	}
    	return nil, fmt.Errorf("update task: %w", err)
    }

    return updated, nil

}

func (s *TaskService) UpdateTaskStatus(
ctx context.Context,
organizationID, projectID, taskID, status string,
) (*repository.Task, error) {
return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
Status: Optional[string]{Set: true, Valid: true, Value: status},
})
}

func (s *TaskService) UpdateTaskPriority(
ctx context.Context,
organizationID, projectID, taskID, priority string,
) (*repository.Task, error) {
return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
Priority: Optional[string]{Set: true, Valid: true, Value: priority},
})
}

func (s *TaskService) UpdateTaskAssignee(
ctx context.Context,
organizationID, projectID, taskID string,
assigneeID Optional[string],
) (*repository.Task, error) {
if !assigneeID.Set {
return nil, ErrInvalidAssigneeID
}

    return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
    	AssigneeID: assigneeID,
    })

}

func (s \*TaskService) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
if err != nil {
return err
}

    projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
    if err != nil {
    	return err
    }

    tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
    if err != nil {
    	return err
    }

    if err := s.taskRepo.DeleteTask(ctx, orgID.String(), projID.String(), tID.String()); err != nil {
    	if errors.Is(err, repository.ErrTaskNotFound) {
    		return ErrTaskNotFound
    	}
    	return fmt.Errorf("delete task: %w", err)
    }

    return nil

}

package service_test

import (
"context"
"errors"
"strings"
"testing"
"time"

    "github.com/jackc/pgx/v5/pgconn"
    "github.com/jeremiah-x2/teamflow-api/internal/repository"
    "github.com/jeremiah-x2/teamflow-api/internal/service"

)

type FakeTaskRepository struct {
Task \*repository.Task
Tasks []repository.Task
Total int
Err error
CreateCalls int
GetCalls int
ListCalls int
UpdateCalls int
DeleteCalls int

    CreatedTask    repository.Task
    ReceivedFilter repository.TaskListFilter
    ReceivedOrgID  string
    ReceivedProjID string
    ReceivedTaskID string
    ReceivedUpdate repository.TaskUpdateParams

}

func (f *FakeTaskRepository) CreateTask(ctx context.Context, task repository.Task) (*repository.Task, error) {
f.CreateCalls++
f.CreatedTask = task
if f.Err != nil {
return nil, f.Err
}
if f.Task != nil {
return f.Task, nil
}
return &task, nil
}

func (f *FakeTaskRepository) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
f.GetCalls++
f.ReceivedOrgID = organizationID
f.ReceivedProjID = projectID
f.ReceivedTaskID = taskID
if f.Err != nil {
return nil, f.Err
}
return f.Task, nil
}

func (f \*FakeTaskRepository) ListTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.Task, int, error) {
f.ListCalls++
f.ReceivedFilter = filter
if f.Err != nil {
return nil, 0, f.Err
}
return f.Tasks, f.Total, nil
}

func (f *FakeTaskRepository) UpdateTask(ctx context.Context, organizationID, projectID, taskID string, params repository.TaskUpdateParams) (*repository.Task, error) {
f.UpdateCalls++
f.ReceivedOrgID = organizationID
f.ReceivedProjID = projectID
f.ReceivedTaskID = taskID
f.ReceivedUpdate = params
if f.Err != nil {
return nil, f.Err
}
return f.Task, nil
}

func (f \*FakeTaskRepository) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
f.DeleteCalls++
f.ReceivedOrgID = organizationID
f.ReceivedProjID = projectID
f.ReceivedTaskID = taskID
return f.Err
}

type FakeTaskProjectReader struct {
Project \*repository.Project
Err error
Calls int
}

func (f *FakeTaskProjectReader) GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error) {
f.Calls++
if f.Err != nil {
return nil, f.Err
}
return f.Project, nil
}

type FakeTaskOrgReader struct {
Role string
Err error
Calls int
}

func (f \*FakeTaskOrgReader) GetMemberRole(ctx context.Context, userID, organizationID string) (string, error) {
f.Calls++
if f.Err != nil {
return "", f.Err
}
return f.Role, nil
}

const (
taskTestOrgID = "550e8400-e29b-41d4-a716-446655440000"
taskTestProjID = "660e8400-e29b-41d4-a716-446655440000"
taskTestID = "770e8400-e29b-41d4-a716-446655440000"
taskTestUserID = "880e8400-e29b-41d4-a716-446655440000"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int { return &i }

func TestTaskService_CreateTask(t \*testing.T) {
ctx := context.Background()
due := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

    t.Run("applies default status and priority and trims title", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{}
    	projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
    	orgReader := &FakeTaskOrgReader{Role: "member"}

    	srv := service.NewTaskService(taskRepo, projReader, orgReader)
    	created, err := srv.CreateTask(ctx, service.CreateTaskInput{
    		OrganizationID: taskTestOrgID,
    		ProjectID:      taskTestProjID,
    		Title:          "  Implement auth  ",
    		Description:    "JWT middleware",
    	})
    	if err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if created.Status != "todo" || created.Priority != "medium" {
    		t.Errorf("expected defaults todo/medium, got %s/%s", created.Status, created.Priority)
    	}
    	if created.Title != "Implement auth" {
    		t.Errorf("expected trimmed title, got %q", created.Title)
    	}
    	if taskRepo.CreateCalls != 1 || projReader.Calls != 1 || orgReader.Calls != 0 {
    		t.Errorf("unexpected call counts: repo=%d proj=%d org=%d", taskRepo.CreateCalls, projReader.Calls, orgReader.Calls)
    	}
    })

    t.Run("creates task with valid assignee and due date", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{}
    	projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
    	orgReader := &FakeTaskOrgReader{Role: "admin"}

    	srv := service.NewTaskService(taskRepo, projReader, orgReader)
    	created, err := srv.CreateTask(ctx, service.CreateTaskInput{
    		OrganizationID: taskTestOrgID,
    		ProjectID:      taskTestProjID,
    		Title:          "Assigned task",
    		Status:         "in_progress",
    		Priority:       "urgent",
    		AssigneeID:     strPtr(taskTestUserID),
    		DueDate:        &due,
    	})
    	if err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if !created.AssigneeID.Valid || created.AssigneeID.String() != taskTestUserID {
    		t.Errorf("expected assignee %s, got %+v", taskTestUserID, created.AssigneeID)
    	}
    	if !created.DueDate.Valid || !created.DueDate.Time.Equal(due) {
    		t.Errorf("expected due date %v, got %+v", due, created.DueDate)
    	}
    	if orgReader.Calls != 1 {
    		t.Errorf("expected org membership check once, got %d", orgReader.Calls)
    	}
    })

    cases := []struct {
    	name        string
    	input       service.CreateTaskInput
    	projErr     error
    	orgErr      error
    	repoErr     error
    	expectedErr error
    	expectRepo  bool
    }{
    	{
    		name: "invalid organization UUID",
    		input: service.CreateTaskInput{
    			OrganizationID: "bad-uuid",
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    		},
    		expectedErr: service.ErrInvalidOrganizationID,
    	},
    	{
    		name: "invalid project UUID",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      "bad-uuid",
    			Title:          "Task",
    		},
    		expectedErr: service.ErrInvalidProjectID,
    	},
    	{
    		name: "empty title",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "   ",
    		},
    		expectedErr: service.ErrInvalidTaskTitle,
    	},
    	{
    		name: "title exceeds 255 characters",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          strings.Repeat("a", 256),
    		},
    		expectedErr: service.ErrInvalidTaskTitle,
    	},
    	{
    		name: "invalid status",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    			Status:         "archived",
    		},
    		expectedErr: service.ErrInvalidTaskStatus,
    	},
    	{
    		name: "invalid priority",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    			Priority:       "critical",
    		},
    		expectedErr: service.ErrInvalidTaskPriority,
    	},
    	{
    		name: "project not found in organization",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    		},
    		projErr:     repository.ErrProjectNotFound,
    		expectedErr: service.ErrProjectNotFound,
    	},
    	{
    		name: "invalid assignee UUID",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    			AssigneeID:     strPtr("bad-user-id"),
    		},
    		expectedErr: service.ErrInvalidAssigneeID,
    	},
    	{
    		name: "assignee not a member of organization",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    			AssigneeID:     strPtr(taskTestUserID),
    		},
    		orgErr:      repository.ErrMembershipNotFound,
    		expectedErr: service.ErrAssigneeNotMember,
    	},
    	{
    		name: "translates FK violation on assignee from race condition",
    		input: service.CreateTaskInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Title:          "Task",
    			AssigneeID:     strPtr(taskTestUserID),
    		},
    		repoErr:     &pgconn.PgError{Code: "23503", ConstraintName: "tasks_assignee_organization_fk"},
    		expectedErr: service.ErrAssigneeNotMember,
    		expectRepo:  true,
    	},
    }

    for _, tc := range cases {
    	t.Run(tc.name, func(t *testing.T) {
    		taskRepo := &FakeTaskRepository{Err: tc.repoErr}
    		projReader := &FakeTaskProjectReader{Project: &repository.Project{}, Err: tc.projErr}
    		orgReader := &FakeTaskOrgReader{Role: "member", Err: tc.orgErr}

    		srv := service.NewTaskService(taskRepo, projReader, orgReader)
    		_, err := srv.CreateTask(ctx, tc.input)

    		if !errors.Is(err, tc.expectedErr) {
    			t.Fatalf("expected %v, got %v", tc.expectedErr, err)
    		}
    		if !tc.expectRepo && taskRepo.CreateCalls != 0 {
    			t.Errorf("expected repo not to be called, got %d", taskRepo.CreateCalls)
    		}
    	})
    }

}

func TestTaskService_GetTaskByID(t \*testing.T) {
ctx := context.Background()

    t.Run("success", func(t *testing.T) {
    	expected := &repository.Task{Title: "Found"}
    	taskRepo := &FakeTaskRepository{Task: expected}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})

    	got, err := srv.GetTaskByID(ctx, " "+taskTestOrgID+" ", taskTestProjID, taskTestID)
    	if err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if got != expected {
    		t.Errorf("expected %v, got %v", expected, got)
    	}
    	if taskRepo.ReceivedOrgID != taskTestOrgID || taskRepo.ReceivedProjID != taskTestProjID || taskRepo.ReceivedTaskID != taskTestID {
    		t.Errorf("unexpected IDs forwarded: org=%s proj=%s task=%s", taskRepo.ReceivedOrgID, taskRepo.ReceivedProjID, taskRepo.ReceivedTaskID)
    	}
    })

    t.Run("validation and not found errors", func(t *testing.T) {
    	cases := []struct {
    		name    string
    		orgID   string
    		projID  string
    		taskID  string
    		repoErr error
    		wantErr error
    	}{
    		{"invalid org", "bad", taskTestProjID, taskTestID, nil, service.ErrInvalidOrganizationID},
    		{"invalid proj", taskTestOrgID, "bad", taskTestID, nil, service.ErrInvalidProjectID},
    		{"invalid task", taskTestOrgID, taskTestProjID, "bad", nil, service.ErrInvalidTaskID},
    		{"not found", taskTestOrgID, taskTestProjID, taskTestID, repository.ErrTaskNotFound, service.ErrTaskNotFound},
    	}

    	for _, tc := range cases {
    		t.Run(tc.name, func(t *testing.T) {
    			taskRepo := &FakeTaskRepository{Err: tc.repoErr}
    			srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
    			_, err := srv.GetTaskByID(ctx, tc.orgID, tc.projID, tc.taskID)
    			if !errors.Is(err, tc.wantErr) {
    				t.Fatalf("expected %v, got %v", tc.wantErr, err)
    			}
    		})
    	}
    })

}

func TestTaskService_ListTasks(t \*testing.T) {
ctx := context.Background()

    t.Run("applies pagination defaults and passes filters", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{
    		Tasks: []repository.Task{{Title: "One"}},
    		Total: 1,
    	}
    	projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
    	srv := service.NewTaskService(taskRepo, projReader, &FakeTaskOrgReader{})

    	res, err := srv.ListTasks(ctx, service.ListTasksInput{
    		OrganizationID: taskTestOrgID,
    		ProjectID:      taskTestProjID,
    		Status:         "in_progress",
    		Priority:       "high",
    		AssigneeID:     taskTestUserID,
    		Search:         "  auth ",
    	})
    	if err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if res.Limit != service.DefaultTaskLimit || res.Offset != 0 || res.Total != 1 {
    		t.Errorf("unexpected pagination result: %+v", res)
    	}
    	if taskRepo.ReceivedFilter.Search != "auth" || taskRepo.ReceivedFilter.Status != "in_progress" {
    		t.Errorf("unexpected filter forwarded: %+v", taskRepo.ReceivedFilter)
    	}
    })

    cases := []struct {
    	name    string
    	input   service.ListTasksInput
    	projErr error
    	wantErr error
    }{
    	{
    		name: "invalid status filter",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Status:         "bogus",
    		},
    		wantErr: service.ErrInvalidTaskStatus,
    	},
    	{
    		name: "invalid priority filter",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Priority:       "bogus",
    		},
    		wantErr: service.ErrInvalidTaskPriority,
    	},
    	{
    		name: "invalid assignee filter",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			AssigneeID:     "not-a-uuid",
    		},
    		wantErr: service.ErrInvalidAssigneeID,
    	},
    	{
    		name: "limit zero",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Limit:          intPtr(0),
    		},
    		wantErr: service.ErrInvalidPagination,
    	},
    	{
    		name: "limit exceeds max",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Limit:          intPtr(101),
    		},
    		wantErr: service.ErrInvalidPagination,
    	},
    	{
    		name: "negative offset",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    			Offset:         intPtr(-1),
    		},
    		wantErr: service.ErrInvalidPagination,
    	},
    	{
    		name: "missing project",
    		input: service.ListTasksInput{
    			OrganizationID: taskTestOrgID,
    			ProjectID:      taskTestProjID,
    		},
    		projErr: repository.ErrProjectNotFound,
    		wantErr: service.ErrProjectNotFound,
    	},
    }

    for _, tc := range cases {
    	t.Run(tc.name, func(t *testing.T) {
    		taskRepo := &FakeTaskRepository{}
    		projReader := &FakeTaskProjectReader{Project: &repository.Project{}, Err: tc.projErr}
    		srv := service.NewTaskService(taskRepo, projReader, &FakeTaskOrgReader{})

    		_, err := srv.ListTasks(ctx, tc.input)
    		if !errors.Is(err, tc.wantErr) {
    			t.Fatalf("expected %v, got %v", tc.wantErr, err)
    		}
    		if taskRepo.ListCalls != 0 {
    			t.Errorf("expected ListTasks repo not to be called")
    		}
    	})
    }

}

func TestTaskService_UpdateAndPatch(t \*testing.T) {
ctx := context.Background()

    t.Run("rejects empty update input", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
    	_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{})
    	if !errors.Is(err, service.ErrNoTaskFieldsToUpdate) {
    		t.Fatalf("expected ErrNoTaskFieldsToUpdate, got %v", err)
    	}
    })

    t.Run("rejects explicit null title, status, or priority", func(t *testing.T) {
    	srv := service.NewTaskService(&FakeTaskRepository{}, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})

    	_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
    		Title: service.Optional[string]{Set: true, Valid: false},
    	})
    	if !errors.Is(err, service.ErrInvalidTaskTitle) {
    		t.Fatalf("expected ErrInvalidTaskTitle, got %v", err)
    	}

    	_, err = srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
    		Status: service.Optional[string]{Set: true, Valid: false},
    	})
    	if !errors.Is(err, service.ErrInvalidTaskStatus) {
    		t.Fatalf("expected ErrInvalidTaskStatus, got %v", err)
    	}

    	_, err = srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
    		Priority: service.Optional[string]{Set: true, Valid: false},
    	})
    	if !errors.Is(err, service.ErrInvalidTaskPriority) {
    		t.Fatalf("expected ErrInvalidTaskPriority, got %v", err)
    	}
    })

    t.Run("allows clearing assignee and due date with explicit null", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{Task: &repository.Task{Title: "Keep"}}
    	orgReader := &FakeTaskOrgReader{}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, orgReader)

    	_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
    		AssigneeID: service.Optional[string]{Set: true, Valid: false},
    		DueDate:    service.Optional[time.Time]{Set: true, Valid: false},
    	})
    	if err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if !taskRepo.ReceivedUpdate.AssigneeIDSet || taskRepo.ReceivedUpdate.AssigneeID.Valid {
    		t.Errorf("expected AssigneeIDSet=true and Valid=false")
    	}
    	if !taskRepo.ReceivedUpdate.DueDateSet || taskRepo.ReceivedUpdate.DueDate.Valid {
    		t.Errorf("expected DueDateSet=true and Valid=false")
    	}
    	if orgReader.Calls != 0 {
    		t.Errorf("expected no org membership check when clearing assignee")
    	}
    })

    t.Run("dedicated status, priority, and assignee updates reuse validation", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{Task: &repository.Task{Status: "completed"}}
    	orgReader := &FakeTaskOrgReader{Role: "member"}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, orgReader)

    	if _, err := srv.UpdateTaskStatus(ctx, taskTestOrgID, taskTestProjID, taskTestID, "completed"); err != nil {
    		t.Fatalf("UpdateTaskStatus failed: %v", err)
    	}
    	if !taskRepo.ReceivedUpdate.StatusSet || taskRepo.ReceivedUpdate.Status != "completed" {
    		t.Errorf("unexpected status update params: %+v", taskRepo.ReceivedUpdate)
    	}

    	if _, err := srv.UpdateTaskPriority(ctx, taskTestOrgID, taskTestProjID, taskTestID, "urgent"); err != nil {
    		t.Fatalf("UpdateTaskPriority failed: %v", err)
    	}
    	if !taskRepo.ReceivedUpdate.PrioritySet || taskRepo.ReceivedUpdate.Priority != "urgent" {
    		t.Errorf("unexpected priority update params: %+v", taskRepo.ReceivedUpdate)
    	}

    	if _, err := srv.UpdateTaskAssignee(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.Optional[string]{
    		Set: true, Valid: true, Value: taskTestUserID,
    	}); err != nil {
    		t.Fatalf("UpdateTaskAssignee failed: %v", err)
    	}
    	if orgReader.Calls != 1 {
    		t.Errorf("expected membership check on assignee patch")
    	}

    	if _, err := srv.UpdateTaskAssignee(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.Optional[string]{Set: false}); !errors.Is(err, service.ErrInvalidAssigneeID) {
    		t.Fatalf("expected ErrInvalidAssigneeID when assignee_id omitted, got %v", err)
    	}
    })

}

func TestTaskService_DeleteTask(t \*testing.T) {
ctx := context.Background()

    t.Run("success", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
    	if err := srv.DeleteTask(ctx, taskTestOrgID, taskTestProjID, taskTestID); err != nil {
    		t.Fatalf("unexpected error: %v", err)
    	}
    	if taskRepo.DeleteCalls != 1 {
    		t.Errorf("expected 1 delete call, got %d", taskRepo.DeleteCalls)
    	}
    })

    t.Run("translates ErrTaskNotFound", func(t *testing.T) {
    	taskRepo := &FakeTaskRepository{Err: repository.ErrTaskNotFound}
    	srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
    	if err := srv.DeleteTask(ctx, taskTestOrgID, taskTestProjID, taskTestID); !errors.Is(err, service.ErrTaskNotFound) {
    		t.Fatalf("expected ErrTaskNotFound, got %v", err)
    	}
    })

}

package handler

import (
"bytes"
"context"
"encoding/json"
"errors"
"io"
"log/slog"
"net/http"
"strconv"
"time"

    "github.com/go-chi/chi/v5"
    "github.com/jeremiah-x2/teamflow-api/internal/repository"
    "github.com/jeremiah-x2/teamflow-api/internal/service"

)

// OptionalField tracks whether a JSON field was omitted, explicitly null, or set to a value.
type OptionalField[T any] struct {
Set bool
Valid bool
Value T
}

func (o \*OptionalField[T]) UnmarshalJSON(data []byte) error {
o.Set = true
trimmed := bytes.TrimSpace(data)
if bytes.Equal(trimmed, []byte("null")) {
o.Valid = false
var zero T
o.Value = zero
return nil
}

    var val T
    if err := json.Unmarshal(trimmed, &val); err != nil {
    	return err
    }

    o.Valid = true
    o.Value = val
    return nil

}

func (o OptionalField[T]) toServiceOptional() service.Optional[T] {
return service.Optional[T]{
Set: o.Set,
Valid: o.Valid,
Value: o.Value,
}
}

type CreateTaskRequest struct {
Title string `json:"title"`
Description string `json:"description"`
Status string `json:"status"`
Priority string `json:"priority"`
AssigneeID *string `json:"assignee_id"`
DueDate *time.Time `json:"due_date"`
}

type UpdateTaskRequest struct {
Title OptionalField[string] `json:"title"`
Description OptionalField[string] `json:"description"`
Status OptionalField[string] `json:"status"`
Priority OptionalField[string] `json:"priority"`
AssigneeID OptionalField[string] `json:"assignee_id"`
DueDate OptionalField[time.Time] `json:"due_date"`
}

type UpdateTaskStatusRequest struct {
Status OptionalField[string] `json:"status"`
}

type UpdateTaskPriorityRequest struct {
Priority OptionalField[string] `json:"priority"`
}

type UpdateTaskAssigneeRequest struct {
AssigneeID OptionalField[string] `json:"assignee_id"`
}

type TaskResponse struct {
ID string `json:"id"`
OrganizationID string `json:"organization_id"`
ProjectID string `json:"project_id"`
Title string `json:"title"`
Description string `json:"description"`
Status string `json:"status"`
Priority string `json:"priority"`
AssigneeID *string `json:"assignee_id"`
DueDate *time.Time `json:"due_date"`
CreatedAt time.Time `json:"created_at"`
UpdatedAt time.Time `json:"updated_at"`
}

type PaginationResponse struct {
Limit int `json:"limit"`
Offset int `json:"offset"`
Total int `json:"total"`
}

type ListTasksResponse struct {
Data []TaskResponse `json:"data"`
Pagination PaginationResponse `json:"pagination"`
}

type TaskErrorResponse struct {
Error string `json:"error"`
}

type TaskService interface {
CreateTask(ctx context.Context, input service.CreateTaskInput) (*repository.Task, error)
GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
ListTasks(ctx context.Context, input service.ListTasksInput) (*service.TaskListResult, error)
UpdateTask(ctx context.Context, organizationID, projectID, taskID string, input service.UpdateTaskInput) (*repository.Task, error)
UpdateTaskStatus(ctx context.Context, organizationID, projectID, taskID, status string) (*repository.Task, error)
UpdateTaskPriority(ctx context.Context, organizationID, projectID, taskID, priority string) (*repository.Task, error)
UpdateTaskAssignee(ctx context.Context, organizationID, projectID, taskID string, assigneeID service.Optional[string]) (\*repository.Task, error)
DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error
}

type TaskHandler struct {
taskService TaskService
}

func NewTaskHandler(taskService TaskService) \*TaskHandler {
return &TaskHandler{
taskService: taskService,
}
}

func decodeSingleJSONBody(w http.ResponseWriter, r \*http.Request, dst any) bool {
decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
decoder.DisallowUnknownFields()

    if err := decoder.Decode(dst); err != nil {
    	writeTaskError(w, http.StatusBadRequest, "invalid request body")
    	return false
    }

    var extra any
    if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
    	writeTaskError(w, http.StatusBadRequest, "request body must contain a single JSON object")
    	return false
    }

    return true

}

func (h *TaskHandler) CreateTask(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")

    var req CreateTaskRequest
    if !decodeSingleJSONBody(w, r, &req) {
    	return
    }

    task, err := h.taskService.CreateTask(r.Context(), service.CreateTaskInput{
    	OrganizationID: organizationID,
    	ProjectID:      projectID,
    	Title:          req.Title,
    	Description:    req.Description,
    	Status:         req.Status,
    	Priority:       req.Priority,
    	AssigneeID:     req.AssigneeID,
    	DueDate:        req.DueDate,
    })
    if err != nil {
    	handleTaskServiceError(w, err, "create task")
    	return
    }

    writeTaskJSON(w, http.StatusCreated, toTaskResponse(task))

}

func (h *TaskHandler) GetTaskByID(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    task, err := h.taskService.GetTaskByID(r.Context(), organizationID, projectID, taskID)
    if err != nil {
    	handleTaskServiceError(w, err, "retrieve task")
    	return
    }

    writeTaskJSON(w, http.StatusOK, toTaskResponse(task))

}

func (h *TaskHandler) ListTasks(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")

    q := r.URL.Query()
    var limitPtr *int
    if q.Has("limit") {
    	val, err := strconv.Atoi(q.Get("limit"))
    	if err != nil {
    		writeTaskError(w, http.StatusBadRequest, "invalid limit query parameter")
    		return
    	}
    	limitPtr = &val
    }

    var offsetPtr *int
    if q.Has("offset") {
    	val, err := strconv.Atoi(q.Get("offset"))
    	if err != nil {
    		writeTaskError(w, http.StatusBadRequest, "invalid offset query parameter")
    		return
    	}
    	offsetPtr = &val
    }

    result, err := h.taskService.ListTasks(r.Context(), service.ListTasksInput{
    	OrganizationID: organizationID,
    	ProjectID:      projectID,
    	Status:         q.Get("status"),
    	Priority:       q.Get("priority"),
    	AssigneeID:     q.Get("assignee_id"),
    	Search:         q.Get("search"),
    	Limit:          limitPtr,
    	Offset:         offsetPtr,
    })
    if err != nil {
    	handleTaskServiceError(w, err, "retrieve tasks")
    	return
    }

    items := make([]TaskResponse, 0, len(result.Tasks))
    for i := range result.Tasks {
    	items = append(items, toTaskResponse(&result.Tasks[i]))
    }

    writeTaskJSON(w, http.StatusOK, ListTasksResponse{
    	Data: items,
    	Pagination: PaginationResponse{
    		Limit:  result.Limit,
    		Offset: result.Offset,
    		Total:  result.Total,
    	},
    })

}

func (h *TaskHandler) UpdateTask(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    var req UpdateTaskRequest
    if !decodeSingleJSONBody(w, r, &req) {
    	return
    }

    task, err := h.taskService.UpdateTask(r.Context(), organizationID, projectID, taskID, service.UpdateTaskInput{
    	Title:       req.Title.toServiceOptional(),
    	Description: req.Description.toServiceOptional(),
    	Status:      req.Status.toServiceOptional(),
    	Priority:    req.Priority.toServiceOptional(),
    	AssigneeID:  req.AssigneeID.toServiceOptional(),
    	DueDate:     req.DueDate.toServiceOptional(),
    })
    if err != nil {
    	handleTaskServiceError(w, err, "update task")
    	return
    }

    writeTaskJSON(w, http.StatusOK, toTaskResponse(task))

}

func (h *TaskHandler) UpdateTaskStatus(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    var req UpdateTaskStatusRequest
    if !decodeSingleJSONBody(w, r, &req) {
    	return
    }

    if !req.Status.Set || !req.Status.Valid {
    	writeTaskError(w, http.StatusBadRequest, "invalid task status")
    	return
    }

    task, err := h.taskService.UpdateTaskStatus(r.Context(), organizationID, projectID, taskID, req.Status.Value)
    if err != nil {
    	handleTaskServiceError(w, err, "update task status")
    	return
    }

    writeTaskJSON(w, http.StatusOK, toTaskResponse(task))

}

func (h *TaskHandler) UpdateTaskPriority(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    var req UpdateTaskPriorityRequest
    if !decodeSingleJSONBody(w, r, &req) {
    	return
    }

    if !req.Priority.Set || !req.Priority.Valid {
    	writeTaskError(w, http.StatusBadRequest, "invalid task priority")
    	return
    }

    task, err := h.taskService.UpdateTaskPriority(r.Context(), organizationID, projectID, taskID, req.Priority.Value)
    if err != nil {
    	handleTaskServiceError(w, err, "update task priority")
    	return
    }

    writeTaskJSON(w, http.StatusOK, toTaskResponse(task))

}

func (h *TaskHandler) UpdateTaskAssignee(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    var req UpdateTaskAssigneeRequest
    if !decodeSingleJSONBody(w, r, &req) {
    	return
    }

    task, err := h.taskService.UpdateTaskAssignee(
    	r.Context(),
    	organizationID,
    	projectID,
    	taskID,
    	req.AssigneeID.toServiceOptional(),
    )
    if err != nil {
    	handleTaskServiceError(w, err, "update task assignee")
    	return
    }

    writeTaskJSON(w, http.StatusOK, toTaskResponse(task))

}

func (h *TaskHandler) DeleteTask(w http.ResponseWriter, r *http.Request) {
organizationID := chi.URLParam(r, "organization_id")
projectID := chi.URLParam(r, "project_id")
taskID := chi.URLParam(r, "task_id")

    if err := h.taskService.DeleteTask(r.Context(), organizationID, projectID, taskID); err != nil {
    	handleTaskServiceError(w, err, "delete task")
    	return
    }

    w.WriteHeader(http.StatusNoContent)

}

func handleTaskServiceError(w http.ResponseWriter, err error, operation string) {
switch {
case errors.Is(err, service.ErrInvalidOrganizationID):
writeTaskError(w, http.StatusBadRequest, "invalid organization ID")
case errors.Is(err, service.ErrInvalidProjectID):
writeTaskError(w, http.StatusBadRequest, "invalid project ID")
case errors.Is(err, service.ErrInvalidTaskID):
writeTaskError(w, http.StatusBadRequest, "invalid task ID")
case errors.Is(err, service.ErrInvalidTaskTitle):
writeTaskError(w, http.StatusBadRequest, "task title is required and must be at most 255 characters")
case errors.Is(err, service.ErrInvalidTaskStatus):
writeTaskError(w, http.StatusBadRequest, "invalid task status")
case errors.Is(err, service.ErrInvalidTaskPriority):
writeTaskError(w, http.StatusBadRequest, "invalid task priority")
case errors.Is(err, service.ErrInvalidAssigneeID):
writeTaskError(w, http.StatusBadRequest, "invalid assignee ID")
case errors.Is(err, service.ErrAssigneeNotMember):
writeTaskError(w, http.StatusBadRequest, "assignee is not a member of this organization")
case errors.Is(err, service.ErrInvalidPagination):
writeTaskError(w, http.StatusBadRequest, "invalid pagination parameters")
case errors.Is(err, service.ErrNoTaskFieldsToUpdate):
writeTaskError(w, http.StatusBadRequest, "at least one field must be provided")
case errors.Is(err, service.ErrProjectNotFound):
writeTaskError(w, http.StatusNotFound, "project not found")
case errors.Is(err, service.ErrTaskNotFound):
writeTaskError(w, http.StatusNotFound, "task not found")
default:
slog.Error("failed to "+operation, "error", err)
writeTaskError(w, http.StatusInternalServerError, "failed to "+operation)
}
}

func toTaskResponse(task *repository.Task) TaskResponse {
var assigneeID *string
if task.AssigneeID.Valid {
id := task.AssigneeID.String()
assigneeID = &id
}

    var dueDate *time.Time
    if task.DueDate.Valid {
    	t := task.DueDate.Time
    	dueDate = &t
    }

    return TaskResponse{
    	ID:             task.ID.String(),
    	OrganizationID: task.OrganizationID.String(),
    	ProjectID:      task.ProjectID.String(),
    	Title:          task.Title,
    	Description:    task.Description,
    	Status:         task.Status,
    	Priority:       task.Priority,
    	AssigneeID:     assigneeID,
    	DueDate:        dueDate,
    	CreatedAt:      task.CreatedAt.Time,
    	UpdatedAt:      task.UpdatedAt.Time,
    }

}

func writeTaskJSON(w http.ResponseWriter, status int, data any) {
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(status)

    if err := json.NewEncoder(w).Encode(data); err != nil {
    	slog.Error("failed to encode task response", "error", err)
    }

}

func writeTaskError(w http.ResponseWriter, status int, message string) {
writeTaskJSON(w, status, TaskErrorResponse{
Error: message,
})
}

package handler_test

import (
"context"
"encoding/json"
"errors"
"net/http"
"strings"
"testing"
"time"

    "github.com/go-chi/chi/v5"
    "github.com/jackc/pgx/v5/pgtype"
    "github.com/jeremiah-x2/teamflow-api/internal/handler"
    "github.com/jeremiah-x2/teamflow-api/internal/repository"
    "github.com/jeremiah-x2/teamflow-api/internal/service"

)

type FakeTaskService struct {
CreateResult \*repository.Task
CreateErr error
CreateCalls int
CreateInput service.CreateTaskInput

    GetResult *repository.Task
    GetErr    error
    GetCalls  int
    GetOrgID  string
    GetProjID string
    GetTaskID string

    ListResult *service.TaskListResult
    ListErr    error
    ListCalls  int
    ListInput  service.ListTasksInput

    UpdateResult *repository.Task
    UpdateErr    error
    UpdateCalls  int
    UpdateOrgID  string
    UpdateProjID string
    UpdateTaskID string
    UpdateInput  service.UpdateTaskInput

    StatusResult *repository.Task
    StatusErr    error
    StatusCalls  int
    StatusValue  string

    PriorityResult *repository.Task
    PriorityErr    error
    PriorityCalls  int
    PriorityValue  string

    AssigneeResult *repository.Task
    AssigneeErr    error
    AssigneeCalls  int
    AssigneeValue  service.Optional[string]

    DeleteErr   error
    DeleteCalls int

}

func (f *FakeTaskService) CreateTask(ctx context.Context, input service.CreateTaskInput) (*repository.Task, error) {
f.CreateCalls++
f.CreateInput = input
return f.CreateResult, f.CreateErr
}

func (f *FakeTaskService) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
f.GetCalls++
f.GetOrgID = organizationID
f.GetProjID = projectID
f.GetTaskID = taskID
return f.GetResult, f.GetErr
}

func (f *FakeTaskService) ListTasks(ctx context.Context, input service.ListTasksInput) (*service.TaskListResult, error) {
f.ListCalls++
f.ListInput = input
return f.ListResult, f.ListErr
}

func (f *FakeTaskService) UpdateTask(ctx context.Context, organizationID, projectID, taskID string, input service.UpdateTaskInput) (*repository.Task, error) {
f.UpdateCalls++
f.UpdateOrgID = organizationID
f.UpdateProjID = projectID
f.UpdateTaskID = taskID
f.UpdateInput = input
return f.UpdateResult, f.UpdateErr
}

func (f *FakeTaskService) UpdateTaskStatus(ctx context.Context, organizationID, projectID, taskID, status string) (*repository.Task, error) {
f.StatusCalls++
f.StatusValue = status
return f.StatusResult, f.StatusErr
}

func (f *FakeTaskService) UpdateTaskPriority(ctx context.Context, organizationID, projectID, taskID, priority string) (*repository.Task, error) {
f.PriorityCalls++
f.PriorityValue = priority
return f.PriorityResult, f.PriorityErr
}

func (f *FakeTaskService) UpdateTaskAssignee(ctx context.Context, organizationID, projectID, taskID string, assigneeID service.Optional[string]) (*repository.Task, error) {
f.AssigneeCalls++
f.AssigneeValue = assigneeID
return f.AssigneeResult, f.AssigneeErr
}

func (f \*FakeTaskService) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
f.DeleteCalls++
return f.DeleteErr
}

const (
testTaskID = "33333333-3333-3333-3333-333333333333"
testAssignID = "44444444-4444-4444-4444-444444444444"
)

func newTestTask() \*repository.Task {
createdAt := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
updatedAt := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)
due := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

    return &repository.Task{
    	ID: pgtype.UUID{
    		Bytes: [16]byte{0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33},
    		Valid: true,
    	},
    	OrganizationID: pgtype.UUID{
    		Bytes: [16]byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11},
    		Valid: true,
    	},
    	ProjectID: pgtype.UUID{
    		Bytes: [16]byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22},
    		Valid: true,
    	},
    	Title:       "Implement auth",
    	Description: "JWT and middleware",
    	Status:      "todo",
    	Priority:    "high",
    	AssigneeID: pgtype.UUID{
    		Bytes: [16]byte{0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44},
    		Valid: true,
    	},
    	DueDate:   pgtype.Timestamptz{Time: due, Valid: true},
    	CreatedAt: pgtype.Timestamptz{Time: createdAt, Valid: true},
    	UpdatedAt: pgtype.Timestamptz{Time: updatedAt, Valid: true},
    }

}

func newTaskTestRouter(taskService \*FakeTaskService) http.Handler {
h := handler.NewTaskHandler(taskService)
r := chi.NewRouter()

    r.Post("/organizations/{organization_id}/projects/{project_id}/tasks", h.CreateTask)
    r.Get("/organizations/{organization_id}/projects/{project_id}/tasks", h.ListTasks)
    r.Get("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.GetTaskByID)
    r.Put("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.UpdateTask)
    r.Delete("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.DeleteTask)
    r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/status", h.UpdateTaskStatus)
    r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/assignee", h.UpdateTaskAssignee)
    r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/priority", h.UpdateTaskPriority)

    return r

}

func taskBasePath() string {
return "/organizations/" + testOrganizationID + "/projects/" + testProjectID + "/tasks"
}

func TestTaskHandler_CreateTask(t \*testing.T) {
task := newTestTask()

    tests := []struct {
    	name           string
    	body           string
    	serviceErr     error
    	expectedStatus int
    	expectedError  string
    	expectedCalls  int
    }{
    	{
    		name:           "creates task successfully",
    		body:           `{"title":"Implement auth","description":"JWT and middleware","priority":"high","assignee_id":"44444444-4444-4444-4444-444444444444","due_date":"2027-01-15T12:00:00Z"}`,
    		expectedStatus: http.StatusCreated,
    		expectedCalls:  1,
    	},
    	{
    		name:           "rejects malformed JSON",
    		body:           `{"title":`,
    		expectedStatus: http.StatusBadRequest,
    		expectedError:  "invalid request body",
    	},
    	{
    		name:           "rejects unknown fields",
    		body:           `{"title":"Test","unknown":true}`,
    		expectedStatus: http.StatusBadRequest,
    		expectedError:  "invalid request body",
    	},
    	{
    		name:           "rejects multiple JSON values",
    		body:           `{"title":"One"}{"title":"Two"}`,
    		expectedStatus: http.StatusBadRequest,
    		expectedError:  "request body must contain a single JSON object",
    	},
    	{
    		name:           "maps project not found to 404",
    		body:           `{"title":"Test"}`,
    		serviceErr:     service.ErrProjectNotFound,
    		expectedStatus: http.StatusNotFound,
    		expectedError:  "project not found",
    		expectedCalls:  1,
    	},
    	{
    		name:           "maps assignee not member to 400",
    		body:           `{"title":"Test","assignee_id":"44444444-4444-4444-4444-444444444444"}`,
    		serviceErr:     service.ErrAssigneeNotMember,
    		expectedStatus: http.StatusBadRequest,
    		expectedError:  "assignee is not a member of this organization",
    		expectedCalls:  1,
    	},
    	{
    		name:           "hides internal errors",
    		body:           `{"title":"Test"}`,
    		serviceErr:     errors.New("secret db error"),
    		expectedStatus: http.StatusInternalServerError,
    		expectedError:  "failed to create task",
    		expectedCalls:  1,
    	},
    }

    for _, tc := range tests {
    	t.Run(tc.name, func(t *testing.T) {
    		fakeSvc := &FakeTaskService{
    			CreateResult: task,
    			CreateErr:    tc.serviceErr,
    		}
    		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPost, taskBasePath(), tc.body)

    		if rec.Code != tc.expectedStatus {
    			t.Fatalf("expected %d, got %d (%s)", tc.expectedStatus, rec.Code, rec.Body.String())
    		}
    		assertJSONContentType(t, rec)

    		if fakeSvc.CreateCalls != tc.expectedCalls {
    			t.Fatalf("expected %d calls, got %d", tc.expectedCalls, fakeSvc.CreateCalls)
    		}

    		if tc.expectedError != "" {
    			if strings.Contains(rec.Body.String(), "secret db error") {
    				t.Fatal("leaked internal error details")
    			}
    			var errResp handler.TaskErrorResponse
    			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
    				t.Fatal(err)
    			}
    			if errResp.Error != tc.expectedError {
    				t.Errorf("expected error %q, got %q", tc.expectedError, errResp.Error)
    			}
    			return
    		}

    		var resp handler.TaskResponse
    		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
    			t.Fatal(err)
    		}
    		if resp.Title != task.Title || resp.AssigneeID == nil || *resp.AssigneeID != testAssignID {
    			t.Errorf("unexpected response: %+v", resp)
    		}
    	})
    }

}

func TestTaskHandler_ListTasks(t \*testing.T) {
task := newTestTask()
task.AssigneeID = pgtype.UUID{Valid: false}
task.DueDate = pgtype.Timestamptz{Valid: false}

    t.Run("returns paginated list with filters", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{
    		ListResult: &service.TaskListResult{
    			Tasks:  []repository.Task{*task},
    			Limit:  10,
    			Offset: 5,
    			Total:  1,
    		},
    	}
    	url := taskBasePath() + "?status=todo&priority=high&assignee_id=" + testAssignID + "&search=auth&limit=10&offset=5"
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, url, "")

    	if rec.Code != http.StatusOK {
    		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
    	}
    	if fakeSvc.ListInput.Limit == nil || *fakeSvc.ListInput.Limit != 10 {
    		t.Errorf("expected limit 10")
    	}
    	if fakeSvc.ListInput.Offset == nil || *fakeSvc.ListInput.Offset != 5 {
    		t.Errorf("expected offset 5")
    	}
    	if fakeSvc.ListInput.Search != "auth" || fakeSvc.ListInput.Status != "todo" {
    		t.Errorf("unexpected filter input: %+v", fakeSvc.ListInput)
    	}

    	var resp handler.ListTasksResponse
    	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
    		t.Fatal(err)
    	}
    	if len(resp.Data) != 1 || resp.Pagination.Total != 1 || resp.Pagination.Limit != 10 || resp.Pagination.Offset != 5 {
    		t.Errorf("unexpected response: %+v", resp)
    	}
    	if resp.Data[0].AssigneeID != nil || resp.Data[0].DueDate != nil {
    		t.Errorf("expected nil assignee_id and due_date, got %+v", resp.Data[0])
    	}
    })

    t.Run("rejects non-integer limit or offset", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{}
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"?limit=abc", "")
    	if rec.Code != http.StatusBadRequest || fakeSvc.ListCalls != 0 {
    		t.Fatalf("expected 400 with 0 calls, got %d (%d calls)", rec.Code, fakeSvc.ListCalls)
    	}

    	rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"?offset=xyz", "")
    	if rec.Code != http.StatusBadRequest || fakeSvc.ListCalls != 0 {
    		t.Fatalf("expected 400 with 0 calls, got %d (%d calls)", rec.Code, fakeSvc.ListCalls)
    	}
    })

}

func TestTaskHandler_UpdateTask_OmittedVsNull(t \*testing.T) {
task := newTestTask()

    t.Run("distinguishes omitted fields from explicit null", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{UpdateResult: task}
    	body := `{"title":"New Title","assignee_id":null}`
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPut, taskBasePath()+"/"+testTaskID, body)

    	if rec.Code != http.StatusOK {
    		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
    	}
    	if !fakeSvc.UpdateInput.Title.Set || !fakeSvc.UpdateInput.Title.Valid || fakeSvc.UpdateInput.Title.Value != "New Title" {
    		t.Errorf("expected Title Set=true Valid=true, got %+v", fakeSvc.UpdateInput.Title)
    	}
    	if !fakeSvc.UpdateInput.AssigneeID.Set || fakeSvc.UpdateInput.AssigneeID.Valid {
    		t.Errorf("expected AssigneeID Set=true Valid=false (explicit null), got %+v", fakeSvc.UpdateInput.AssigneeID)
    	}
    	if fakeSvc.UpdateInput.DueDate.Set {
    		t.Errorf("expected omitted DueDate Set=false, got %+v", fakeSvc.UpdateInput.DueDate)
    	}
    	if fakeSvc.UpdateInput.Status.Set || fakeSvc.UpdateInput.Priority.Set {
    		t.Errorf("expected omitted status/priority Set=false")
    	}
    })

}

func TestTaskHandler_PatchAndDelete(t \*testing.T) {
task := newTestTask()

    t.Run("patch status", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{StatusResult: task}
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/status", `{"status":"completed"}`)
    	if rec.Code != http.StatusOK || fakeSvc.StatusCalls != 1 || fakeSvc.StatusValue != "completed" {
    		t.Fatalf("unexpected result: code=%d calls=%d status=%q", rec.Code, fakeSvc.StatusCalls, fakeSvc.StatusValue)
    	}

    	// Explicit null status rejected before service call.
    	rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/status", `{"status":null}`)
    	if rec.Code != http.StatusBadRequest || fakeSvc.StatusCalls != 1 {
    		t.Fatalf("expected 400 and no extra service call, got %d", rec.Code)
    	}
    })

    t.Run("patch priority", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{PriorityResult: task}
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/priority", `{"priority":"urgent"}`)
    	if rec.Code != http.StatusOK || fakeSvc.PriorityCalls != 1 || fakeSvc.PriorityValue != "urgent" {
    		t.Fatalf("unexpected result: code=%d calls=%d priority=%q", rec.Code, fakeSvc.PriorityCalls, fakeSvc.PriorityValue)
    	}
    })

    t.Run("patch assignee with null clears assignee", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{AssigneeResult: task}
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/assignee", `{"assignee_id":null}`)
    	if rec.Code != http.StatusOK || fakeSvc.AssigneeCalls != 1 {
    		t.Fatalf("expected 200 and 1 call, got %d (%d)", rec.Code, fakeSvc.AssigneeCalls)
    	}
    	if !fakeSvc.AssigneeValue.Set || fakeSvc.AssigneeValue.Valid {
    		t.Errorf("expected Set=true Valid=false, got %+v", fakeSvc.AssigneeValue)
    	}
    })

    t.Run("get task and delete task", func(t *testing.T) {
    	fakeSvc := &FakeTaskService{GetResult: task}
    	rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"/"+testTaskID, "")
    	if rec.Code != http.StatusOK || fakeSvc.GetCalls != 1 {
    		t.Fatalf("expected 200 on get, got %d", rec.Code)
    	}

    	rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodDelete, taskBasePath()+"/"+testTaskID, "")
    	if rec.Code != http.StatusNoContent || fakeSvc.DeleteCalls != 1 || rec.Body.Len() != 0 {
    		t.Fatalf("expected 204 empty body on delete, got %d body=%q", rec.Code, rec.Body.String())
    	}

    	fakeSvc.DeleteErr = service.ErrTaskNotFound
    	rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodDelete, taskBasePath()+"/"+testTaskID, "")
    	if rec.Code != http.StatusNotFound {
    		t.Fatalf("expected 404 on missing task delete, got %d", rec.Code)
    	}
    })

}

func run() error {
cfg, err := config.Load()
if err != nil {
return fmt.Errorf("failed to load configuration %w", err)
}
ctx, stop := signal.NotifyContext(
context.Background(),
os.Interrupt,
syscall.SIGTERM,
)
defer stop()

    pool, err := database.NewPostgresPool(ctx, cfg.DatabaseURL)

    if err != nil {
    	return fmt.Errorf("error connecting to database: %w", err)
    }
    defer pool.Close()

    // User dependencies
    userRepository := repository.NewUserRepository(pool)
    userService := service.NewUserService(userRepository)
    authHandler := handler.NewAuthHandler(userService)

    //Organization dependencies
    organizationRepository := repository.NewOrganizationRepository(pool)
    organizationService := service.NewOrganizationService(organizationRepository)

    // project dependencies
    projectRepository := repository.NewProjectRepository(pool)
    projectService := service.NewProjectService(projectRepository)
    projectHandler := handler.NewProjectHandler(projectService)

    // task dependencies
    taskRepository := repository.NewTaskRepository(pool)
    taskService := service.NewTaskService(taskRepository, projectRepository, organizationRepository)
    taskHandler := handler.NewTaskHandler(taskService)

    router := server.NewRouter(pool, authHandler, projectHandler, taskHandler, organizationService, "jwtSecret")
    addr := ":" + cfg.Port

    srv := &http.Server{
    	Addr:              addr,
    	Handler:           router,
    	ReadHeaderTimeout: 5 * time.Second,
    	ReadTimeout:       15 * time.Second,
    	WriteTimeout:      30 * time.Second,
    	IdleTimeout:       60 * time.Second,
    }

    serverErr := make(chan error, 1)

    go func() {
    	log.Printf("TeamFlow API running in %s mode on %s", cfg.AppEnv, addr)

    	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
    		serverErr <- err
    	}
    }()

    var runErr error

    select {
    case <-ctx.Done():
    	log.Println("Shutdown signal received")
    case err := <-serverErr:
    	runErr = fmt.Errorf("HTTP server failed: %w", err)
    }

    shutdownCtx, cancel := context.WithTimeout(
    	context.Background(),
    	10*time.Second,
    )

    defer cancel()

    if err := srv.Shutdown(shutdownCtx); err != nil {
    	runErr = errors.Join(
    		runErr,
    		fmt.Errorf("graceful shutdown failed: %w", err),
    	)
    	log.Printf("Graceful shutdown failed: %v", err)

    	if closeErr := srv.Close(); closeErr != nil {
    		runErr = errors.Join(
    			runErr,
    			fmt.Errorf("Forced server close failed: %w", closeErr),
    		)
    	}
    }

    log.Println("TeamFlow API stopped")

    return runErr

}

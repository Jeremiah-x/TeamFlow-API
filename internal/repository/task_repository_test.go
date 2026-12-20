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
	pool        *pgxpool.Pool
	taskRepo    *repository.TaskRepository
	projectRepo *repository.ProjectRepository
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

func parseUUID(t *testing.T, raw string) pgtype.UUID {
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
) *repository.Task {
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

func TestCreateTask(t *testing.T) {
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

func TestGetTaskByID(t *testing.T) {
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

func TestListTasks(t *testing.T) {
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

func TestUpdateTask(t *testing.T) {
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

func TestDeleteTask_AndCascades(t *testing.T) {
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

func TestListOrganizationTasks(t *testing.T) {
	env := setupTaskTestEnv(t)
	ctx := context.Background()

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)
	projA1 := createTestProject(t, env.projectRepo, orgAID, "Alpha Website")
	projA2 := createTestProject(t, env.projectRepo, orgAID, "Mobile App")
	projB := createTestProject(t, env.projectRepo, orgBID, "Other Org Project")

	user1 := createTestUserAndMember(t, env.pool, orgAID, "member")
	user2 := createTestUserAndMember(t, env.pool, orgAID, "admin")

	dueEarly := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	dueMid := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	dueLate := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)

	t1 := createTestTask(t, env.taskRepo, orgAID, projA1.ID.String(), "Build Auth API", "in_progress", "high", parseUUID(t, user1), pgtype.Timestamptz{Time: dueEarly, Valid: true})
	time.Sleep(5 * time.Millisecond)
	t2 := createTestTask(t, env.taskRepo, orgAID, projA2.ID.String(), "Design Auth UI", "in_progress", "urgent", parseUUID(t, user1), pgtype.Timestamptz{Time: dueMid, Valid: true})
	time.Sleep(5 * time.Millisecond)
	t3 := createTestTask(t, env.taskRepo, orgAID, projA2.ID.String(), "Release Checklist", "todo", "low", parseUUID(t, user2), pgtype.Timestamptz{Time: dueLate, Valid: true})

	// Task in orgB must never appear in orgA queries.
	createTestTask(t, env.taskRepo, orgBID, projB.ID.String(), "Other Org Auth", "in_progress", "high", pgtype.UUID{}, pgtype.Timestamptz{Time: dueMid, Valid: true})

	t.Run("aggregates tasks across multiple projects with project info and pagination", func(t *testing.T) {
		items, total, err := env.taskRepo.ListOrganizationTasks(ctx, repository.TaskListFilter{
			OrganizationID: orgAID,
			Limit:          2,
			Offset:         0,
		})
		if err != nil {
			t.Fatalf("ListOrganizationTasks failed: %v", err)
		}
		if total != 3 || len(items) != 2 {
			t.Fatalf("expected total=3 len=2, got total=%d len=%d", total, len(items))
		}
		// Newest first: t3 (Mobile App), then t2 (Mobile App)
		if items[0].ID != t3.ID || items[0].Project.Name != "Mobile App" || items[0].Project.ID != projA2.ID {
			t.Errorf("unexpected first item: %+v", items[0])
		}
		if items[1].ID != t2.ID {
			t.Errorf("expected second item to be t2, got %s", items[1].ID.String())
		}
	})

	t.Run("filters by project, status, priority, assignee, search, and due date bounds", func(t *testing.T) {
		after := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
		before := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

		items, total, err := env.taskRepo.ListOrganizationTasks(ctx, repository.TaskListFilter{
			OrganizationID: orgAID,
			ProjectID:      projA2.ID.String(),
			Status:         "in_progress",
			Priority:       "urgent",
			AssigneeID:     user1,
			Search:         "Auth",
			DueAfter:       &after,
			DueBefore:      &before,
			Limit:          20,
			Offset:         0,
		})
		if err != nil {
			t.Fatalf("ListOrganizationTasks filtered failed: %v", err)
		}
		if total != 1 || len(items) != 1 || items[0].ID != t2.ID || items[0].Project.Name != "Mobile App" {
			t.Fatalf("expected only t2, got total=%d items=%+v", total, items)
		}

		// Filter to projA1 returns t1 with Alpha Website project summary.
		itemsA1, totalA1, err := env.taskRepo.ListOrganizationTasks(ctx, repository.TaskListFilter{
			OrganizationID: orgAID,
			ProjectID:      projA1.ID.String(),
			Limit:          20,
			Offset:         0,
		})
		if err != nil || totalA1 != 1 || len(itemsA1) != 1 || itemsA1[0].ID != t1.ID || itemsA1[0].Project.Name != "Alpha Website" {
			t.Fatalf("unexpected projA1 filter result: total=%d err=%v items=%+v", totalA1, err, itemsA1)
		}
	})

	t.Run("returns empty non-nil slice when no tasks match", func(t *testing.T) {
		items, total, err := env.taskRepo.ListOrganizationTasks(ctx, repository.TaskListFilter{
			OrganizationID: orgAID,
			Status:         "cancelled",
			Limit:          20,
			Offset:         0,
		})
		if err != nil || items == nil || len(items) != 0 || total != 0 {
			t.Fatalf("expected empty non-nil slice, got err=%v total=%d items=%v", err, total, items)
		}
	})
}

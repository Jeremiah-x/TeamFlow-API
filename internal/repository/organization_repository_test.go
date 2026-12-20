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

type orgTestEnv struct {
	pool        *pgxpool.Pool
	orgRepo     *repository.OrganizationRepository
	projectRepo *repository.ProjectRepository
	taskRepo    *repository.TaskRepository
}

func setupOrgTestEnv(t *testing.T) *orgTestEnv {
	t.Helper()

	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return &orgTestEnv{
		pool:        pool,
		orgRepo:     repository.NewOrganizationRepository(pool),
		projectRepo: repository.NewProjectRepository(pool),
		taskRepo:    repository.NewTaskRepository(pool),
	}
}

func cleanupOrg(t *testing.T, pool *pgxpool.Pool, orgID string) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM organizations WHERE id = $1", orgID); err != nil {
			t.Errorf("failed to clean up organization: %v", err)
		}
	})
}

func TestCreateOrganizationWithAdmin(t *testing.T) {
	env := setupOrgTestEnv(t)
	ctx := context.Background()

	userID := createTestUserAndMember(t, env.pool, "", "")
	slug := fmt.Sprintf("acme-%d", time.Now().UnixNano())

	org, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
		Name: "Acme Technologies",
		Slug: slug,
	}, userID)
	if err != nil {
		t.Fatalf("CreateOrganizationWithAdmin failed: %v", err)
	}
	cleanupOrg(t, env.pool, org.ID.String())

	if !org.ID.Valid || !org.CreatedAt.Valid || !org.UpdatedAt.Valid {
		t.Fatal("expected valid generated ID and timestamps")
	}
	if org.Name != "Acme Technologies" || org.Slug != slug {
		t.Errorf("unexpected org fields: %+v", org)
	}

	role, err := env.orgRepo.GetMemberRole(ctx, userID, org.ID.String())
	if err != nil {
		t.Fatalf("GetMemberRole failed: %v", err)
	}
	if role != "admin" {
		t.Errorf("expected creator role admin, got %q", role)
	}

	t.Run("rejects duplicate slug", func(t *testing.T) {
		_, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
			Name: "Duplicate Slug Org",
			Slug: slug,
		}, userID)
		if !database.IsUniqueViolation(err) {
			t.Fatalf("expected unique violation for duplicate slug, got %v", err)
		}
	})

	t.Run("rolls back organization if creator membership fails", func(t *testing.T) {
		rollbackSlug := fmt.Sprintf("rollback-%d", time.Now().UnixNano())
		_, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
			Name: "Rollback Org",
			Slug: rollbackSlug,
		}, "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c")
		if err == nil {
			t.Fatal("expected error for nonexistent creator user")
		}

		var count int
		if err := env.pool.QueryRow(ctx, "SELECT COUNT(*) FROM organizations WHERE slug = $1", rollbackSlug).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("expected organization insert to roll back, found %d rows", count)
		}
	})
}

func TestListUserOrganizations_AndGetUpdateDelete(t *testing.T) {
	env := setupOrgTestEnv(t)
	ctx := context.Background()

	userA := createTestUserAndMember(t, env.pool, "", "")
	userB := createTestUserAndMember(t, env.pool, "", "")

	org1, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
		Name: "Org One",
		Slug: fmt.Sprintf("org-one-%d", time.Now().UnixNano()),
	}, userA)
	if err != nil {
		t.Fatal(err)
	}
	cleanupOrg(t, env.pool, org1.ID.String())

	org2, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
		Name: "Org Two",
		Slug: fmt.Sprintf("org-two-%d", time.Now().UnixNano()),
	}, userB)
	if err != nil {
		t.Fatal(err)
	}
	cleanupOrg(t, env.pool, org2.ID.String())

	orgsA, err := env.orgRepo.ListUserOrganizations(ctx, userA)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgsA) != 1 || orgsA[0].ID != org1.ID {
		t.Fatalf("expected only org1 for userA, got %+v", orgsA)
	}

	got, err := env.orgRepo.GetOrganizationByID(ctx, org1.ID.String())
	if err != nil || got.Name != "Org One" {
		t.Fatalf("GetOrganizationByID failed: %v %+v", err, got)
	}

	_, err = env.orgRepo.GetOrganizationByID(ctx, "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c")
	if !errors.Is(err, repository.ErrOrganizationNotFound) {
		t.Fatalf("expected ErrOrganizationNotFound, got %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	updated, err := env.orgRepo.UpdateOrganization(ctx, org1.ID.String(), "Org One Updated", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Org One Updated" || updated.Slug != org1.Slug {
		t.Errorf("unexpected updated org: %+v", updated)
	}
	if !updated.UpdatedAt.Time.After(org1.UpdatedAt.Time) {
		t.Errorf("expected updated_at to advance")
	}

	if err := env.orgRepo.DeleteOrganization(ctx, org1.ID.String()); err != nil {
		t.Fatal(err)
	}
	_, err = env.orgRepo.GetOrganizationByID(ctx, org1.ID.String())
	if !errors.Is(err, repository.ErrOrganizationNotFound) {
		t.Fatalf("expected deleted org to be missing, got %v", err)
	}
}

func TestMemberships_LastAdminAndTaskUnassign(t *testing.T) {
	env := setupOrgTestEnv(t)
	ctx := context.Background()

	admin1 := createTestUserAndMember(t, env.pool, "", "")
	org, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
		Name: "Members Org",
		Slug: fmt.Sprintf("members-org-%d", time.Now().UnixNano()),
	}, admin1)
	if err != nil {
		t.Fatal(err)
	}
	cleanupOrg(t, env.pool, org.ID.String())

	member2 := createTestUserAndMember(t, env.pool, org.ID.String(), "member")

	members, err := env.orgRepo.ListMembers(ctx, org.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(members))
	}

	gotMember, err := env.orgRepo.GetMember(ctx, org.ID.String(), member2)
	if err != nil || gotMember.Role != "member" || gotMember.Email == "" {
		t.Fatalf("GetMember failed: %v %+v", err, gotMember)
	}

	// Cannot demote or remove the last admin.
	if _, err := env.orgRepo.UpdateMemberRole(ctx, org.ID.String(), admin1, "member"); !errors.Is(err, repository.ErrLastAdmin) {
		t.Fatalf("expected ErrLastAdmin when demoting only admin, got %v", err)
	}
	if err := env.orgRepo.RemoveMember(ctx, org.ID.String(), admin1); !errors.Is(err, repository.ErrLastAdmin) {
		t.Fatalf("expected ErrLastAdmin when removing only admin, got %v", err)
	}

	// Promote member2 to admin; now admin1 can be demoted or removed.
	promoted, err := env.orgRepo.UpdateMemberRole(ctx, org.ID.String(), member2, "admin")
	if err != nil || promoted.Role != "admin" {
		t.Fatalf("failed to promote member2: %v %+v", err, promoted)
	}

	demoted, err := env.orgRepo.UpdateMemberRole(ctx, org.ID.String(), admin1, "viewer")
	if err != nil || demoted.Role != "viewer" {
		t.Fatalf("failed to demote admin1: %v %+v", err, demoted)
	}

	// Assign a task to admin1, then remove admin1 and verify task.assignee_id becomes NULL.
	proj := createTestProject(t, env.projectRepo, org.ID.String(), "Cascade Project")
	task := createTestTask(
		t,
		env.taskRepo,
		org.ID.String(),
		proj.ID.String(),
		"Assigned to departing member",
		"todo",
		"medium",
		parseUUID(t, admin1),
		pgtype.Timestamptz{},
	)

	if err := env.orgRepo.RemoveMember(ctx, org.ID.String(), admin1); err != nil {
		t.Fatalf("RemoveMember failed: %v", err)
	}

	updatedTask, err := env.taskRepo.GetTaskByID(ctx, org.ID.String(), proj.ID.String(), task.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if updatedTask.AssigneeID.Valid {
		t.Errorf("expected task assignee_id to be NULL after member removal, got %+v", updatedTask.AssigneeID)
	}
}

func TestGetDashboardMetrics(t *testing.T) {
	env := setupOrgTestEnv(t)
	ctx := context.Background()

	t.Run("empty organization returns zero counts", func(t *testing.T) {
		emptyOrgID := createTestOrganization(t, env.pool)
		metrics, err := env.orgRepo.GetDashboardMetrics(ctx, emptyOrgID)
		if err != nil {
			t.Fatalf("GetDashboardMetrics failed: %v", err)
		}
		if metrics.Projects.Total != 0 || metrics.Projects.Active != 0 ||
			metrics.Tasks.Total != 0 || metrics.Tasks.Overdue != 0 || metrics.Tasks.DueToday != 0 ||
			metrics.Team.TotalMembers != 0 {
			t.Fatalf("expected all zero counts for empty org, got %+v", metrics)
		}
	})

	t.Run("aggregates projects, statuses, priorities, overdue, due_today, and members scoped to org", func(t *testing.T) {
		adminID := createTestUserAndMember(t, env.pool, "", "")
		org, err := env.orgRepo.CreateOrganizationWithAdmin(ctx, repository.Organization{
			Name: "Metrics Org",
			Slug: fmt.Sprintf("metrics-org-%d", time.Now().UnixNano()),
		}, adminID)
		if err != nil {
			t.Fatal(err)
		}
		cleanupOrg(t, env.pool, org.ID.String())
		createTestUserAndMember(t, env.pool, org.ID.String(), "member")
		createTestUserAndMember(t, env.pool, org.ID.String(), "viewer")

		proj1 := createTestProject(t, env.projectRepo, org.ID.String(), "Metrics P1")
		proj2 := createTestProject(t, env.projectRepo, org.ID.String(), "Metrics P2")

		// Other org noise that must be excluded.
		otherOrgID := createTestOrganization(t, env.pool)
		createTestUserAndMember(t, env.pool, otherOrgID, "admin")
		otherProj := createTestProject(t, env.projectRepo, otherOrgID, "Other Org P")
		createTestTask(t, env.taskRepo, otherOrgID, otherProj.ID.String(), "Other Org Overdue", "todo", "urgent", pgtype.UUID{}, pgtype.Timestamptz{
			Time: time.Now().UTC().Add(-48 * time.Hour), Valid: true,
		})

		nowUTC := time.Now().UTC()
		yesterday := nowUTC.Add(-24 * time.Hour)
		today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 12, 0, 0, 0, time.UTC)
		tomorrow := nowUTC.Add(24 * time.Hour)

		// 1. Overdue todo + low
		createTestTask(t, env.taskRepo, org.ID.String(), proj1.ID.String(), "Overdue Todo", "todo", "low", pgtype.UUID{}, pgtype.Timestamptz{Time: yesterday, Valid: true})
		// 2. Overdue in_progress + medium
		createTestTask(t, env.taskRepo, org.ID.String(), proj1.ID.String(), "Overdue InProgress", "in_progress", "medium", pgtype.UUID{}, pgtype.Timestamptz{Time: yesterday, Valid: true})
		// 3. Past due_date but completed + high -> NOT overdue
		createTestTask(t, env.taskRepo, org.ID.String(), proj1.ID.String(), "Past Completed", "completed", "high", pgtype.UUID{}, pgtype.Timestamptz{Time: yesterday, Valid: true})
		// 4. Past due_date but cancelled + urgent -> NOT overdue
		createTestTask(t, env.taskRepo, org.ID.String(), proj2.ID.String(), "Past Cancelled", "cancelled", "urgent", pgtype.UUID{}, pgtype.Timestamptz{Time: yesterday, Valid: true})
		// 5. Due today in_review + high -> due_today, NOT overdue
		createTestTask(t, env.taskRepo, org.ID.String(), proj2.ID.String(), "Due Today Review", "in_review", "high", pgtype.UUID{}, pgtype.Timestamptz{Time: today, Valid: true})
		// 6. Future due date todo + medium -> neither overdue nor due_today
		createTestTask(t, env.taskRepo, org.ID.String(), proj2.ID.String(), "Future Task", "todo", "medium", pgtype.UUID{}, pgtype.Timestamptz{Time: tomorrow, Valid: true})

		metrics, err := env.orgRepo.GetDashboardMetrics(ctx, org.ID.String())
		if err != nil {
			t.Fatalf("GetDashboardMetrics failed: %v", err)
		}

		if metrics.Projects.Total != 2 || metrics.Projects.Active != 2 {
			t.Errorf("expected 2 total/active projects, got %+v", metrics.Projects)
		}
		if metrics.Team.TotalMembers != 3 {
			t.Errorf("expected 3 members, got %d", metrics.Team.TotalMembers)
		}
		if metrics.Tasks.Total != 6 {
			t.Errorf("expected 6 total tasks, got %d", metrics.Tasks.Total)
		}
		if metrics.Tasks.Overdue != 2 {
			t.Errorf("expected 2 overdue tasks, got %d", metrics.Tasks.Overdue)
		}
		if metrics.Tasks.DueToday != 1 {
			t.Errorf("expected 1 due_today task, got %d", metrics.Tasks.DueToday)
		}

		wantStatus := repository.TaskStatusMetrics{
			Todo:       2,
			InProgress: 1,
			InReview:   1,
			Completed:  1,
			Cancelled:  1,
		}
		if metrics.Tasks.ByStatus != wantStatus {
			t.Errorf("unexpected status counts: got %+v, want %+v", metrics.Tasks.ByStatus, wantStatus)
		}

		wantPriority := repository.TaskPriorityMetrics{
			Low:    1,
			Medium: 2,
			High:   2,
			Urgent: 1,
		}
		if metrics.Tasks.ByPriority != wantPriority {
			t.Errorf("unexpected priority counts: got %+v, want %+v", metrics.Tasks.ByPriority, wantPriority)
		}
	})
}

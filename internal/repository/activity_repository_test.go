package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type activityTestEnv struct {
	pool         *pgxpool.Pool
	txManager    *database.TxManager
	activityRepo *repository.ActivityRepository
	projectRepo  *repository.ProjectRepository
}

func setupActivityTestEnv(t *testing.T) *activityTestEnv {
	t.Helper()

	pool, err := database.NewPostgresPool(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return &activityTestEnv{
		pool:         pool,
		txManager:    database.NewTxManager(pool),
		activityRepo: repository.NewActivityRepository(pool),
		projectRepo:  repository.NewProjectRepository(pool),
	}
}

func TestActivityRepository_RecordFilterAndScopes(t *testing.T) {
	env := setupActivityTestEnv(t)
	ctx := context.Background()

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)
	actor1 := createTestUserAndMember(t, env.pool, orgAID, "admin")
	actor2 := createTestUserAndMember(t, env.pool, orgAID, "member")

	projA1 := createTestProject(t, env.projectRepo, orgAID, "Activity Project 1")
	projA2 := createTestProject(t, env.projectRepo, orgAID, "Activity Project 2")
	taskID := parseUUID(t, "33333333-3333-3333-3333-333333333333")
	commentID := parseUUID(t, "44444444-4444-4444-4444-444444444444")

	a1, err := env.activityRepo.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: parseUUID(t, orgAID),
		ActorID:        parseUUID(t, actor1),
		EntityType:     "project",
		EntityID:       projA1.ID,
		Action:         "project.created",
		Metadata:       []byte(`{"name":"Activity Project 1"}`),
	})
	if err != nil || !a1.ID.Valid || a1.ActorName == "" {
		t.Fatalf("RecordActivity a1 failed: %v %+v", err, a1)
	}

	time.Sleep(5 * time.Millisecond)
	taskMeta, _ := json.Marshal(map[string]string{"project_id": projA1.ID.String(), "title": "Task One"})
	a2, err := env.activityRepo.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: parseUUID(t, orgAID),
		ActorID:        parseUUID(t, actor2),
		EntityType:     "task",
		EntityID:       taskID,
		Action:         "task.created",
		Metadata:       taskMeta,
	})
	if err != nil {
		t.Fatalf("RecordActivity a2 failed: %v", err)
	}

	time.Sleep(5 * time.Millisecond)
	commentMeta, _ := json.Marshal(map[string]string{"project_id": projA1.ID.String(), "task_id": taskID.String()})
	a3, err := env.activityRepo.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: parseUUID(t, orgAID),
		ActorID:        parseUUID(t, actor1),
		EntityType:     "comment",
		EntityID:       commentID,
		Action:         "comment.added",
		Metadata:       commentMeta,
	})
	if err != nil {
		t.Fatalf("RecordActivity a3 failed: %v", err)
	}

	// Noise in projA2 and orgB
	_, _ = env.activityRepo.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: parseUUID(t, orgAID),
		ActorID:        parseUUID(t, actor1),
		EntityType:     "project",
		EntityID:       projA2.ID,
		Action:         "project.created",
	})
	_, _ = env.activityRepo.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: parseUUID(t, orgBID),
		ActorID:        pgtype.UUID{},
		EntityType:     "project",
		EntityID:       projA1.ID,
		Action:         "project.created",
	})

	t.Run("lists organization activities newest first and filters accurately", func(t *testing.T) {
		all, total, err := env.activityRepo.ListOrganizationActivities(ctx, repository.ActivityListFilter{
			OrganizationID: orgAID,
			Limit:          20,
			Offset:         0,
		})
		if err != nil || total != 4 || len(all) != 4 {
			t.Fatalf("expected 4 orgA activities, got total=%d len=%d err=%v", total, len(all), err)
		}

		filtered, totalF, err := env.activityRepo.ListOrganizationActivities(ctx, repository.ActivityListFilter{
			OrganizationID: orgAID,
			EntityType:     "task",
			ActorID:        actor2,
			Action:         "task.created",
			Limit:          20,
			Offset:         0,
		})
		if err != nil || totalF != 1 || len(filtered) != 1 || filtered[0].ID != a2.ID {
			t.Fatalf("unexpected filtered activities: total=%d err=%v %+v", totalF, err, filtered)
		}
	})

	t.Run("lists project activities including project and task/comment events", func(t *testing.T) {
		items, total, err := env.activityRepo.ListProjectActivities(ctx, orgAID, projA1.ID.String(), 20, 0)
		if err != nil || total != 3 || len(items) != 3 {
			t.Fatalf("expected 3 project activities, got total=%d len=%d err=%v", total, len(items), err)
		}
		if items[0].ID != a3.ID {
			t.Errorf("expected newest activity first")
		}
	})

	t.Run("lists task activities including task and comment events", func(t *testing.T) {
		items, total, err := env.activityRepo.ListTaskActivities(ctx, orgAID, taskID.String(), 20, 0)
		if err != nil || total != 2 || len(items) != 2 {
			t.Fatalf("expected 2 task activities, got total=%d len=%d err=%v", total, len(items), err)
		}
		if items[0].ID != a3.ID || items[1].ID != a2.ID {
			t.Errorf("unexpected task activity order: %+v", items)
		}
	})

	t.Run("TxManager rolls back project and activity together on failure", func(t *testing.T) {
		errForced := errors.New("forced activity failure")
		err := env.txManager.RunInTx(ctx, func(txCtx context.Context) error {
			proj, err := env.projectRepo.CreateProject(txCtx, repository.Project{
				OrganizationID: parseUUID(t, orgAID),
				Name:           "Rolled Back Project",
			})
			if err != nil {
				return err
			}
			if _, err := env.activityRepo.RecordActivity(txCtx, repository.OrganizationActivity{
				OrganizationID: parseUUID(t, orgAID),
				EntityType:     "project",
				EntityID:       proj.ID,
				Action:         "project.created",
			}); err != nil {
				return err
			}
			return errForced
		})
		if !errors.Is(err, errForced) {
			t.Fatalf("expected forced error, got %v", err)
		}

		projects, err := env.projectRepo.ListProjects(ctx, orgAID)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range projects {
			if p.Name == "Rolled Back Project" {
				t.Fatal("expected project creation to roll back with transaction")
			}
		}
	})
}

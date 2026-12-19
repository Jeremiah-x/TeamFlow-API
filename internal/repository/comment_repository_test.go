package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type commentTestEnv struct {
	pool        *pgxpool.Pool
	commentRepo *repository.CommentRepository
	taskRepo    *repository.TaskRepository
	projectRepo *repository.ProjectRepository
}

func setupCommentTestEnv(t *testing.T) *commentTestEnv {
	t.Helper()

	pool, err := database.NewPostgresPool(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return &commentTestEnv{
		pool:        pool,
		commentRepo: repository.NewCommentRepository(pool),
		taskRepo:    repository.NewTaskRepository(pool),
		projectRepo: repository.NewProjectRepository(pool),
	}
}

func TestCommentRepository_CRUDAndIsolation(t *testing.T) {
	env := setupCommentTestEnv(t)
	ctx := context.Background()

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)
	userID := createTestUserAndMember(t, env.pool, orgAID, "member")

	projA := createTestProject(t, env.projectRepo, orgAID, "Comment Project A")
	projB := createTestProject(t, env.projectRepo, orgBID, "Comment Project B")

	taskA1 := createTestTask(t, env.taskRepo, orgAID, projA.ID.String(), "Task A1", "todo", "medium", pgtype.UUID{}, pgtype.Timestamptz{})
	taskA2 := createTestTask(t, env.taskRepo, orgAID, projA.ID.String(), "Task A2", "todo", "medium", pgtype.UUID{}, pgtype.Timestamptz{})
	taskB := createTestTask(t, env.taskRepo, orgBID, projB.ID.String(), "Task B", "todo", "medium", pgtype.UUID{}, pgtype.Timestamptz{})

	// Cross-organization FK rejected when task belongs to orgB but orgAID is supplied.
	_, err := env.commentRepo.CreateComment(ctx, repository.TaskComment{
		OrganizationID: parseUUID(t, orgAID),
		TaskID:         taskB.ID,
		UserID:         parseUUID(t, userID),
		Content:        "Cross-org comment",
	})
	if constraint, ok := database.ForeignKeyViolation(err); !ok || constraint != "task_comments_task_fk" {
		t.Fatalf("expected task_comments_task_fk violation, got %v", err)
	}

	c1, err := env.commentRepo.CreateComment(ctx, repository.TaskComment{
		OrganizationID: parseUUID(t, orgAID),
		TaskID:         taskA1.ID,
		UserID:         parseUUID(t, userID),
		Content:        "First comment",
	})
	if err != nil {
		t.Fatalf("CreateComment c1 failed: %v", err)
	}
	if !c1.ID.Valid || !c1.CreatedAt.Valid || !c1.UpdatedAt.Valid || c1.AuthorName == "" {
		t.Fatalf("expected generated fields and author name, got %+v", c1)
	}

	time.Sleep(10 * time.Millisecond)
	c2, err := env.commentRepo.CreateComment(ctx, repository.TaskComment{
		OrganizationID: parseUUID(t, orgAID),
		TaskID:         taskA1.ID,
		UserID:         parseUUID(t, userID),
		Content:        "Second comment",
	})
	if err != nil {
		t.Fatalf("CreateComment c2 failed: %v", err)
	}

	// Chronological ordering + scoping to taskA1.
	comments, total, err := env.commentRepo.ListComments(ctx, orgAID, taskA1.ID.String(), 20, 0)
	if err != nil {
		t.Fatalf("ListComments failed: %v", err)
	}
	if total != 2 || len(comments) != 2 || comments[0].ID != c1.ID || comments[1].ID != c2.ID {
		t.Fatalf("expected 2 chronological comments, got total=%d %+v", total, comments)
	}

	// Pagination works.
	paged, totalPaged, err := env.commentRepo.ListComments(ctx, orgAID, taskA1.ID.String(), 1, 1)
	if err != nil || totalPaged != 2 || len(paged) != 1 || paged[0].ID != c2.ID {
		t.Fatalf("unexpected paginated comments: total=%d err=%v %+v", totalPaged, err, paged)
	}

	// Scoping prevents access from wrong task or wrong org.
	if _, err := env.commentRepo.GetCommentByID(ctx, orgAID, taskA2.ID.String(), c1.ID.String()); !errors.Is(err, repository.ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound for wrong task, got %v", err)
	}
	if _, err := env.commentRepo.GetCommentByID(ctx, orgBID, taskA1.ID.String(), c1.ID.String()); !errors.Is(err, repository.ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound for wrong org, got %v", err)
	}

	// Update advances updated_at.
	time.Sleep(10 * time.Millisecond)
	updated, err := env.commentRepo.UpdateComment(ctx, orgAID, taskA1.ID.String(), c1.ID.String(), "Edited first comment")
	if err != nil {
		t.Fatalf("UpdateComment failed: %v", err)
	}
	if updated.Content != "Edited first comment" || !updated.UpdatedAt.Time.After(c1.UpdatedAt.Time) {
		t.Errorf("unexpected updated comment: %+v", updated)
	}

	// Delete scopes by org and task.
	if err := env.commentRepo.DeleteComment(ctx, orgAID, taskA2.ID.String(), c1.ID.String()); !errors.Is(err, repository.ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound for wrong task delete, got %v", err)
	}
	if err := env.commentRepo.DeleteComment(ctx, orgAID, taskA1.ID.String(), c1.ID.String()); err != nil {
		t.Fatalf("DeleteComment failed: %v", err)
	}

	// Deleting task cascades remaining comments.
	if err := env.taskRepo.DeleteTask(ctx, orgAID, projA.ID.String(), taskA1.ID.String()); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}
	if _, err := env.commentRepo.GetCommentByID(ctx, orgAID, taskA1.ID.String(), c2.ID.String()); !errors.Is(err, repository.ErrCommentNotFound) {
		t.Fatalf("expected comment c2 to cascade on task delete, got %v", err)
	}
}

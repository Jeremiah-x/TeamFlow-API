package repository_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

func TestRepositories_RetentionPurge(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	now := time.Now().UTC()
	orgID := createTestOrganization(t, pool)
	userID := createTestUserAndMember(t, pool, orgID, "member")

	var orgUUID, userUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = userUUID.Scan(userID)

	projectRepo := repository.NewProjectRepository(pool)
	proj, err := projectRepo.CreateProject(ctx, repository.Project{
		OrganizationID: orgUUID,
		Name:           "Retention Project",
	})
	if err != nil {
		t.Fatalf("create test project: %v", err)
	}

	// 1. Outbox retention: purge only old published rows; keep recent published, pending, and failed.
	oldPubID := uuid.NewString()
	newPubID := uuid.NewString()
	pendingID := uuid.NewString()
	failedID := uuid.NewString()
	for _, row := range []struct {
		id     string
		status string
		age    time.Duration
	}{
		{oldPubID, "published", 10 * 24 * time.Hour},
		{newPubID, "published", 1 * time.Hour},
		{pendingID, "pending", 10 * 24 * time.Hour},
		{failedID, "failed", 10 * 24 * time.Hour},
	} {
		var pubAt any
		if row.status == "published" {
			pubAt = now.Add(-row.age)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO outbox_events (id, event_type, aggregate_type, aggregate_id, organization_id, payload, status, published_at, created_at)
			VALUES ($1, 'notification:process', 'task', $2, $3, '{}'::jsonb, $4, $5, $6)
		`, row.id, uuid.NewString(), orgID, row.status, pubAt, now.Add(-row.age)); err != nil {
			t.Fatalf("insert outbox test row: %v", err)
		}
	}

	outboxRepo := repository.NewOutboxRepository(pool)
	deletedOutbox, err := outboxRepo.PurgePublishedEvents(ctx, 7*24*time.Hour, 100)
	if err != nil {
		t.Fatalf("PurgePublishedEvents failed: %v", err)
	}
	if deletedOutbox < 1 {
		t.Fatalf("expected at least 1 purged outbox row, got %d", deletedOutbox)
	}
	assertRowExists(t, pool, "outbox_events", oldPubID, false)
	assertRowExists(t, pool, "outbox_events", newPubID, true)
	assertRowExists(t, pool, "outbox_events", pendingID, true)
	assertRowExists(t, pool, "outbox_events", failedID, true)

	// 2. Refresh token retention: purge expired/revoked old tokens, preserve active token.
	rtRepo := repository.NewRefreshTokenRepository(pool)
	expiredRT, err := rtRepo.CreateRefreshToken(ctx, userID, fmt.Sprintf("rt-old-%d", now.UnixNano()), now.Add(-10*24*time.Hour))
	if err != nil {
		t.Fatalf("create expired refresh token: %v", err)
	}
	activeRT, err := rtRepo.CreateRefreshToken(ctx, userID, fmt.Sprintf("rt-active-%d", now.UnixNano()), now.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("create active refresh token: %v", err)
	}
	deletedRT, err := rtRepo.PurgeExpiredTokens(ctx, 7*24*time.Hour, 100)
	if err != nil {
		t.Fatalf("PurgeExpiredTokens failed: %v", err)
	}
	if deletedRT < 1 {
		t.Fatalf("expected at least 1 purged refresh token, got %d", deletedRT)
	}
	assertRowExists(t, pool, "refresh_tokens", expiredRT.ID.String(), false)
	assertRowExists(t, pool, "refresh_tokens", activeRT.ID.String(), true)

	// 3. Password reset token retention: purge old expired token, preserve active token.
	prRepo := repository.NewPasswordResetRepository(pool)
	expiredPR, err := prRepo.CreatePasswordResetToken(ctx, userID, fmt.Sprintf("pr-old-%d", now.UnixNano()), now.Add(-10*24*time.Hour))
	if err != nil {
		t.Fatalf("create expired password reset token: %v", err)
	}
	activePR, err := prRepo.CreatePasswordResetToken(ctx, userID, fmt.Sprintf("pr-active-%d", now.UnixNano()), now.Add(1*time.Hour))
	if err != nil {
		t.Fatalf("create active password reset token: %v", err)
	}
	deletedPR, err := prRepo.PurgeExpiredTokens(ctx, 7*24*time.Hour, 100)
	if err != nil {
		t.Fatalf("PurgeExpiredTokens failed: %v", err)
	}
	if deletedPR < 1 {
		t.Fatalf("expected at least 1 purged password reset token, got %d", deletedPR)
	}
	assertRowExists(t, pool, "password_reset_tokens", expiredPR.ID.String(), false)
	assertRowExists(t, pool, "password_reset_tokens", activePR.ID.String(), true)

	// 4. Task reminder retention: purge old sent/cancelled reminders, keep recent sent and pending.
	taskRepo := repository.NewTaskRepository(pool)
	task, err := taskRepo.CreateTask(ctx, repository.Task{
		OrganizationID: orgUUID,
		ProjectID:      proj.ID,
		Title:          "Retention task",
		Status:         "todo",
		Priority:       "medium",
		AssigneeID:     userUUID,
	})
	if err != nil {
		t.Fatalf("create test task: %v", err)
	}

	oldRemID := uuid.NewString()
	pendingRemID := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO task_reminders (id, organization_id, task_id, user_id, reminder_type, scheduled_at, expected_due_at, status, updated_at)
		VALUES
			($1, $2, $3, $4, 'due_24h', $5, $5, 'sent', $5),
			($6, $2, $3, $4, 'due_1h', $7, $7, 'pending', $5)
	`, oldRemID, orgID, task.ID.String(), userID, now.Add(-40*24*time.Hour), pendingRemID, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert test reminders: %v", err)
	}

	remRepo := repository.NewReminderRepository(pool)
	deletedRem, err := remRepo.PurgeCompletedReminders(ctx, 30*24*time.Hour, 100)
	if err != nil {
		t.Fatalf("PurgeCompletedReminders failed: %v", err)
	}
	if deletedRem < 1 {
		t.Fatalf("expected at least 1 purged reminder, got %d", deletedRem)
	}
	assertRowExists(t, pool, "task_reminders", oldRemID, false)
	assertRowExists(t, pool, "task_reminders", pendingRemID, true)
}

func assertRowExists(t *testing.T, pool *pgxpool.Pool, table, id string, want bool) {
	t.Helper()
	var query string
	switch table {
	case "outbox_events":
		query = "SELECT EXISTS(SELECT 1 FROM outbox_events WHERE id = $1)"
	case "refresh_tokens":
		query = "SELECT EXISTS(SELECT 1 FROM refresh_tokens WHERE id = $1)"
	case "password_reset_tokens":
		query = "SELECT EXISTS(SELECT 1 FROM password_reset_tokens WHERE id = $1)"
	case "task_reminders":
		query = "SELECT EXISTS(SELECT 1 FROM task_reminders WHERE id = $1)"
	default:
		t.Fatalf("unsupported table %q", table)
	}

	var exists bool
	if err := pool.QueryRow(context.Background(), query, id).Scan(&exists); err != nil {
		t.Fatalf("check %s row %s: %v", table, id, err)
	}
	if exists != want {
		t.Fatalf("%s row %s: exists=%v want=%v", table, id, exists, want)
	}
}

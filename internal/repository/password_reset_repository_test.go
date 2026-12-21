package repository_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

func TestPasswordResetRepository_Lifecycle(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	email := fmt.Sprintf("reset-repo-%d@example.com", time.Now().UnixNano())
	userID := createTestUserWithEmail(t, pool, email)

	resetRepo := repository.NewPasswordResetRepository(pool)

	// Creating a second reset token invalidates any previous unused token for the same user.
	hash1 := fmt.Sprintf("reset-hash-1-%d", time.Now().UnixNano())
	if _, err := resetRepo.CreatePasswordResetToken(ctx, userID, hash1, time.Now().UTC().Add(30*time.Minute)); err != nil {
		t.Fatalf("create first reset token: %v", err)
	}

	hash2 := fmt.Sprintf("reset-hash-2-%d", time.Now().UnixNano())
	if _, err := resetRepo.CreatePasswordResetToken(ctx, userID, hash2, time.Now().UTC().Add(30*time.Minute)); err != nil {
		t.Fatalf("create second reset token: %v", err)
	}

	if _, err := resetRepo.ConsumePasswordResetToken(ctx, hash1); !errors.Is(err, repository.ErrPasswordResetTokenUsed) {
		t.Fatalf("expected superseded token to fail with ErrPasswordResetTokenUsed, got %v", err)
	}

	// Active token consumes once and returns the user ID, then rejects reuse.
	gotUserID, err := resetRepo.ConsumePasswordResetToken(ctx, hash2)
	if err != nil || gotUserID != userID {
		t.Fatalf("ConsumePasswordResetToken: got user=%q want=%q err=%v", gotUserID, userID, err)
	}
	if _, err := resetRepo.ConsumePasswordResetToken(ctx, hash2); !errors.Is(err, repository.ErrPasswordResetTokenUsed) {
		t.Fatalf("expected ErrPasswordResetTokenUsed on replay, got %v", err)
	}

	// Expired token fails with ErrPasswordResetTokenExpired.
	expiredHash := fmt.Sprintf("reset-hash-exp-%d", time.Now().UnixNano())
	if _, err := resetRepo.CreatePasswordResetToken(ctx, userID, expiredHash, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatalf("create expired reset token: %v", err)
	}
	if _, err := resetRepo.ConsumePasswordResetToken(ctx, expiredHash); !errors.Is(err, repository.ErrPasswordResetTokenExpired) {
		t.Fatalf("expected ErrPasswordResetTokenExpired, got %v", err)
	}

	// Unknown token fails with ErrPasswordResetTokenNotFound.
	if _, err := resetRepo.ConsumePasswordResetToken(ctx, "nonexistent-hash"); !errors.Is(err, repository.ErrPasswordResetTokenNotFound) {
		t.Fatalf("expected ErrPasswordResetTokenNotFound, got %v", err)
	}
}

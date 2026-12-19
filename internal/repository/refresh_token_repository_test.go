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

func TestUserAndRefreshTokenRepositories(t *testing.T) {
	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("failed to connect to db: %v", err)
	}
	t.Cleanup(pool.Close)

	userRepo := repository.NewUserRepository(pool)
	rtRepo := repository.NewRefreshTokenRepository(pool)

	email := fmt.Sprintf("rt-user-%d@example.com", time.Now().UnixNano())
	user, err := userRepo.CreateUser(ctx, repository.User{
		Email:        email,
		PasswordHash: "hash-1",
		FullName:     "Original Name",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	t.Run("UpdateUserProfile and UpdateUserPassword", func(t *testing.T) {
		time.Sleep(10 * time.Millisecond)
		updated, err := userRepo.UpdateUserProfile(ctx, user.ID.String(), "Updated Name")
		if err != nil || updated.FullName != "Updated Name" || !updated.UpdatedAt.Time.After(user.UpdatedAt.Time) {
			t.Fatalf("UpdateUserProfile failed: %v %+v", err, updated)
		}

		if err := userRepo.UpdateUserPassword(ctx, user.ID.String(), "hash-2"); err != nil {
			t.Fatalf("UpdateUserPassword failed: %v", err)
		}
		got, err := userRepo.GetUserByID(ctx, user.ID.String())
		if err != nil || got.PasswordHash != "hash-2" {
			t.Fatalf("expected updated password hash, got %v %+v", err, got)
		}
	})

	t.Run("RefreshToken rotation and reuse detection", func(t *testing.T) {
		hash1 := fmt.Sprintf("rt-hash-1-%d", time.Now().UnixNano())
		hash2 := fmt.Sprintf("rt-hash-2-%d", time.Now().UnixNano())
		hash3 := fmt.Sprintf("rt-hash-3-%d", time.Now().UnixNano())

		rt1, err := rtRepo.CreateRefreshToken(ctx, user.ID.String(), hash1, time.Now().Add(time.Hour))
		if err != nil || !rt1.ID.Valid {
			t.Fatalf("CreateRefreshToken failed: %v", err)
		}

		// Rotate hash1 -> hash2 succeeds.
		uid, err := rtRepo.RotateRefreshToken(ctx, hash1, hash2, time.Now().Add(time.Hour))
		if err != nil || uid != user.ID.String() {
			t.Fatalf("RotateRefreshToken failed: %v uid=%s", err, uid)
		}

		// Reusing rotated hash1 triggers ErrRefreshTokenRevoked AND revokes hash2.
		_, err = rtRepo.RotateRefreshToken(ctx, hash1, hash3, time.Now().Add(time.Hour))
		if !errors.Is(err, repository.ErrRefreshTokenRevoked) {
			t.Fatalf("expected ErrRefreshTokenRevoked on reuse, got %v", err)
		}

		_, err = rtRepo.RotateRefreshToken(ctx, hash2, hash3, time.Now().Add(time.Hour))
		if !errors.Is(err, repository.ErrRefreshTokenRevoked) {
			t.Fatalf("expected hash2 to be revoked after reuse detection, got %v", err)
		}
	})

	t.Run("RefreshToken expiration, logout revocation, and revoke all", func(t *testing.T) {
		expiredHash := fmt.Sprintf("rt-exp-%d", time.Now().UnixNano())
		if _, err := rtRepo.CreateRefreshToken(ctx, user.ID.String(), expiredHash, time.Now().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := rtRepo.RotateRefreshToken(ctx, expiredHash, "unused", time.Now().Add(time.Hour)); !errors.Is(err, repository.ErrRefreshTokenExpired) {
			t.Fatalf("expected ErrRefreshTokenExpired, got %v", err)
		}

		activeHashA := fmt.Sprintf("rt-a-%d", time.Now().UnixNano())
		activeHashB := fmt.Sprintf("rt-b-%d", time.Now().UnixNano())
		if _, err := rtRepo.CreateRefreshToken(ctx, user.ID.String(), activeHashA, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := rtRepo.CreateRefreshToken(ctx, user.ID.String(), activeHashB, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}

		if err := rtRepo.RevokeRefreshToken(ctx, activeHashA); err != nil {
			t.Fatal(err)
		}
		if _, err := rtRepo.RotateRefreshToken(ctx, activeHashA, "unused", time.Now().Add(time.Hour)); !errors.Is(err, repository.ErrRefreshTokenRevoked) {
			t.Fatalf("expected ErrRefreshTokenRevoked after logout, got %v", err)
		}

		if err := rtRepo.RevokeAllUserRefreshTokens(ctx, user.ID.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := rtRepo.RotateRefreshToken(ctx, activeHashB, "unused", time.Now().Add(time.Hour)); !errors.Is(err, repository.ErrRefreshTokenRevoked) {
			t.Fatalf("expected ErrRefreshTokenRevoked after RevokeAllUserRefreshTokens, got %v", err)
		}
	})
}

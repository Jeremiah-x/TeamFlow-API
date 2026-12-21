package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakePasswordResetRepo struct {
	createdHash   string
	createdUserID string
	consumeUserID string
	err           error
}

func (f *fakePasswordResetRepo) CreatePasswordResetToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) (*repository.PasswordResetToken, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.createdUserID = userID
	f.createdHash = tokenHash
	var id, uid pgtype.UUID
	_ = id.Scan("99999999-9999-9999-9999-999999999999")
	_ = uid.Scan(userID)
	return &repository.PasswordResetToken{ID: id, UserID: uid, TokenHash: tokenHash}, nil
}

func (f *fakePasswordResetRepo) ConsumePasswordResetToken(ctx context.Context, tokenHash string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.consumeUserID, nil
}

type fakePasswordResetUserRepo struct {
	user             *repository.User
	updatedHash      string
	updatedUserID    string
	getErr           error
	updatePasswordFn func() error
}

func (f *fakePasswordResetUserRepo) CreateUser(ctx context.Context, user repository.User) (*repository.User, error) {
	return &user, nil
}

func (f *fakePasswordResetUserRepo) GetUserByEmail(ctx context.Context, email string) (*repository.User, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.user == nil || f.user.Email != email {
		return nil, pgx.ErrNoRows
	}
	return f.user, nil
}

func (f *fakePasswordResetUserRepo) GetUserByID(ctx context.Context, userID string) (*repository.User, error) {
	return f.user, nil
}

func (f *fakePasswordResetUserRepo) UpdateUserProfile(ctx context.Context, userID, fullName string) (*repository.User, error) {
	return f.user, nil
}

func (f *fakePasswordResetUserRepo) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	f.updatedUserID = userID
	f.updatedHash = passwordHash
	if f.updatePasswordFn != nil {
		return f.updatePasswordFn()
	}
	return nil
}

type fakePasswordResetRefreshRepo struct {
	revokedUserIDs []string
}

func (f *fakePasswordResetRefreshRepo) CreateRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) (*repository.RefreshToken, error) {
	return &repository.RefreshToken{}, nil
}
func (f *fakePasswordResetRefreshRepo) RotateRefreshToken(ctx context.Context, oldTokenHash, newTokenHash string, newExpiresAt time.Time) (string, error) {
	return "", nil
}
func (f *fakePasswordResetRefreshRepo) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	return nil
}
func (f *fakePasswordResetRefreshRepo) RevokeAllUserRefreshTokens(ctx context.Context, userID string) error {
	f.revokedUserIDs = append(f.revokedUserIDs, userID)
	return nil
}

func TestUserService_PasswordResetFlow(t *testing.T) {
	ctx := context.Background()
	userID := "11111111-1111-1111-1111-111111111111"
	var userUUID pgtype.UUID
	_ = userUUID.Scan(userID)

	t.Run("RequestPasswordReset emits outbox email:send and hides unknown accounts", func(t *testing.T) {
		userRepo := &fakePasswordResetUserRepo{
			user: &repository.User{ID: userUUID, Email: "alice@example.com", FullName: "Alice"},
		}
		resetRepo := &fakePasswordResetRepo{}
		outboxRec := &fakeOutboxRecorder{}
		refreshRepo := &fakePasswordResetRefreshRepo{}

		svc := service.NewUserService(userRepo).
			WithAuth(refreshRepo, nil, "secret").
			WithPasswordReset(resetRepo, outboxRec, "https://app.teamflow.dev")

		// Unknown email succeeds silently with zero tokens/outbox events created.
		if err := svc.RequestPasswordReset(ctx, "unknown@example.com"); err != nil {
			t.Fatalf("expected silent nil for unknown email, got %v", err)
		}
		if len(outboxRec.events) != 0 || resetRepo.createdHash != "" {
			t.Fatalf("expected no token/outbox event for unknown email")
		}

		// Known email stores SHA-256 token hash and enqueues email:send with reset link.
		if err := svc.RequestPasswordReset(ctx, "alice@example.com"); err != nil {
			t.Fatalf("RequestPasswordReset failed: %v", err)
		}
		if len(outboxRec.events) != 1 || outboxRec.events[0].EventType != jobs.TypeEmailSend {
			t.Fatalf("expected 1 email:send outbox event, got %+v", outboxRec.events)
		}

		var payload jobs.SendEmailPayload
		if err := json.Unmarshal(outboxRec.events[0].Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.To != "alice@example.com" || !strings.Contains(payload.HTML, "https://app.teamflow.dev/reset-password?token=") {
			t.Fatalf("unexpected email payload: %+v", payload)
		}

		// Invalid syntax fails with ErrInvalidInput.
		if err := svc.RequestPasswordReset(ctx, "not-an-email"); !errors.Is(err, service.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for invalid email, got %v", err)
		}
	})

	t.Run("ResetPassword updates password hash, revokes refresh tokens, and translates errors", func(t *testing.T) {
		userRepo := &fakePasswordResetUserRepo{
			user: &repository.User{ID: userUUID, Email: "alice@example.com"},
		}
		resetRepo := &fakePasswordResetRepo{consumeUserID: userID}
		refreshRepo := &fakePasswordResetRefreshRepo{}

		svc := service.NewUserService(userRepo).
			WithAuth(refreshRepo, nil, "secret").
			WithPasswordReset(resetRepo, &fakeOutboxRecorder{}, "https://app.teamflow.dev")

		if err := svc.ResetPassword(ctx, "raw-reset-token", "newStrongPassword123"); err != nil {
			t.Fatalf("ResetPassword failed: %v", err)
		}
		if userRepo.updatedUserID != userID || userRepo.updatedHash == "" {
			t.Fatalf("expected password hash updated for %s", userID)
		}
		ok, err := auth.VerifyPassword("newStrongPassword123", userRepo.updatedHash)
		if err != nil || !ok {
			t.Fatalf("new password failed Argon2id verification: ok=%v err=%v", ok, err)
		}
		if len(refreshRepo.revokedUserIDs) != 1 || refreshRepo.revokedUserIDs[0] != userID {
			t.Fatalf("expected all refresh tokens revoked, got %v", refreshRepo.revokedUserIDs)
		}

		resetRepo.err = repository.ErrPasswordResetTokenExpired
		if err := svc.ResetPassword(ctx, "raw-reset-token", "newStrongPassword123"); !errors.Is(err, service.ErrPasswordResetTokenExpired) {
			t.Fatalf("expected ErrPasswordResetTokenExpired, got %v", err)
		}

		resetRepo.err = repository.ErrPasswordResetTokenUsed
		if err := svc.ResetPassword(ctx, "raw-reset-token", "newStrongPassword123"); !errors.Is(err, service.ErrPasswordResetTokenUsed) {
			t.Fatalf("expected ErrPasswordResetTokenUsed, got %v", err)
		}
	})
}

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

type invitationTestEnv struct {
	pool    *pgxpool.Pool
	invRepo *repository.InvitationRepository
	orgRepo *repository.OrganizationRepository
}

func setupInvitationTestEnv(t *testing.T) *invitationTestEnv {
	t.Helper()

	ctx := context.Background()
	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return &invitationTestEnv{
		pool:    pool,
		invRepo: repository.NewInvitationRepository(pool),
		orgRepo: repository.NewOrganizationRepository(pool),
	}
}

func createTestUserWithEmail(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()

	var userID pgtype.UUID
	err := pool.QueryRow(
		context.Background(),
		`INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, $3) RETURNING id`,
		email,
		"fake_hash",
		"Invited User",
	).Scan(&userID)
	if err != nil {
		t.Fatalf("failed to create test user: %v", err)
	}

	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", userID); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})

	return userID.String()
}

func TestInvitationRepository_Lifecycle(t *testing.T) {
	env := setupInvitationTestEnv(t)
	ctx := context.Background()

	orgID := createTestOrganization(t, env.pool)
	otherOrgID := createTestOrganization(t, env.pool)
	adminID := createTestUserAndMember(t, env.pool, orgID, "admin")

	inviteeEmail := fmt.Sprintf("invitee-%d@example.com", time.Now().UnixNano())
	inviteeID := createTestUserWithEmail(t, env.pool, inviteeEmail)
	wrongEmail := fmt.Sprintf("wrong-%d@example.com", time.Now().UnixNano())
	wrongUserID := createTestUserWithEmail(t, env.pool, wrongEmail)

	tokenHash1 := fmt.Sprintf("hash-1-%d", time.Now().UnixNano())

	created, err := env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
		OrganizationID: parseUUID(t, orgID),
		Email:          inviteeEmail,
		Role:           "member",
		TokenHash:      tokenHash1,
		InvitedBy:      parseUUID(t, adminID),
		ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("CreateInvitation failed: %v", err)
	}
	if !created.ID.Valid || !created.CreatedAt.Valid {
		t.Fatal("expected generated ID and created_at")
	}

	t.Run("rejects duplicate active invitation case-insensitively", func(t *testing.T) {
		_, err := env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
			OrganizationID: parseUUID(t, orgID),
			Email:          "INVITEE-" + inviteeEmail[8:],
			Role:           "viewer",
			TokenHash:      fmt.Sprintf("hash-dup-%d", time.Now().UnixNano()),
			InvitedBy:      parseUUID(t, adminID),
			ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true},
		})
		if !errors.Is(err, repository.ErrInvitationAlreadyExists) {
			t.Fatalf("expected ErrInvitationAlreadyExists, got %v", err)
		}
	})

	t.Run("lists invitations scoped to organization", func(t *testing.T) {
		list, err := env.invRepo.ListInvitations(ctx, orgID)
		if err != nil || len(list) != 1 || list[0].ID != created.ID {
			t.Fatalf("unexpected list for org: %v %+v", err, list)
		}

		otherList, err := env.invRepo.ListInvitations(ctx, otherOrgID)
		if err != nil || len(otherList) != 0 {
			t.Fatalf("expected empty list for other org, got %v %+v", err, otherList)
		}
	})

	t.Run("rejects wrong email on accept without consuming invitation", func(t *testing.T) {
		_, err := env.invRepo.AcceptInvitation(ctx, tokenHash1, wrongUserID, wrongEmail)
		if !errors.Is(err, repository.ErrInvitationEmailMismatch) {
			t.Fatalf("expected ErrInvitationEmailMismatch, got %v", err)
		}
	})

	t.Run("accepts invitation transactionally and prevents reuse", func(t *testing.T) {
		member, err := env.invRepo.AcceptInvitation(ctx, tokenHash1, inviteeID, inviteeEmail)
		if err != nil {
			t.Fatalf("AcceptInvitation failed: %v", err)
		}
		if member.Role != "member" || member.UserID.String() != inviteeID {
			t.Errorf("unexpected member created: %+v", member)
		}

		role, err := env.orgRepo.GetMemberRole(ctx, inviteeID, orgID)
		if err != nil || role != "member" {
			t.Fatalf("expected member role in DB, got role=%q err=%v", role, err)
		}

		// Reusing accepted token fails.
		_, err = env.invRepo.AcceptInvitation(ctx, tokenHash1, inviteeID, inviteeEmail)
		if !errors.Is(err, repository.ErrInvitationAlreadyAccepted) {
			t.Fatalf("expected ErrInvitationAlreadyAccepted, got %v", err)
		}

		// Cannot re-invite someone who is already a member.
		_, err = env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
			OrganizationID: parseUUID(t, orgID),
			Email:          inviteeEmail,
			Role:           "admin",
			TokenHash:      fmt.Sprintf("hash-already-%d", time.Now().UnixNano()),
			InvitedBy:      parseUUID(t, adminID),
			ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true},
		})
		if !errors.Is(err, repository.ErrAlreadyOrganizationMember) {
			t.Fatalf("expected ErrAlreadyOrganizationMember, got %v", err)
		}
	})
}

func TestInvitationRepository_RevokeAndExpiry(t *testing.T) {
	env := setupInvitationTestEnv(t)
	ctx := context.Background()

	orgID := createTestOrganization(t, env.pool)
	otherOrgID := createTestOrganization(t, env.pool)
	adminID := createTestUserAndMember(t, env.pool, orgID, "admin")

	email1 := fmt.Sprintf("revoked-%d@example.com", time.Now().UnixNano())
	user1 := createTestUserWithEmail(t, env.pool, email1)
	hash1 := fmt.Sprintf("hash-rev-%d", time.Now().UnixNano())

	inv1, err := env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
		OrganizationID: parseUUID(t, orgID),
		Email:          email1,
		Role:           "viewer",
		TokenHash:      hash1,
		InvitedBy:      parseUUID(t, adminID),
		ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wrong org cannot revoke.
	if err := env.invRepo.RevokeInvitation(ctx, otherOrgID, inv1.ID.String()); !errors.Is(err, repository.ErrInvitationNotFound) {
		t.Fatalf("expected ErrInvitationNotFound for wrong org, got %v", err)
	}

	if err := env.invRepo.RevokeInvitation(ctx, orgID, inv1.ID.String()); err != nil {
		t.Fatalf("RevokeInvitation failed: %v", err)
	}

	if err := env.invRepo.RevokeInvitation(ctx, orgID, inv1.ID.String()); !errors.Is(err, repository.ErrInvitationRevoked) {
		t.Fatalf("expected ErrInvitationRevoked on second revoke, got %v", err)
	}

	if _, err := env.invRepo.AcceptInvitation(ctx, hash1, user1, email1); !errors.Is(err, repository.ErrInvitationRevoked) {
		t.Fatalf("expected ErrInvitationRevoked on accept, got %v", err)
	}

	// Re-inviting after revocation is allowed.
	expiredHash := fmt.Sprintf("hash-exp-%d", time.Now().UnixNano())
	_, err = env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
		OrganizationID: parseUUID(t, orgID),
		Email:          email1,
		Role:           "member",
		TokenHash:      expiredHash,
		InvitedBy:      parseUUID(t, adminID),
		ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(-1 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("re-invite after revoke failed: %v", err)
	}

	// Expired token cannot be accepted.
	if _, err := env.invRepo.AcceptInvitation(ctx, expiredHash, user1, email1); !errors.Is(err, repository.ErrInvitationExpired) {
		t.Fatalf("expected ErrInvitationExpired, got %v", err)
	}

	// Re-inviting after expiry succeeds.
	freshHash := fmt.Sprintf("hash-fresh-%d", time.Now().UnixNano())
	freshInv, err := env.invRepo.CreateInvitation(ctx, repository.OrganizationInvitation{
		OrganizationID: parseUUID(t, orgID),
		Email:          email1,
		Role:           "member",
		TokenHash:      freshHash,
		InvitedBy:      parseUUID(t, adminID),
		ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("re-invite after expiry failed: %v", err)
	}

	// Lookup by ID and token hash + delivery status lifecycle.
	byID, err := env.invRepo.GetInvitationByID(ctx, freshInv.ID.String())
	if err != nil || byID.OrganizationName == "" || byID.DeliveryStatus != repository.InvitationDeliveryPending {
		t.Fatalf("GetInvitationByID failed: inv=%+v err=%v", byID, err)
	}

	byHash, err := env.invRepo.GetInvitationByTokenHash(ctx, freshHash)
	if err != nil || byHash.ID != freshInv.ID {
		t.Fatalf("GetInvitationByTokenHash failed: inv=%+v err=%v", byHash, err)
	}

	if err := env.invRepo.MarkInvitationDeliveryProcessing(ctx, freshInv.ID.String()); err != nil {
		t.Fatalf("MarkInvitationDeliveryProcessing: %v", err)
	}
	if err := env.invRepo.MarkInvitationDeliveryFailed(ctx, freshInv.ID.String(), "rate limit 429"); err != nil {
		t.Fatalf("MarkInvitationDeliveryFailed: %v", err)
	}
	if err := env.invRepo.MarkInvitationDeliverySent(ctx, freshInv.ID.String(), "re_msg_999"); err != nil {
		t.Fatalf("MarkInvitationDeliverySent: %v", err)
	}

	updated, err := env.invRepo.GetInvitationByID(ctx, freshInv.ID.String())
	if err != nil {
		t.Fatalf("reload invitation after sent: %v", err)
	}
	if updated.DeliveryStatus != repository.InvitationDeliverySent || updated.ProviderMessageID.String != "re_msg_999" || updated.DeliveryError.Valid || !updated.DeliveredAt.Valid {
		t.Fatalf("unexpected delivery tracking state: %+v", updated)
	}
}

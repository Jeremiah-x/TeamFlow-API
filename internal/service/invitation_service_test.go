package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeInvitationRepository struct {
	CreatedInv     repository.OrganizationInvitation
	Invitations    []repository.OrganizationInvitation
	Invitation     *repository.OrganizationInvitation
	Member         *repository.OrganizationMember
	Err            error
	MarkErr        error
	CreateCalls    int
	ListCalls      int
	RevokeCalls    int
	AcceptCalls    int
	GetByIDCalls   int
	GetByHashCalls int
	ProcessingIDs  []string
	SentCalls      []struct{ ID, MsgID string }
	FailedCalls    []struct{ ID, Err string }
	ReceivedOrgID  string
	ReceivedInvID  string
	ReceivedHash   string
	ReceivedUserID string
	ReceivedEmail  string
}

func (f *FakeInvitationRepository) CreateInvitation(ctx context.Context, inv repository.OrganizationInvitation) (*repository.OrganizationInvitation, error) {
	f.CreateCalls++
	f.CreatedInv = inv
	if f.Err != nil {
		return nil, f.Err
	}
	inv.ID = pgtype.UUID{Bytes: [16]byte{0x99}, Valid: true}
	return &inv, nil
}

func (f *FakeInvitationRepository) ListInvitations(ctx context.Context, organizationID string) ([]repository.OrganizationInvitation, error) {
	f.ListCalls++
	f.ReceivedOrgID = organizationID
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Invitations, nil
}

func (f *FakeInvitationRepository) RevokeInvitation(ctx context.Context, organizationID, invitationID string) error {
	f.RevokeCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedInvID = invitationID
	return f.Err
}

func (f *FakeInvitationRepository) AcceptInvitation(ctx context.Context, tokenHash, userID, userEmail string) (*repository.OrganizationMember, error) {
	f.AcceptCalls++
	f.ReceivedHash = tokenHash
	f.ReceivedUserID = userID
	f.ReceivedEmail = userEmail
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Member, nil
}

func (f *FakeInvitationRepository) GetInvitationByID(ctx context.Context, invitationID string) (*repository.OrganizationInvitation, error) {
	f.GetByIDCalls++
	f.ReceivedInvID = invitationID
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Invitation == nil {
		return nil, repository.ErrInvitationNotFound
	}
	return f.Invitation, nil
}

func (f *FakeInvitationRepository) GetInvitationByTokenHash(ctx context.Context, tokenHash string) (*repository.OrganizationInvitation, error) {
	f.GetByHashCalls++
	f.ReceivedHash = tokenHash
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Invitation == nil {
		return nil, repository.ErrInvitationNotFound
	}
	return f.Invitation, nil
}

func (f *FakeInvitationRepository) MarkInvitationDeliveryProcessing(ctx context.Context, invitationID string) error {
	f.ProcessingIDs = append(f.ProcessingIDs, invitationID)
	return f.MarkErr
}

func (f *FakeInvitationRepository) MarkInvitationDeliverySent(ctx context.Context, invitationID, providerMessageID string) error {
	f.SentCalls = append(f.SentCalls, struct{ ID, MsgID string }{ID: invitationID, MsgID: providerMessageID})
	return f.MarkErr
}

func (f *FakeInvitationRepository) MarkInvitationDeliveryFailed(ctx context.Context, invitationID, errMsg string) error {
	f.FailedCalls = append(f.FailedCalls, struct{ ID, Err string }{ID: invitationID, Err: errMsg})
	return f.MarkErr
}

type FakeInvitationUserReader struct {
	User *repository.User
	Err  error
}

func (f *FakeInvitationUserReader) GetUserByID(ctx context.Context, userID string) (*repository.User, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	return f.User, nil
}

func TestInvitationService_InviteMember(t *testing.T) {
	ctx := context.Background()
	const (
		adminID = "11111111-1111-1111-1111-111111111111"
		orgID   = "22222222-2222-2222-2222-222222222222"
	)

	t.Run("creates invitation with hashed token and default member role", func(t *testing.T) {
		invRepo := &FakeInvitationRepository{}
		orgReader := &FakeTaskOrgReader{Role: "admin"}
		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, orgReader)

		res, err := srv.InviteMember(ctx, adminID, orgID, "  NewUser@Example.COM ", "")
		if err != nil {
			t.Fatalf("InviteMember failed: %v", err)
		}
		if res.RawToken == "" || res.DeliveryStatus != "deferred" {
			t.Fatalf("expected raw token and deferred delivery status, got %+v", res)
		}
		if invRepo.CreatedInv.Email != "newuser@example.com" || invRepo.CreatedInv.Role != "member" {
			t.Errorf("expected normalized email and default member role, got %+v", invRepo.CreatedInv)
		}

		// Stored token hash must equal SHA-256 of raw token (never store raw token).
		sum := sha256.Sum256([]byte(res.RawToken))
		wantHash := hex.EncodeToString(sum[:])
		if invRepo.CreatedInv.TokenHash == res.RawToken || invRepo.CreatedInv.TokenHash != wantHash {
			t.Fatalf("stored token hash mismatch")
		}
	})

	t.Run("rejects non-admin, invalid inputs, and conflicts", func(t *testing.T) {
		cases := []struct {
			name    string
			role    string
			email   string
			invRole string
			repoErr error
			wantErr error
		}{
			{"invalid email", "admin", "bad-email", "member", nil, service.ErrInvalidInvitationEmail},
			{"invalid role", "admin", "a@b.com", "owner", nil, service.ErrInvalidRole},
			{"non-admin member", "member", "a@b.com", "member", nil, service.ErrInsufficientPermissions},
			{"already member", "admin", "a@b.com", "member", repository.ErrAlreadyOrganizationMember, service.ErrAlreadyOrganizationMember},
			{"duplicate active invitation", "admin", "a@b.com", "member", repository.ErrInvitationAlreadyExists, service.ErrInvitationAlreadyExists},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				invRepo := &FakeInvitationRepository{Err: tc.repoErr}
				orgReader := &FakeTaskOrgReader{Role: tc.role}
				srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, orgReader)

				_, err := srv.InviteMember(ctx, adminID, orgID, tc.email, tc.invRole)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got %v", tc.wantErr, err)
				}
			})
		}
	})
}

func TestInvitationService_ListRevokeAccept(t *testing.T) {
	ctx := context.Background()
	const (
		adminID = "11111111-1111-1111-1111-111111111111"
		orgID   = "22222222-2222-2222-2222-222222222222"
		invID   = "33333333-3333-3333-3333-333333333333"
		userID  = "44444444-4444-4444-4444-444444444444"
	)

	t.Run("list and revoke enforce admin", func(t *testing.T) {
		invRepo := &FakeInvitationRepository{}
		orgReader := &FakeTaskOrgReader{Role: "member"}
		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, orgReader)

		if _, err := srv.ListInvitations(ctx, adminID, orgID); !errors.Is(err, service.ErrInsufficientPermissions) {
			t.Fatalf("expected ErrInsufficientPermissions on list, got %v", err)
		}
		if err := srv.RevokeInvitation(ctx, adminID, orgID, invID); !errors.Is(err, service.ErrInsufficientPermissions) {
			t.Fatalf("expected ErrInsufficientPermissions on revoke, got %v", err)
		}

		orgReader.Role = "admin"
		invRepo.Invitations = []repository.OrganizationInvitation{{Email: "x@y.com"}}
		list, err := srv.ListInvitations(ctx, adminID, orgID)
		if err != nil || len(list) != 1 {
			t.Fatalf("expected 1 invitation, got %v %+v", err, list)
		}

		if err := srv.RevokeInvitation(ctx, adminID, orgID, invID); err != nil {
			t.Fatalf("expected revoke success, got %v", err)
		}
	})

	t.Run("accept hashes token and translates errors", func(t *testing.T) {
		userReader := &FakeInvitationUserReader{
			User: &repository.User{
				ID:    pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
				Email: "invitee@example.com",
			},
		}
		invRepo := &FakeInvitationRepository{
			Member: &repository.OrganizationMember{Role: "member"},
		}
		srv := service.NewInvitationService(invRepo, userReader, &FakeTaskOrgReader{})

		if _, err := srv.AcceptInvitation(ctx, userID, "   "); !errors.Is(err, service.ErrInvalidInvitationToken) {
			t.Fatalf("expected ErrInvalidInvitationToken, got %v", err)
		}

		member, err := srv.AcceptInvitation(ctx, userID, "raw-token-value")
		if err != nil || member.Role != "member" {
			t.Fatalf("AcceptInvitation failed: %v %+v", err, member)
		}

		sum := sha256.Sum256([]byte("raw-token-value"))
		if invRepo.ReceivedHash != hex.EncodeToString(sum[:]) {
			t.Errorf("expected SHA-256 hash to be passed to repo")
		}

		invRepo.Err = repository.ErrInvitationEmailMismatch
		if _, err := srv.AcceptInvitation(ctx, userID, "raw-token-value"); !errors.Is(err, service.ErrInvitationEmailMismatch) {
			t.Fatalf("expected ErrInvitationEmailMismatch, got %v", err)
		}

		userReader.Err = pgx.ErrNoRows
		if _, err := srv.AcceptInvitation(ctx, userID, "raw-token-value"); !errors.Is(err, service.ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})
}

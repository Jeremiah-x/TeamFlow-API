package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	DefaultInvitationTTL  = 7 * 24 * time.Hour
	DefaultInvitationRole = "member"
)

var (
	ErrInvalidInvitationID       = errors.New("invalid invitation ID")
	ErrInvalidInvitationEmail    = errors.New("invalid invitation email")
	ErrInvalidInvitationToken    = errors.New("invalid invitation token")
	ErrInvitationNotFound        = errors.New("invitation not found")
	ErrInvitationAlreadyExists   = errors.New("an active invitation already exists for this email")
	ErrInvitationExpired         = errors.New("invitation has expired")
	ErrInvitationRevoked         = errors.New("invitation has been revoked")
	ErrInvitationAlreadyAccepted = errors.New("invitation has already been accepted")
	ErrInvitationEmailMismatch   = errors.New("authenticated user email does not match invitation email")
	ErrAlreadyOrganizationMember = errors.New("user is already a member of this organization")
	ErrUserNotFound              = errors.New("user not found")
)

type InvitationRepository interface {
	CreateInvitation(ctx context.Context, inv repository.OrganizationInvitation) (*repository.OrganizationInvitation, error)
	ListInvitations(ctx context.Context, organizationID string) ([]repository.OrganizationInvitation, error)
	RevokeInvitation(ctx context.Context, organizationID, invitationID string) error
	AcceptInvitation(ctx context.Context, tokenHash, userID, userEmail string) (*repository.OrganizationMember, error)
}

type InvitationUserReader interface {
	GetUserByID(ctx context.Context, userID string) (*repository.User, error)
}

type InvitationOrgReader interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type InviteMemberResult struct {
	Invitation     *repository.OrganizationInvitation
	RawToken       string
	DeliveryStatus string
}

type InvitationService struct {
	invRepo          InvitationRepository
	userReader       InvitationUserReader
	orgReader        InvitationOrgReader
	txRunner         TxRunner
	activityRecorder ActivityRecorder
}

func NewInvitationService(
	invRepo InvitationRepository,
	userReader InvitationUserReader,
	orgReader InvitationOrgReader,
) *InvitationService {
	return &InvitationService{
		invRepo:    invRepo,
		userReader: userReader,
		orgReader:  orgReader,
	}
}

func (s *InvitationService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *InvitationService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

func generateSecureToken() (rawToken string, tokenHash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate random invitation token: %w", err)
	}

	rawToken = base64.RawURLEncoding.EncodeToString(buf)
	tokenHash = hashInvitationToken(rawToken)
	return rawToken, tokenHash, nil
}

func hashInvitationToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func (s *InvitationService) requireAdmin(ctx context.Context, userID, organizationID string) error {
	role, err := s.orgReader.GetMemberRole(ctx, userID, organizationID)
	if err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return ErrMembershipNotFound
		}
		return fmt.Errorf("check organization role: %w", err)
	}
	if role != "admin" {
		return ErrInsufficientPermissions
	}
	return nil
}

func (s *InvitationService) InviteMember(
	ctx context.Context,
	actorUserID, organizationID, email, role string,
) (*InviteMemberResult, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > 255 {
		return nil, ErrInvalidInvitationEmail
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || !strings.EqualFold(addr.Address, email) {
		return nil, ErrInvalidInvitationEmail
	}

	role = strings.TrimSpace(role)
	if role == "" {
		role = DefaultInvitationRole
	}
	if !isValidRole(role) {
		return nil, ErrInvalidRole
	}

	if err := s.requireAdmin(ctx, actorUUID.String(), orgUUID.String()); err != nil {
		return nil, err
	}

	rawToken, tokenHash, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	expiresAt := time.Now().UTC().Add(DefaultInvitationTTL)
	var created *repository.OrganizationInvitation
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		created, err = s.invRepo.CreateInvitation(txCtx, repository.OrganizationInvitation{
			OrganizationID: orgUUID,
			Email:          email,
			Role:           role,
			TokenHash:      tokenHash,
			InvitedBy:      actorUUID,
			ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
		})
		if err != nil {
			switch {
			case errors.Is(err, repository.ErrAlreadyOrganizationMember):
				return ErrAlreadyOrganizationMember
			case errors.Is(err, repository.ErrInvitationAlreadyExists):
				return ErrInvitationAlreadyExists
			default:
				return fmt.Errorf("create invitation: %w", err)
			}
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "invitation", created.ID, "member.invited", map[string]any{
			"email": created.Email,
			"role":  created.Role,
		})
	})
	if err != nil {
		return nil, err
	}

	return &InviteMemberResult{
		Invitation:     created,
		RawToken:       rawToken,
		DeliveryStatus: "deferred",
	}, nil
}

func (s *InvitationService) ListInvitations(
	ctx context.Context,
	actorUserID, organizationID string,
) ([]repository.OrganizationInvitation, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	if err := s.requireAdmin(ctx, actorUUID.String(), orgUUID.String()); err != nil {
		return nil, err
	}

	invitations, err := s.invRepo.ListInvitations(ctx, orgUUID.String())
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}

	return invitations, nil
}

func (s *InvitationService) RevokeInvitation(
	ctx context.Context,
	actorUserID, organizationID, invitationID string,
) error {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return err
	}

	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return err
	}

	invUUID, err := parseUUIDString(invitationID, ErrInvalidInvitationID)
	if err != nil {
		return err
	}

	if err := s.requireAdmin(ctx, actorUUID.String(), orgUUID.String()); err != nil {
		return err
	}

	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if err := s.invRepo.RevokeInvitation(txCtx, orgUUID.String(), invUUID.String()); err != nil {
			switch {
			case errors.Is(err, repository.ErrInvitationNotFound):
				return ErrInvitationNotFound
			case errors.Is(err, repository.ErrInvitationAlreadyAccepted):
				return ErrInvitationAlreadyAccepted
			case errors.Is(err, repository.ErrInvitationRevoked):
				return ErrInvitationRevoked
			default:
				return fmt.Errorf("revoke invitation: %w", err)
			}
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "invitation", invUUID, "invitation.revoked", nil)
	})
}

func (s *InvitationService) AcceptInvitation(
	ctx context.Context,
	actorUserID, rawToken string,
) (*repository.OrganizationMember, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, ErrInvalidInvitationToken
	}

	user, err := s.userReader.GetUserByID(ctx, actorUUID.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("load accepting user: %w", err)
	}

	tokenHash := hashInvitationToken(rawToken)
	var member *repository.OrganizationMember
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		member, err = s.invRepo.AcceptInvitation(txCtx, tokenHash, user.ID.String(), user.Email)
		if err != nil {
			switch {
			case errors.Is(err, repository.ErrInvitationNotFound):
				return ErrInvitationNotFound
			case errors.Is(err, repository.ErrInvitationRevoked):
				return ErrInvitationRevoked
			case errors.Is(err, repository.ErrInvitationAlreadyAccepted):
				return ErrInvitationAlreadyAccepted
			case errors.Is(err, repository.ErrInvitationExpired):
				return ErrInvitationExpired
			case errors.Is(err, repository.ErrInvitationEmailMismatch):
				return ErrInvitationEmailMismatch
			case errors.Is(err, repository.ErrAlreadyOrganizationMember):
				return ErrAlreadyOrganizationMember
			default:
				return fmt.Errorf("accept invitation: %w", err)
			}
		}

		return recordActivity(txCtx, s.activityRecorder, member.OrganizationID, user.ID.String(), "member", member.UserID, "member.joined", map[string]any{
			"role": member.Role,
		})
	})
	if err != nil {
		return nil, err
	}

	return member, nil
}

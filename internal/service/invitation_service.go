package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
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
	GetInvitationByID(ctx context.Context, invitationID string) (*repository.OrganizationInvitation, error)
	GetInvitationByTokenHash(ctx context.Context, tokenHash string) (*repository.OrganizationInvitation, error)
	MarkInvitationDeliveryProcessing(ctx context.Context, invitationID string) error
	MarkInvitationDeliverySent(ctx context.Context, invitationID, providerMessageID string) error
	MarkInvitationDeliveryFailed(ctx context.Context, invitationID, errMsg string) error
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
	outboxRecorder   OutboxRecorder
	emailProvider    email.Provider
	emailFrom        string
	appBaseURL       string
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
		appBaseURL: "http://localhost:3000",
		emailFrom:  "onboarding@resend.dev",
	}
}

func (s *InvitationService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *InvitationService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

// WithOutbox configures transactional outbox event emission on invitation creation.
func (s *InvitationService) WithOutbox(txRunner TxRunner, recorder OutboxRecorder) *InvitationService {
	if txRunner != nil {
		s.txRunner = txRunner
	}
	s.outboxRecorder = recorder
	return s
}

// WithEmail configures transactional email delivery for invitation jobs.
func (s *InvitationService) WithEmail(provider email.Provider, emailFrom, appBaseURL string) *InvitationService {
	s.emailProvider = provider
	if strings.TrimSpace(emailFrom) != "" {
		s.emailFrom = strings.TrimSpace(emailFrom)
	}
	if strings.TrimRight(strings.TrimSpace(appBaseURL), "/") != "" {
		s.appBaseURL = strings.TrimRight(strings.TrimSpace(appBaseURL), "/")
	}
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

		if err := recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "invitation", created.ID, "member.invited", map[string]any{
			"email": created.Email,
			"role":  created.Role,
		}); err != nil {
			return err
		}

		if s.outboxRecorder != nil {
			payload, err := json.Marshal(jobs.SendInvitationEmailPayload{
				InvitationID: created.ID.String(),
				RawToken:     rawToken,
			})
			if err != nil {
				return fmt.Errorf("marshal invitation outbox payload: %w", err)
			}
			if _, err := s.outboxRecorder.EnqueueOutboxEvent(txCtx, repository.OutboxEvent{
				EventType:      jobs.TypeInvitationSend,
				AggregateType:  "invitation",
				AggregateID:    created.ID,
				OrganizationID: orgUUID,
				Payload:        payload,
			}); err != nil {
				return fmt.Errorf("enqueue invitation outbox event: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if s.outboxRecorder != nil {
		return &InviteMemberResult{
			Invitation:     created,
			DeliveryStatus: repository.InvitationDeliveryPending,
		}, nil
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

// GetInvitationByToken validates an invitation token and returns its public invitation metadata.
func (s *InvitationService) GetInvitationByToken(ctx context.Context, rawToken string) (*repository.OrganizationInvitation, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, ErrInvalidInvitationToken
	}

	tokenHash := hashInvitationToken(rawToken)
	inv, err := s.invRepo.GetInvitationByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, repository.ErrInvitationNotFound) {
			return nil, ErrInvitationNotFound
		}
		return nil, fmt.Errorf("get invitation by token: %w", err)
	}

	if inv.RevokedAt.Valid {
		return nil, ErrInvitationRevoked
	}
	if inv.AcceptedAt.Valid {
		return nil, ErrInvitationAlreadyAccepted
	}
	if !inv.ExpiresAt.Valid || !inv.ExpiresAt.Time.After(time.Now().UTC()) {
		return nil, ErrInvitationExpired
	}

	return inv, nil
}

// ProcessInvitationSend delivers the invitation email via the configured email provider and records business delivery status.
func (s *InvitationService) ProcessInvitationSend(ctx context.Context, payload jobs.SendInvitationEmailPayload) error {
	invUUID, err := parseUUIDString(payload.InvitationID, ErrInvalidInvitationID)
	if err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}

	rawToken := strings.TrimSpace(payload.RawToken)
	if rawToken == "" {
		return fmt.Errorf("%w: invitation raw_token missing from payload", asynq.SkipRetry)
	}

	inv, err := s.invRepo.GetInvitationByID(ctx, invUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrInvitationNotFound) {
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		return fmt.Errorf("load invitation: %w", err)
	}

	// Idempotency guard: never send the same invitation twice if already recorded as sent.
	if inv.DeliveryStatus == repository.InvitationDeliverySent {
		return nil
	}

	if inv.RevokedAt.Valid {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), "invitation has been revoked")
		return fmt.Errorf("%w: %v", asynq.SkipRetry, ErrInvitationRevoked)
	}
	if inv.AcceptedAt.Valid {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), "invitation has already been accepted")
		return fmt.Errorf("%w: %v", asynq.SkipRetry, ErrInvitationAlreadyAccepted)
	}
	if !inv.ExpiresAt.Valid || !inv.ExpiresAt.Time.After(time.Now().UTC()) {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), "invitation has expired")
		return fmt.Errorf("%w: %v", asynq.SkipRetry, ErrInvitationExpired)
	}

	if hashInvitationToken(rawToken) != inv.TokenHash {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), "invitation token mismatch")
		return fmt.Errorf("%w: invitation token mismatch", asynq.SkipRetry)
	}

	if s.emailProvider == nil {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), "email provider is not configured")
		return fmt.Errorf("%w: email provider is not configured", asynq.SkipRetry)
	}

	if err := s.invRepo.MarkInvitationDeliveryProcessing(ctx, inv.ID.String()); err != nil {
		return fmt.Errorf("mark invitation processing: %w", err)
	}

	acceptURL := fmt.Sprintf("%s/invitations/%s", s.appBaseURL, rawToken)
	htmlBody, textBody, err := email.RenderInvitationEmail(inv.OrganizationName, inv.Role, acceptURL, inv.ExpiresAt.Time)
	if err != nil {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), err.Error())
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}

	orgLabel := strings.TrimSpace(inv.OrganizationName)
	if orgLabel == "" {
		orgLabel = "a TeamFlow organization"
	}

	res, err := s.emailProvider.Send(ctx, email.Message{
		From:           s.emailFrom,
		To:             inv.Email,
		Subject:        fmt.Sprintf("You're invited to join %s on TeamFlow", orgLabel),
		HTML:           htmlBody,
		Text:           textBody,
		IdempotencyKey: "invitation:" + inv.ID.String(),
	})
	if err != nil {
		_ = s.invRepo.MarkInvitationDeliveryFailed(ctx, inv.ID.String(), err.Error())
		if email.IsPermanent(err) {
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		return fmt.Errorf("send invitation email: %w", err)
	}

	if err := s.invRepo.MarkInvitationDeliverySent(ctx, inv.ID.String(), res.ProviderMessageID); err != nil {
		return fmt.Errorf("mark invitation delivery sent: %w", err)
	}

	return nil
}

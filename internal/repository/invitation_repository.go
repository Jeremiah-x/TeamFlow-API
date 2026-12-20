package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

var (
	ErrInvitationNotFound        = errors.New("invitation not found")
	ErrInvitationAlreadyExists   = errors.New("an active invitation already exists for this email")
	ErrInvitationExpired         = errors.New("invitation has expired")
	ErrInvitationRevoked         = errors.New("invitation has been revoked")
	ErrInvitationAlreadyAccepted = errors.New("invitation has already been accepted")
	ErrInvitationEmailMismatch   = errors.New("authenticated user email does not match invitation email")
	ErrAlreadyOrganizationMember = errors.New("user is already a member of this organization")
)

type InvitationRepository struct {
	pool *pgxpool.Pool
}

func NewInvitationRepository(pool *pgxpool.Pool) *InvitationRepository {
	return &InvitationRepository{
		pool: pool,
	}
}

func scanInvitation(row pgx.Row) (*OrganizationInvitation, error) {
	var inv OrganizationInvitation
	err := row.Scan(
		&inv.ID,
		&inv.OrganizationID,
		&inv.OrganizationName,
		&inv.Email,
		&inv.Role,
		&inv.TokenHash,
		&inv.InvitedBy,
		&inv.ExpiresAt,
		&inv.AcceptedAt,
		&inv.RevokedAt,
		&inv.DeliveryStatus,
		&inv.ProviderMessageID,
		&inv.DeliveryError,
		&inv.DeliveryAttemptedAt,
		&inv.DeliveredAt,
		&inv.CreatedAt,
		&inv.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

const invitationSelectColumns = `
	i.id,
	i.organization_id,
	o.organization_name,
	i.email,
	i.role,
	i.token_hash,
	i.invited_by,
	i.expires_at,
	i.accepted_at,
	i.revoked_at,
	i.delivery_status,
	i.provider_message_id,
	i.delivery_error,
	i.delivery_attempted_at,
	i.delivered_at,
	i.created_at,
	i.updated_at
`

// CreateInvitation creates a new invitation for an email not yet in the organization.
func (r *InvitationRepository) CreateInvitation(
	ctx context.Context,
	inv OrganizationInvitation,
) (*OrganizationInvitation, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin create invitation tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var alreadyMember bool
	const checkMemberQuery = `
		SELECT EXISTS (
			SELECT 1
			FROM organization_members m
			INNER JOIN users u ON u.id = m.user_id
			WHERE m.organization_id = $1
			  AND LOWER(u.email) = LOWER($2)
		)
	`
	if err := tx.QueryRow(ctx, checkMemberQuery, inv.OrganizationID, inv.Email).Scan(&alreadyMember); err != nil {
		return nil, fmt.Errorf("check existing organization member: %w", err)
	}
	if alreadyMember {
		return nil, ErrAlreadyOrganizationMember
	}

	// Expire-revoke stale pending invitations for this email so re-inviting after expiry works.
	const revokeExpiredQuery = `
		UPDATE organization_invitations
		SET revoked_at = NOW(),
			updated_at = NOW()
		WHERE organization_id = $1
		  AND LOWER(email) = LOWER($2)
		  AND accepted_at IS NULL
		  AND revoked_at IS NULL
		  AND expires_at <= NOW()
	`
	if _, err := tx.Exec(ctx, revokeExpiredQuery, inv.OrganizationID, inv.Email); err != nil {
		return nil, fmt.Errorf("clean up expired invitations: %w", err)
	}

	const insertQuery = `
		WITH inserted AS (
			INSERT INTO organization_invitations (
				organization_id,
				email,
				role,
				token_hash,
				invited_by,
				expires_at
			)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING
				id, organization_id, email, role, token_hash, invited_by,
				expires_at, accepted_at, revoked_at, delivery_status,
				provider_message_id, delivery_error, delivery_attempted_at,
				delivered_at, created_at, updated_at
		)
		SELECT
			i.id, i.organization_id, o.organization_name, i.email, i.role, i.token_hash, i.invited_by,
			i.expires_at, i.accepted_at, i.revoked_at, i.delivery_status,
			i.provider_message_id, i.delivery_error, i.delivery_attempted_at,
			i.delivered_at, i.created_at, i.updated_at
		FROM inserted i
		INNER JOIN organizations o ON o.id = i.organization_id
	`

	created, err := scanInvitation(tx.QueryRow(
		ctx,
		insertQuery,
		inv.OrganizationID,
		inv.Email,
		inv.Role,
		inv.TokenHash,
		inv.InvitedBy,
		inv.ExpiresAt,
	))
	if err != nil {
		if database.IsUniqueViolation(err) {
			return nil, ErrInvitationAlreadyExists
		}
		return nil, fmt.Errorf("insert organization invitation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit create invitation tx: %w", err)
	}

	return created, nil
}

// ListInvitations returns all invitations for an organization ordered newest first.
func (r *InvitationRepository) ListInvitations(ctx context.Context, organizationID string) ([]OrganizationInvitation, error) {
	query := `
		SELECT ` + invitationSelectColumns + `
		FROM organization_invitations i
		INNER JOIN organizations o ON o.id = i.organization_id
		WHERE i.organization_id = $1
		ORDER BY i.created_at DESC, i.id DESC
	`

	rows, err := database.Conn(ctx, r.pool).Query(ctx, query, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list organization invitations: %w", err)
	}
	defer rows.Close()

	invitations := make([]OrganizationInvitation, 0)
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan organization invitation: %w", err)
		}
		invitations = append(invitations, *inv)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organization invitations: %w", err)
	}

	return invitations, nil
}

// RevokeInvitation marks a pending invitation as revoked within the specified organization.
func (r *InvitationRepository) RevokeInvitation(ctx context.Context, organizationID, invitationID string) error {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin revoke invitation tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	selectQuery := `
		SELECT ` + invitationSelectColumns + `
		FROM organization_invitations i
		INNER JOIN organizations o ON o.id = i.organization_id
		WHERE i.organization_id = $1
		  AND i.id = $2
		FOR UPDATE OF i
	`
	inv, err := scanInvitation(tx.QueryRow(ctx, selectQuery, organizationID, invitationID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvitationNotFound
		}
		return fmt.Errorf("get invitation for revoke: %w", err)
	}

	if inv.AcceptedAt.Valid {
		return ErrInvitationAlreadyAccepted
	}
	if inv.RevokedAt.Valid {
		return ErrInvitationRevoked
	}

	if _, err := tx.Exec(
		ctx,
		`UPDATE organization_invitations SET revoked_at = NOW(), updated_at = NOW() WHERE organization_id = $1 AND id = $2`,
		organizationID,
		invitationID,
	); err != nil {
		return fmt.Errorf("revoke invitation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit revoke invitation tx: %w", err)
	}

	return nil
}

// AcceptInvitation validates the token hash, matches the user's email, creates membership, and marks accepted in one transaction.
func (r *InvitationRepository) AcceptInvitation(
	ctx context.Context,
	tokenHash, userID, userEmail string,
) (*OrganizationMember, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin accept invitation tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	selectQuery := `
		SELECT ` + invitationSelectColumns + `
		FROM organization_invitations i
		INNER JOIN organizations o ON o.id = i.organization_id
		WHERE i.token_hash = $1
		FOR UPDATE OF i
	`
	inv, err := scanInvitation(tx.QueryRow(ctx, selectQuery, tokenHash))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvitationNotFound
		}
		return nil, fmt.Errorf("get invitation by token hash: %w", err)
	}

	if inv.RevokedAt.Valid {
		return nil, ErrInvitationRevoked
	}
	if inv.AcceptedAt.Valid {
		return nil, ErrInvitationAlreadyAccepted
	}
	if !inv.ExpiresAt.Valid || !inv.ExpiresAt.Time.After(time.Now()) {
		return nil, ErrInvitationExpired
	}
	if !strings.EqualFold(strings.TrimSpace(userEmail), strings.TrimSpace(inv.Email)) {
		return nil, ErrInvitationEmailMismatch
	}

	const insertMemberQuery = `
		INSERT INTO organization_members (organization_id, user_id, role)
		VALUES ($1, $2, $3)
	`
	if _, err := tx.Exec(ctx, insertMemberQuery, inv.OrganizationID, userID, inv.Role); err != nil {
		if database.IsUniqueViolation(err) {
			return nil, ErrAlreadyOrganizationMember
		}
		return nil, fmt.Errorf("insert organization member from invitation: %w", err)
	}

	if _, err := tx.Exec(
		ctx,
		`UPDATE organization_invitations SET accepted_at = NOW(), updated_at = NOW() WHERE id = $1`,
		inv.ID,
	); err != nil {
		return nil, fmt.Errorf("mark invitation accepted: %w", err)
	}

	const fetchMemberQuery = `
		SELECT m.organization_id, m.user_id, u.email, u.full_name, m.role, m.joined_at
		FROM organization_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		  AND m.user_id = $2
	`
	var member OrganizationMember
	if err := tx.QueryRow(ctx, fetchMemberQuery, inv.OrganizationID, userID).Scan(
		&member.OrganizationID,
		&member.UserID,
		&member.Email,
		&member.FullName,
		&member.Role,
		&member.JoinedAt,
	); err != nil {
		return nil, fmt.Errorf("fetch created organization member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit accept invitation tx: %w", err)
	}

	return &member, nil
}

// GetInvitationByID returns an invitation with organization details by its UUID.
func (r *InvitationRepository) GetInvitationByID(ctx context.Context, invitationID string) (*OrganizationInvitation, error) {
	query := `
		SELECT ` + invitationSelectColumns + `
		FROM organization_invitations i
		INNER JOIN organizations o ON o.id = i.organization_id
		WHERE i.id = $1
	`
	inv, err := scanInvitation(database.Conn(ctx, r.pool).QueryRow(ctx, query, invitationID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvitationNotFound
		}
		return nil, fmt.Errorf("get invitation by id: %w", err)
	}
	return inv, nil
}

// GetInvitationByTokenHash looks up an invitation with organization details by its SHA-256 token hash.
func (r *InvitationRepository) GetInvitationByTokenHash(ctx context.Context, tokenHash string) (*OrganizationInvitation, error) {
	query := `
		SELECT ` + invitationSelectColumns + `
		FROM organization_invitations i
		INNER JOIN organizations o ON o.id = i.organization_id
		WHERE i.token_hash = $1
	`
	inv, err := scanInvitation(database.Conn(ctx, r.pool).QueryRow(ctx, query, tokenHash))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvitationNotFound
		}
		return nil, fmt.Errorf("get invitation by token hash: %w", err)
	}
	return inv, nil
}

// MarkInvitationDeliveryProcessing transitions an unsent invitation's delivery status to processing.
func (r *InvitationRepository) MarkInvitationDeliveryProcessing(ctx context.Context, invitationID string) error {
	const query = `
		UPDATE organization_invitations
		SET delivery_status = 'processing',
			delivery_attempted_at = NOW(),
			updated_at = NOW()
		WHERE id = $1
		  AND delivery_status <> 'sent'
	`
	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, invitationID)
	if err != nil {
		return fmt.Errorf("mark invitation delivery processing: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Check whether the invitation does not exist vs already sent.
		var exists bool
		if err := database.Conn(ctx, r.pool).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM organization_invitations WHERE id = $1)`, invitationID).Scan(&exists); err != nil {
			return fmt.Errorf("verify invitation existence: %w", err)
		}
		if !exists {
			return ErrInvitationNotFound
		}
	}
	return nil
}

// MarkInvitationDeliverySent records successful email dispatch and the provider's message ID.
func (r *InvitationRepository) MarkInvitationDeliverySent(ctx context.Context, invitationID, providerMessageID string) error {
	const query = `
		UPDATE organization_invitations
		SET delivery_status = 'sent',
			provider_message_id = NULLIF($2, ''),
			delivery_error = NULL,
			delivered_at = NOW(),
			updated_at = NOW()
		WHERE id = $1
	`
	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, invitationID, providerMessageID)
	if err != nil {
		return fmt.Errorf("mark invitation delivery sent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvitationNotFound
	}
	return nil
}

// MarkInvitationDeliveryFailed records an email delivery failure reason on the invitation.
func (r *InvitationRepository) MarkInvitationDeliveryFailed(ctx context.Context, invitationID, errMsg string) error {
	const query = `
		UPDATE organization_invitations
		SET delivery_status = 'failed',
			delivery_error = $2,
			updated_at = NOW()
		WHERE id = $1
		  AND delivery_status <> 'sent'
	`
	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, invitationID, errMsg)
	if err != nil {
		return fmt.Errorf("mark invitation delivery failed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := database.Conn(ctx, r.pool).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM organization_invitations WHERE id = $1)`, invitationID).Scan(&exists); err != nil {
			return fmt.Errorf("verify invitation existence: %w", err)
		}
		if !exists {
			return ErrInvitationNotFound
		}
	}
	return nil
}

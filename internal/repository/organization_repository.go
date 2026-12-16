package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type OrganizationRepository struct {
	pool *pgxpool.Pool
}

func NewOrganizationRepository(pool *pgxpool.Pool) *OrganizationRepository {
	return &OrganizationRepository{
		pool: pool,
	}
}

var (
	ErrInsufficientPermissions  = errors.New("user does not have the required permission")
	ErrMembershipNotFound       = errors.New("user membership not found")
	ErrNoOrganizationIDProvided = errors.New("Organization ID is required")
)

func (r *OrganizationRepository) GetMemberRole(ctx context.Context, userID, organizationID string) (string, error) {
	query := `
	SELECT role FROM organization_members WHERE user_id = $1 AND organization_id = $2
	`

	var role string

	err := r.pool.QueryRow(ctx, query, userID, organizationID).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrMembershipNotFound
		}

		return "", fmt.Errorf("error getting member role: %w", err)
	}

	return role, nil
}

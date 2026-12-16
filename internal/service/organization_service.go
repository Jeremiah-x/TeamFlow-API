package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

var (
	ErrInsufficientPermissions  = errors.New("user does not have the required permission")
	ErrMembershipNotFound       = errors.New("user membership not found")
	ErrNoOrganizationIDProvided = errors.New("Organization ID is required")
)

var permissionsMap = map[string][]string{
	"admin":  {"create", "read", "update", "delete"},
	"member": {"create", "read", "update"},
	"viewer": {"read"},
}

type OrganizationRepository interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type OrganizationService struct {
	repo OrganizationRepository
}

func NewOrganizationService(repo OrganizationRepository) *OrganizationService {
	return &OrganizationService{
		repo: repo,
	}
}

func (s *OrganizationService) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	role, err := s.repo.GetMemberRole(ctx, userID, organizationID)
	if err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return ErrMembershipNotFound
		}
		return fmt.Errorf("failed to get member role: %w", err)
	}
	if role == "" {
		return ErrInsufficientPermissions
	}

	if _, ok := permissionsMap[role]; !ok {
		return ErrInsufficientPermissions
	}

	hasPermission := slices.Contains(permissionsMap[role], action)

	if !hasPermission {
		return ErrInsufficientPermissions
	}

	return nil
}

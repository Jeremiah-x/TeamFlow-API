package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

var (
	ErrInsufficientPermissions  = errors.New("user does not have the required permission")
	ErrMembershipNotFound       = errors.New("user membership not found")
	ErrNoOrganizationIDProvided = errors.New("Organization ID is required")
	ErrInvalidOrganizationName  = errors.New("invalid organization name")
	ErrInvalidOrganizationSlug  = errors.New("invalid organization slug")
	ErrOrganizationSlugExists   = errors.New("organization slug already exists")
	ErrOrganizationNotFound     = errors.New("organization not found")
	ErrInvalidRole              = errors.New("invalid organization role")
	ErrLastAdmin                = errors.New("cannot remove or demote the last organization administrator")
	ErrInvalidUserID            = errors.New("invalid user ID")
)

var orgSlugRegex = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

var permissionsMap = map[string][]string{
	"admin":  {"create", "read", "update", "delete"},
	"member": {"create", "read", "update"},
	"viewer": {"read"},
}

type OrganizationRepository interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
	CreateOrganizationWithAdmin(ctx context.Context, org repository.Organization, creatorUserID string) (*repository.Organization, error)
	ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error)
	GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error)
	UpdateOrganization(ctx context.Context, organizationID, name string, slugSet bool, slug string) (*repository.Organization, error)
	DeleteOrganization(ctx context.Context, organizationID string) error
	ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error)
	GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error)
	UpdateMemberRole(ctx context.Context, organizationID, userID, role string) (*repository.OrganizationMember, error)
	RemoveMember(ctx context.Context, organizationID, userID string) error
	GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error)
}

const (
	defaultOrgCacheTTL  = 5 * time.Minute
	defaultRoleCacheTTL = 1 * time.Minute
)

type OrganizationService struct {
	repo             OrganizationRepository
	txRunner         TxRunner
	activityRecorder ActivityRecorder
	cache            cache.Cache
	orgCacheTTL      time.Duration
	roleCacheTTL     time.Duration
}

func NewOrganizationService(repo OrganizationRepository) *OrganizationService {
	return &OrganizationService{
		repo:         repo,
		orgCacheTTL:  defaultOrgCacheTTL,
		roleCacheTTL: defaultRoleCacheTTL,
	}
}

func (s *OrganizationService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *OrganizationService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

// WithCache configures cache-aside reads and post-commit invalidation on the organization service.
func (s *OrganizationService) WithCache(c cache.Cache, orgTTL, roleTTL time.Duration) *OrganizationService {
	s.cache = c
	if orgTTL > 0 {
		s.orgCacheTTL = orgTTL
	}
	if roleTTL > 0 {
		s.roleCacheTTL = roleTTL
	}
	return s
}

func (s *OrganizationService) invalidateCache(ctx context.Context, keys ...string) {
	if s.cache == nil || len(keys) == 0 {
		return
	}
	if err := s.cache.Delete(ctx, keys...); err != nil {
		log.Printf("organization cache invalidation failed (keys=%v): %v", keys, err)
	}
}

func (s *OrganizationService) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	role, err := s.getMemberRoleCached(ctx, userID, organizationID)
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

func isValidOrganizationSlug(slug string) bool {
	return len(slug) > 0 && len(slug) <= 255 && orgSlugRegex.MatchString(slug)
}

func isValidRole(role string) bool {
	_, ok := permissionsMap[role]
	return ok
}

func (s *OrganizationService) CreateOrganization(
	ctx context.Context,
	creatorUserID, name, slug string,
) (*repository.Organization, error) {
	userUUID, err := parseUUIDString(creatorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 {
		return nil, ErrInvalidOrganizationName
	}

	slug = strings.TrimSpace(slug)
	if !isValidOrganizationSlug(slug) {
		return nil, ErrInvalidOrganizationSlug
	}

	var org *repository.Organization
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		org, err = s.repo.CreateOrganizationWithAdmin(txCtx, repository.Organization{
			Name: name,
			Slug: slug,
		}, userUUID.String())
		if err != nil {
			if database.IsUniqueViolation(err) {
				return ErrOrganizationSlugExists
			}
			return fmt.Errorf("create organization: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, org.ID, userUUID.String(), "organization", org.ID, "organization.created", map[string]any{
			"name": org.Name,
			"slug": org.Slug,
		})
	})
	if err != nil {
		return nil, err
	}

	return org, nil
}

func (s *OrganizationService) ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error) {
	userUUID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	orgs, err := s.repo.ListUserOrganizations(ctx, userUUID.String())
	if err != nil {
		return nil, fmt.Errorf("list user organizations: %w", err)
	}

	return orgs, nil
}

func (s *OrganizationService) getMemberRoleCached(ctx context.Context, userID, organizationID string) (string, error) {
	if s.cache != nil && userID != "" && organizationID != "" {
		key := cache.MemberRoleKey(organizationID, userID)
		var role string
		if err := s.cache.Get(ctx, key, &role); err == nil && role != "" {
			return role, nil
		} else if err != nil && !errors.Is(err, cache.ErrCacheMiss) {
			log.Printf("member role cache get failed (key=%s): %v", key, err)
		}
	}

	role, err := s.repo.GetMemberRole(ctx, userID, organizationID)
	if err != nil {
		return "", err
	}

	if s.cache != nil && role != "" && userID != "" && organizationID != "" {
		key := cache.MemberRoleKey(organizationID, userID)
		if err := s.cache.Set(ctx, key, role, s.roleCacheTTL); err != nil {
			log.Printf("member role cache set failed (key=%s): %v", key, err)
		}
	}

	return role, nil
}

func (s *OrganizationService) GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	key := cache.OrgDetailsKey(orgUUID.String())
	if s.cache != nil {
		var cached repository.Organization
		if err := s.cache.Get(ctx, key, &cached); err == nil {
			return &cached, nil
		} else if !errors.Is(err, cache.ErrCacheMiss) {
			log.Printf("organization cache get failed (key=%s): %v", key, err)
		}
	}

	org, err := s.repo.GetOrganizationByID(ctx, orgUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrOrganizationNotFound) {
			return nil, ErrOrganizationNotFound
		}
		return nil, fmt.Errorf("get organization: %w", err)
	}

	if s.cache != nil && org != nil {
		if err := s.cache.Set(ctx, key, *org, s.orgCacheTTL); err != nil {
			log.Printf("organization cache set failed (key=%s): %v", key, err)
		}
	}

	return org, nil
}

func (s *OrganizationService) UpdateOrganization(
	ctx context.Context,
	organizationID, name string,
	slug Optional[string],
) (*repository.Organization, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 {
		return nil, ErrInvalidOrganizationName
	}

	var slugSet bool
	var slugVal string
	if slug.Set {
		if !slug.Valid {
			return nil, ErrInvalidOrganizationSlug
		}
		slugVal = strings.TrimSpace(slug.Value)
		if !isValidOrganizationSlug(slugVal) {
			return nil, ErrInvalidOrganizationSlug
		}
		slugSet = true
	}

	var org *repository.Organization
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		org, err = s.repo.UpdateOrganization(txCtx, orgUUID.String(), name, slugSet, slugVal)
		if err != nil {
			if errors.Is(err, repository.ErrOrganizationNotFound) {
				return ErrOrganizationNotFound
			}
			if database.IsUniqueViolation(err) {
				return ErrOrganizationSlugExists
			}
			return fmt.Errorf("update organization: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, org.ID, "", "organization", org.ID, "organization.updated", map[string]any{
			"name": org.Name,
			"slug": org.Slug,
		})
	})
	if err != nil {
		return nil, err
	}

	s.invalidateCache(ctx, cache.OrgDetailsKey(orgUUID.String()))
	return org, nil
}

func (s *OrganizationService) DeleteOrganization(ctx context.Context, organizationID string) error {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return err
	}

	if err := s.repo.DeleteOrganization(ctx, orgUUID.String()); err != nil {
		if errors.Is(err, repository.ErrOrganizationNotFound) {
			return ErrOrganizationNotFound
		}
		return fmt.Errorf("delete organization: %w", err)
	}

	s.invalidateCache(ctx, cache.OrgDetailsKey(orgUUID.String()))
	return nil
}

func (s *OrganizationService) ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	members, err := s.repo.ListMembers(ctx, orgUUID.String())
	if err != nil {
		return nil, fmt.Errorf("list organization members: %w", err)
	}

	return members, nil
}

func (s *OrganizationService) GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	userUUID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	member, err := s.repo.GetMember(ctx, orgUUID.String(), userUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return nil, ErrMembershipNotFound
		}
		return nil, fmt.Errorf("get organization member: %w", err)
	}

	return member, nil
}

func (s *OrganizationService) UpdateMemberRole(
	ctx context.Context,
	actorUserID, organizationID, targetUserID, role string,
) (*repository.OrganizationMember, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	targetUUID, err := parseUUIDString(targetUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	role = strings.TrimSpace(role)
	if !isValidRole(role) {
		return nil, ErrInvalidRole
	}

	// Only organization admins can change or grant member roles (prevents privilege escalation).
	actorRole, err := s.repo.GetMemberRole(ctx, actorUUID.String(), orgUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return nil, ErrMembershipNotFound
		}
		return nil, fmt.Errorf("verify actor role: %w", err)
	}
	if actorRole != "admin" {
		return nil, ErrInsufficientPermissions
	}

	var updated *repository.OrganizationMember
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		updated, err = s.repo.UpdateMemberRole(txCtx, orgUUID.String(), targetUUID.String(), role)
		if err != nil {
			switch {
			case errors.Is(err, repository.ErrOrganizationNotFound):
				return ErrOrganizationNotFound
			case errors.Is(err, repository.ErrMembershipNotFound):
				return ErrMembershipNotFound
			case errors.Is(err, repository.ErrLastAdmin):
				return ErrLastAdmin
			default:
				return fmt.Errorf("update member role: %w", err)
			}
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "member", targetUUID, "member.role_updated", map[string]any{
			"user_id": targetUUID.String(),
			"role":    role,
		})
	})
	if err != nil {
		return nil, err
	}

	s.invalidateCache(ctx, cache.MemberRoleKey(orgUUID.String(), targetUUID.String()))
	return updated, nil
}

func (s *OrganizationService) removeMemberWithAction(ctx context.Context, organizationID, actorUserID, targetUserID, action string) error {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return err
	}

	targetUUID, err := parseUUIDString(targetUserID, ErrInvalidUserID)
	if err != nil {
		return err
	}

	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if err := s.repo.RemoveMember(txCtx, orgUUID.String(), targetUUID.String()); err != nil {
			switch {
			case errors.Is(err, repository.ErrOrganizationNotFound):
				return ErrOrganizationNotFound
			case errors.Is(err, repository.ErrMembershipNotFound):
				return ErrMembershipNotFound
			case errors.Is(err, repository.ErrLastAdmin):
				return ErrLastAdmin
			default:
				return fmt.Errorf("remove member: %w", err)
			}
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUserID, "member", targetUUID, action, map[string]any{
			"user_id": targetUUID.String(),
		})
	})
	if err != nil {
		return err
	}

	s.invalidateCache(ctx, cache.MemberRoleKey(orgUUID.String(), targetUUID.String()))
	return nil
}

func (s *OrganizationService) RemoveMember(ctx context.Context, organizationID, targetUserID string) error {
	return s.removeMemberWithAction(ctx, organizationID, "", targetUserID, "member.removed")
}

func (s *OrganizationService) LeaveOrganization(ctx context.Context, actorUserID, organizationID string) error {
	return s.removeMemberWithAction(ctx, organizationID, actorUserID, actorUserID, "member.left")
}

// GetDashboardMetrics returns aggregated project, task, and team metrics for an organization.
func (s *OrganizationService) GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	metrics, err := s.repo.GetDashboardMetrics(ctx, orgUUID.String())
	if err != nil {
		return nil, fmt.Errorf("get organization dashboard metrics: %w", err)
	}

	return metrics, nil
}

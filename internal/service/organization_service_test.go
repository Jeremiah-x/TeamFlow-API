package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeOrganizationRepository struct {
	Err                error
	GetMemberRoleCount int
	Role               string

	Org           *repository.Organization
	Orgs          []repository.Organization
	Member        *repository.OrganizationMember
	Members       []repository.OrganizationMember
	Metrics       *repository.OrganizationDashboardMetrics
	UpdateRoleErr error
	RemoveErr     error
	MetricsErr    error

	CreatedOrg       repository.Organization
	ReceivedCreator  string
	ReceivedOrgID    string
	ReceivedUserID   string
	ReceivedRole     string
	ReceivedName     string
	ReceivedSlugSet  bool
	ReceivedSlug     string
	CreateCalls      int
	ListOrgsCalls    int
	GetOrgCalls      int
	UpdateOrgCalls   int
	DeleteOrgCalls   int
	ListMembersCalls int
	GetMemberCalls   int
	UpdateRoleCalls  int
	RemoveCalls      int
	MetricsCalls     int
}

func (r *FakeOrganizationRepository) GetMemberRole(ctx context.Context, userID, organizationID string) (string, error) {
	r.GetMemberRoleCount++
	if r.Err != nil {
		return "", r.Err
	}

	if userID == "" || organizationID == "" {
		return "", fmt.Errorf("provide user_id and organization_id")
	}

	if r.Role == "" {
		return "", repository.ErrMembershipNotFound
	}

	return r.Role, nil
}

func (r *FakeOrganizationRepository) CreateOrganizationWithAdmin(ctx context.Context, org repository.Organization, creatorUserID string) (*repository.Organization, error) {
	r.CreateCalls++
	r.CreatedOrg = org
	r.ReceivedCreator = creatorUserID
	if r.Err != nil {
		return nil, r.Err
	}
	if r.Org != nil {
		return r.Org, nil
	}
	return &org, nil
}

func (r *FakeOrganizationRepository) ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error) {
	r.ListOrgsCalls++
	r.ReceivedUserID = userID
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Orgs, nil
}

func (r *FakeOrganizationRepository) GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error) {
	r.GetOrgCalls++
	r.ReceivedOrgID = organizationID
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Org, nil
}

func (r *FakeOrganizationRepository) UpdateOrganization(ctx context.Context, organizationID, name string, slugSet bool, slug string) (*repository.Organization, error) {
	r.UpdateOrgCalls++
	r.ReceivedOrgID = organizationID
	r.ReceivedName = name
	r.ReceivedSlugSet = slugSet
	r.ReceivedSlug = slug
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Org, nil
}

func (r *FakeOrganizationRepository) DeleteOrganization(ctx context.Context, organizationID string) error {
	r.DeleteOrgCalls++
	r.ReceivedOrgID = organizationID
	return r.Err
}

func (r *FakeOrganizationRepository) ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error) {
	r.ListMembersCalls++
	r.ReceivedOrgID = organizationID
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Members, nil
}

func (r *FakeOrganizationRepository) GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error) {
	r.GetMemberCalls++
	r.ReceivedOrgID = organizationID
	r.ReceivedUserID = userID
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Member, nil
}

func (r *FakeOrganizationRepository) UpdateMemberRole(ctx context.Context, organizationID, userID, role string) (*repository.OrganizationMember, error) {
	r.UpdateRoleCalls++
	r.ReceivedOrgID = organizationID
	r.ReceivedUserID = userID
	r.ReceivedRole = role
	if r.UpdateRoleErr != nil {
		return nil, r.UpdateRoleErr
	}
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Member, nil
}

func (r *FakeOrganizationRepository) RemoveMember(ctx context.Context, organizationID, userID string) error {
	r.RemoveCalls++
	r.ReceivedOrgID = organizationID
	r.ReceivedUserID = userID
	if r.RemoveErr != nil {
		return r.RemoveErr
	}
	return r.Err
}

func (r *FakeOrganizationRepository) GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error) {
	r.MetricsCalls++
	r.ReceivedOrgID = organizationID
	if r.MetricsErr != nil {
		return nil, r.MetricsErr
	}
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Metrics, nil
}

func TestAuthorizeAction_AdminRole(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "admin"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "create")

	if err != nil {
		t.Fatalf("expected err == nil for role = admin, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf(
			"expected GetMemberRole to be called once, got %d",
			fkRepo.GetMemberRoleCount,
		)
	}
}

func TestAuthorizeAction_MemberRole(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "member"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "read")

	if err != nil {
		t.Fatalf("expected err == nil for role = member, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf(
			"expected GetMemberRole to be called once, got %d",
			fkRepo.GetMemberRoleCount,
		)
	}
}

func TestAuthorizeAction_NoMembership(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Err = service.ErrMembershipNotFound

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "")

	if !errors.Is(err, service.ErrMembershipNotFound) {
		t.Fatalf(
			"expected ErrMembershipNotFound, got %v",
			err,
		)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf(
			"expected GetMemberRole to be called once, got %d",
			fkRepo.GetMemberRoleCount,
		)
	}
}

func TestAuthorizeAction_DBError(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository

	fkRepo.Err = errors.New("database connection failed")

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "")

	if err == nil {
		t.Fatalf("expected error database connection failed")
	}

	if !errors.Is(err, fkRepo.Err) {
		t.Fatalf("expected err: %v, got %v", fkRepo.Err, err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf(
			"expected GetMemberRole to be called once, got %d",
			fkRepo.GetMemberRoleCount,
		)
	}

}

func TestAuthorizeAction_EmptyRole(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository

	fkRepo.Role = ""

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "")

	if err == nil {
		t.Fatalf("expected error for role = \"\"")
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf(
			"expected GetMemberRole to be called once, got %d",
			fkRepo.GetMemberRoleCount,
		)
	}
}

func TestAuthorizeAction_AdminDelete(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "admin"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "delete")

	if err != nil {
		t.Fatalf("error performing admin delete action %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_MemberUpdate(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "member"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "update")

	if err != nil {
		t.Fatalf("error performing member update action %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_MemberDelete(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "member"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "delete")

	if err == nil {
		t.Fatalf("expected an error for member role requesting a delete operation")
	}

	if !errors.Is(err, service.ErrInsufficientPermissions) {
		t.Fatalf("expected ErrInsufficientPermissions, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_ViewerRead(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "viewer"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "read")

	if err != nil {
		t.Fatalf("error performing viewer read action %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_ViewerCreate(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "viewer"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "create")

	if err == nil {
		t.Fatalf("expected an error for viewer role requesting a create operation")
	}

	if !errors.Is(err, service.ErrInsufficientPermissions) {
		t.Fatalf("expected ErrInsufficientPermissions, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_UnknownRole(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "unknown"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "read")

	if err == nil {
		t.Fatalf("expected an error for unknown role requesting an operation")
	}

	if !errors.Is(err, service.ErrInsufficientPermissions) {
		t.Fatalf("expected ErrInsufficientPermissions, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestAuthorizeAction_AdminUnknownAction(t *testing.T) {
	ctx := context.Background()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"

	var fkRepo FakeOrganizationRepository
	fkRepo.Role = "admin"

	orgService := service.NewOrganizationService(&fkRepo)

	err := orgService.AuthorizeAction(ctx, userID, orgID, "unknown")

	if err == nil {
		t.Fatalf("expected an error for admin role requesting an unknown action operation")
	}

	if !errors.Is(err, service.ErrInsufficientPermissions) {
		t.Fatalf("expected ErrInsufficientPermissions, got %v", err)
	}

	if fkRepo.GetMemberRoleCount != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetMemberRoleCount)
	}
}

func TestOrganizationService_CRUDAndMemberships(t *testing.T) {
	ctx := context.Background()
	const (
		actorID  = "11111111-1111-1111-1111-111111111111"
		targetID = "22222222-2222-2222-2222-222222222222"
		orgID    = "33333333-3333-3333-3333-333333333333"
	)

	t.Run("CreateOrganization validates inputs and maps duplicate slug", func(t *testing.T) {
		repo := &FakeOrganizationRepository{}
		srv := service.NewOrganizationService(repo)

		org, err := srv.CreateOrganization(ctx, actorID, "  Acme Tech  ", "acme-tech")
		if err != nil {
			t.Fatalf("CreateOrganization failed: %v", err)
		}
		if org.Name != "Acme Tech" || org.Slug != "acme-tech" || repo.CreateCalls != 1 {
			t.Errorf("unexpected create result: %+v", org)
		}

		if _, err := srv.CreateOrganization(ctx, actorID, "", "acme-tech"); !errors.Is(err, service.ErrInvalidOrganizationName) {
			t.Errorf("expected ErrInvalidOrganizationName, got %v", err)
		}
		if _, err := srv.CreateOrganization(ctx, actorID, "Acme", "Invalid Slug!"); !errors.Is(err, service.ErrInvalidOrganizationSlug) {
			t.Errorf("expected ErrInvalidOrganizationSlug, got %v", err)
		}

		repo.Err = &pgconn.PgError{Code: "23505"}
		if _, err := srv.CreateOrganization(ctx, actorID, "Acme", "acme-tech"); !errors.Is(err, service.ErrOrganizationSlugExists) {
			t.Errorf("expected ErrOrganizationSlugExists, got %v", err)
		}
	})

	t.Run("UpdateOrganization and DeleteOrganization", func(t *testing.T) {
		repo := &FakeOrganizationRepository{Org: &repository.Organization{Name: "Updated"}}
		srv := service.NewOrganizationService(repo)

		updated, err := srv.UpdateOrganization(ctx, orgID, "Updated", service.Optional[string]{})
		if err != nil || updated.Name != "Updated" {
			t.Fatalf("UpdateOrganization failed: %v", err)
		}

		repo.Err = repository.ErrOrganizationNotFound
		if _, err := srv.GetOrganizationByID(ctx, orgID); !errors.Is(err, service.ErrOrganizationNotFound) {
			t.Errorf("expected ErrOrganizationNotFound, got %v", err)
		}
		if err := srv.DeleteOrganization(ctx, orgID); !errors.Is(err, service.ErrOrganizationNotFound) {
			t.Errorf("expected ErrOrganizationNotFound on delete, got %v", err)
		}
	})

	t.Run("UpdateMemberRole enforces admin permission, valid role, and last-admin protection", func(t *testing.T) {
		// Non-admin cannot update roles (prevents privilege escalation).
		repo := &FakeOrganizationRepository{Role: "member"}
		srv := service.NewOrganizationService(repo)

		if _, err := srv.UpdateMemberRole(ctx, actorID, orgID, targetID, "admin"); !errors.Is(err, service.ErrInsufficientPermissions) {
			t.Fatalf("expected ErrInsufficientPermissions for member actor, got %v", err)
		}
		if repo.UpdateRoleCalls != 0 {
			t.Fatalf("expected UpdateMemberRole repo not to be called by non-admin")
		}

		// Invalid role rejected.
		repo.Role = "admin"
		if _, err := srv.UpdateMemberRole(ctx, actorID, orgID, targetID, "superadmin"); !errors.Is(err, service.ErrInvalidRole) {
			t.Fatalf("expected ErrInvalidRole, got %v", err)
		}

		// Last admin error translated.
		repo.UpdateRoleErr = repository.ErrLastAdmin
		if _, err := srv.UpdateMemberRole(ctx, actorID, orgID, actorID, "member"); !errors.Is(err, service.ErrLastAdmin) {
			t.Fatalf("expected ErrLastAdmin, got %v", err)
		}

		// Success.
		repo.UpdateRoleErr = nil
		repo.Member = &repository.OrganizationMember{Role: "admin"}
		m, err := srv.UpdateMemberRole(ctx, actorID, orgID, targetID, "admin")
		if err != nil || m.Role != "admin" {
			t.Fatalf("expected success, got %v %+v", err, m)
		}
	})

	t.Run("RemoveMember and LeaveOrganization translate ErrLastAdmin", func(t *testing.T) {
		repo := &FakeOrganizationRepository{RemoveErr: repository.ErrLastAdmin}
		srv := service.NewOrganizationService(repo)

		if err := srv.LeaveOrganization(ctx, actorID, orgID); !errors.Is(err, service.ErrLastAdmin) {
			t.Fatalf("expected ErrLastAdmin, got %v", err)
		}
		if repo.ReceivedUserID != actorID || repo.ReceivedOrgID != orgID {
			t.Errorf("unexpected IDs forwarded: user=%s org=%s", repo.ReceivedUserID, repo.ReceivedOrgID)
		}
	})

	t.Run("GetDashboardMetrics validates org ID and forwards repository response", func(t *testing.T) {
		expected := &repository.OrganizationDashboardMetrics{
			Projects: repository.ProjectMetrics{Total: 3, Active: 3},
			Tasks:    repository.TaskMetrics{Total: 10, Overdue: 2, DueToday: 1},
			Team:     repository.TeamMetrics{TotalMembers: 4},
		}
		repo := &FakeOrganizationRepository{Metrics: expected}
		srv := service.NewOrganizationService(repo)

		got, err := srv.GetDashboardMetrics(ctx, "  "+orgID+"  ")
		if err != nil || got != expected || repo.MetricsCalls != 1 || repo.ReceivedOrgID != orgID {
			t.Fatalf("GetDashboardMetrics failed: err=%v got=%+v calls=%d", err, got, repo.MetricsCalls)
		}

		if _, err := srv.GetDashboardMetrics(ctx, "not-a-uuid"); !errors.Is(err, service.ErrInvalidOrganizationID) {
			t.Fatalf("expected ErrInvalidOrganizationID, got %v", err)
		}

		repo.MetricsErr = errors.New("db outage")
		if _, err := srv.GetDashboardMetrics(ctx, orgID); err == nil {
			t.Fatal("expected repository error")
		}
	})
}

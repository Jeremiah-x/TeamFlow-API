package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeOrganizationRepository struct {
	Err                error
	GetMemberRoleCount int
	Role               string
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

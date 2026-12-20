package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeOrganizationService struct {
	Org     *repository.Organization
	Orgs    []repository.Organization
	Member  *repository.OrganizationMember
	Members []repository.OrganizationMember
	Metrics *repository.OrganizationDashboardMetrics
	Err     error

	CreateCalls      int
	ListCalls        int
	GetCalls         int
	UpdateCalls      int
	DeleteCalls      int
	ListMembersCalls int
	GetMemberCalls   int
	UpdateRoleCalls  int
	RemoveCalls      int
	LeaveCalls       int
	MetricsCalls     int

	ReceivedActorID string
	ReceivedOrgID   string
	ReceivedUserID  string
	ReceivedName    string
	ReceivedSlug    string
	ReceivedRole    string
}

func (f *FakeOrganizationService) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	return f.Err
}

func (f *FakeOrganizationService) CreateOrganization(ctx context.Context, creatorUserID, name, slug string) (*repository.Organization, error) {
	f.CreateCalls++
	f.ReceivedActorID = creatorUserID
	f.ReceivedName = name
	f.ReceivedSlug = slug
	return f.Org, f.Err
}

func (f *FakeOrganizationService) ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error) {
	f.ListCalls++
	f.ReceivedActorID = userID
	return f.Orgs, f.Err
}

func (f *FakeOrganizationService) GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error) {
	f.GetCalls++
	f.ReceivedOrgID = organizationID
	return f.Org, f.Err
}

func (f *FakeOrganizationService) UpdateOrganization(ctx context.Context, organizationID, name string, slug service.Optional[string]) (*repository.Organization, error) {
	f.UpdateCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedName = name
	if slug.Valid {
		f.ReceivedSlug = slug.Value
	}
	return f.Org, f.Err
}

func (f *FakeOrganizationService) DeleteOrganization(ctx context.Context, organizationID string) error {
	f.DeleteCalls++
	f.ReceivedOrgID = organizationID
	return f.Err
}

func (f *FakeOrganizationService) ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error) {
	f.ListMembersCalls++
	f.ReceivedOrgID = organizationID
	return f.Members, f.Err
}

func (f *FakeOrganizationService) GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error) {
	f.GetMemberCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedUserID = userID
	return f.Member, f.Err
}

func (f *FakeOrganizationService) UpdateMemberRole(ctx context.Context, actorUserID, organizationID, targetUserID, role string) (*repository.OrganizationMember, error) {
	f.UpdateRoleCalls++
	f.ReceivedActorID = actorUserID
	f.ReceivedOrgID = organizationID
	f.ReceivedUserID = targetUserID
	f.ReceivedRole = role
	return f.Member, f.Err
}

func (f *FakeOrganizationService) RemoveMember(ctx context.Context, organizationID, targetUserID string) error {
	f.RemoveCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedUserID = targetUserID
	return f.Err
}

func (f *FakeOrganizationService) LeaveOrganization(ctx context.Context, actorUserID, organizationID string) error {
	f.LeaveCalls++
	f.ReceivedActorID = actorUserID
	f.ReceivedOrgID = organizationID
	return f.Err
}

func (f *FakeOrganizationService) GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error) {
	f.MetricsCalls++
	f.ReceivedOrgID = organizationID
	return f.Metrics, f.Err
}

func newOrgTestRouter(svc *FakeOrganizationService) http.Handler {
	h := handler.NewOrganizationHandler(svc)
	r := chi.NewRouter()

	r.Post("/organizations", h.CreateOrganization)
	r.Get("/organizations", h.ListOrganizations)
	r.Get("/organizations/{organization_id}", h.GetOrganizationByID)
	r.Put("/organizations/{organization_id}", h.UpdateOrganization)
	r.Delete("/organizations/{organization_id}", h.DeleteOrganization)
	r.Get("/organizations/{organization_id}/dashboard/metrics", h.GetDashboardMetrics)
	r.Get("/organizations/{organization_id}/members", h.ListMembers)
	r.Delete("/organizations/{organization_id}/members/me", h.LeaveOrganization)
	r.Get("/organizations/{organization_id}/members/{user_id}", h.GetMember)
	r.Put("/organizations/{organization_id}/members/{user_id}/role", h.UpdateMemberRole)
	r.Delete("/organizations/{organization_id}/members/{user_id}", h.RemoveMember)

	return r
}

func executeAuthedOrgRequest(router http.Handler, method, path, body, userID string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), userID))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func sampleOrg() *repository.Organization {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return &repository.Organization{
		ID:        pgtype.UUID{Bytes: [16]byte{0x11}, Valid: true},
		Name:      "Acme Technologies",
		Slug:      "acme-technologies",
		CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		UpdatedAt: pgtype.Timestamptz{Time: now, Valid: true},
	}
}

func sampleMember() *repository.OrganizationMember {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return &repository.OrganizationMember{
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x11}, Valid: true},
		UserID:         pgtype.UUID{Bytes: [16]byte{0x22}, Valid: true},
		Email:          "member@example.com",
		FullName:       "Member User",
		Role:           "admin",
		JoinedAt:       pgtype.Timestamptz{Time: now, Valid: true},
	}
}

func TestOrganizationHandler_OrganizationCRUD(t *testing.T) {
	const userID = "11111111-1111-1111-1111-111111111111"
	const orgID = "11000000-0000-0000-0000-000000000000"

	t.Run("create organization success and conflicts", func(t *testing.T) {
		svc := &FakeOrganizationService{Org: sampleOrg()}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodPost, "/organizations", `{"name":"Acme Technologies","slug":"acme-technologies"}`, userID)
		if rec.Code != http.StatusCreated || svc.CreateCalls != 1 {
			t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
		}

		// Missing user in context -> 401
		rec = executeAuthedOrgRequest(r, http.MethodPost, "/organizations", `{"name":"Acme","slug":"acme"}`, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}

		// Duplicate slug -> 409
		svc.Err = service.ErrOrganizationSlugExists
		rec = executeAuthedOrgRequest(r, http.MethodPost, "/organizations", `{"name":"Acme","slug":"acme"}`, userID)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d", rec.Code)
		}
	})

	t.Run("list, get, update, delete organizations", func(t *testing.T) {
		svc := &FakeOrganizationService{
			Org:  sampleOrg(),
			Orgs: []repository.Organization{*sampleOrg()},
		}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations", "", userID)
		if rec.Code != http.StatusOK || svc.ListCalls != 1 {
			t.Fatalf("expected 200 on list, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID, "", userID)
		if rec.Code != http.StatusOK || svc.GetCalls != 1 {
			t.Fatalf("expected 200 on get, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodPut, "/organizations/"+orgID, `{"name":"Acme Updated"}`, userID)
		if rec.Code != http.StatusOK || svc.UpdateCalls != 1 {
			t.Fatalf("expected 200 on update, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodDelete, "/organizations/"+orgID, "", userID)
		if rec.Code != http.StatusNoContent || svc.DeleteCalls != 1 {
			t.Fatalf("expected 204 on delete, got %d", rec.Code)
		}

		svc.Err = errors.New("secret db crash")
		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID, "", userID)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret db crash") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

func TestOrganizationHandler_Memberships(t *testing.T) {
	const actorID = "11111111-1111-1111-1111-111111111111"
	const targetID = "22222222-2222-2222-2222-222222222222"
	const orgID = "11000000-0000-0000-0000-000000000000"

	t.Run("list, get, update role, remove, leave", func(t *testing.T) {
		svc := &FakeOrganizationService{
			Member:  sampleMember(),
			Members: []repository.OrganizationMember{*sampleMember()},
		}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/members", "", actorID)
		if rec.Code != http.StatusOK || svc.ListMembersCalls != 1 {
			t.Fatalf("expected 200 on list members, got %d", rec.Code)
		}
		var listResp []handler.OrganizationMemberResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || len(listResp) != 1 || listResp[0].Email != "member@example.com" {
			t.Fatalf("unexpected member list response: %s (%v)", rec.Body.String(), err)
		}

		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/members/"+targetID, "", actorID)
		if rec.Code != http.StatusOK || svc.GetMemberCalls != 1 {
			t.Fatalf("expected 200 on get member, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodPut, "/organizations/"+orgID+"/members/"+targetID+"/role", `{"role":"admin"}`, actorID)
		if rec.Code != http.StatusOK || svc.UpdateRoleCalls != 1 || svc.ReceivedRole != "admin" {
			t.Fatalf("expected 200 on update role, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodDelete, "/organizations/"+orgID+"/members/"+targetID, "", actorID)
		if rec.Code != http.StatusNoContent || svc.RemoveCalls != 1 {
			t.Fatalf("expected 204 on remove member, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodDelete, "/organizations/"+orgID+"/members/me", "", actorID)
		if rec.Code != http.StatusNoContent || svc.LeaveCalls != 1 {
			t.Fatalf("expected 204 on leave organization, got %d", rec.Code)
		}
	})

	t.Run("maps forbidden, not found, and last admin errors", func(t *testing.T) {
		svc := &FakeOrganizationService{Err: service.ErrInsufficientPermissions}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodPut, "/organizations/"+orgID+"/members/"+targetID+"/role", `{"role":"admin"}`, actorID)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}

		svc.Err = service.ErrLastAdmin
		rec = executeAuthedOrgRequest(r, http.MethodDelete, "/organizations/"+orgID+"/members/me", "", actorID)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 for last admin, got %d", rec.Code)
		}

		svc.Err = service.ErrMembershipNotFound
		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/members/"+targetID, "", actorID)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for missing member, got %d", rec.Code)
		}
	})
}

func TestOrganizationHandler_GetDashboardMetrics(t *testing.T) {
	const actorID = "11111111-1111-1111-1111-111111111111"
	const orgID = "11000000-0000-0000-0000-000000000000"

	t.Run("returns full dashboard metrics payload", func(t *testing.T) {
		svc := &FakeOrganizationService{
			Metrics: &repository.OrganizationDashboardMetrics{
				Projects: repository.ProjectMetrics{Total: 4, Active: 4},
				Tasks: repository.TaskMetrics{
					Total:    12,
					Overdue:  3,
					DueToday: 2,
					ByStatus: repository.TaskStatusMetrics{
						Todo:       4,
						InProgress: 3,
						InReview:   2,
						Completed:  2,
						Cancelled:  1,
					},
					ByPriority: repository.TaskPriorityMetrics{
						Low:    2,
						Medium: 5,
						High:   3,
						Urgent: 2,
					},
				},
				Team: repository.TeamMetrics{TotalMembers: 6},
			},
		}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/dashboard/metrics", "", actorID)
		if rec.Code != http.StatusOK || svc.MetricsCalls != 1 {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}

		var resp handler.DashboardMetricsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Projects.Total != 4 || resp.Projects.Active != 4 ||
			resp.Tasks.Total != 12 || resp.Tasks.Overdue != 3 || resp.Tasks.DueToday != 2 ||
			resp.Tasks.ByStatus.InProgress != 3 || resp.Tasks.ByPriority.Urgent != 2 ||
			resp.Team.TotalMembers != 6 {
			t.Fatalf("unexpected dashboard metrics response: %+v", resp)
		}
	})

	t.Run("maps invalid org ID and internal errors safely", func(t *testing.T) {
		svc := &FakeOrganizationService{Err: service.ErrInvalidOrganizationID}
		r := newOrgTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations/bad-id/dashboard/metrics", "", actorID)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}

		svc.Err = errors.New("secret sql error")
		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/dashboard/metrics", "", actorID)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret sql error") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

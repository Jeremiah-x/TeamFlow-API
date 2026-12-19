package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeActivityService struct {
	Result         *service.ActivityListResult
	Err            error
	OrgCalls       int
	ProjectCalls   int
	TaskCalls      int
	ReceivedFilter service.ListActivitiesInput
}

func (f *FakeActivityService) ListOrganizationActivities(ctx context.Context, input service.ListActivitiesInput) (*service.ActivityListResult, error) {
	f.OrgCalls++
	f.ReceivedFilter = input
	return f.Result, f.Err
}

func (f *FakeActivityService) ListProjectActivities(ctx context.Context, organizationID, projectID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error) {
	f.ProjectCalls++
	return f.Result, f.Err
}

func (f *FakeActivityService) ListTaskActivities(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error) {
	f.TaskCalls++
	return f.Result, f.Err
}

func newActivityTestRouter(svc *FakeActivityService) http.Handler {
	h := handler.NewActivityHandler(svc)
	r := chi.NewRouter()

	r.Get("/organizations/{organization_id}/activities", h.ListOrganizationActivities)
	r.Get("/organizations/{organization_id}/projects/{project_id}/activities", h.ListProjectActivities)
	r.Get("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/activities", h.ListTaskActivities)

	return r
}

func sampleActivity() repository.OrganizationActivity {
	return repository.OrganizationActivity{
		ID:             pgtype.UUID{Bytes: [16]byte{0x77}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x11}, Valid: true},
		ActorID:        pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
		ActorName:      "Jane Doe",
		EntityType:     "task",
		EntityID:       pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
		Action:         "task.created",
		Metadata:       []byte(`{"title":"Implement auth"}`),
		CreatedAt:      pgtype.Timestamptz{Time: time.Date(2026, 12, 19, 15, 45, 0, 0, time.UTC), Valid: true},
	}
}

func TestActivityHandler(t *testing.T) {
	const actorID = "44444444-4444-4444-4444-444444444444"

	t.Run("lists org, project, and task activities", func(t *testing.T) {
		act := sampleActivity()
		svc := &FakeActivityService{
			Result: &service.ActivityListResult{
				Activities: []repository.OrganizationActivity{act},
				Limit:      10,
				Offset:     0,
				Total:      1,
			},
		}
		r := newActivityTestRouter(svc)

		orgURL := "/organizations/" + testOrganizationID + "/activities?entity_type=task&actor_id=" + actorID + "&action=task.created&limit=10&offset=0"
		rec := executeAuthedOrgRequest(r, http.MethodGet, orgURL, "", actorID)
		if rec.Code != http.StatusOK || svc.OrgCalls != 1 {
			t.Fatalf("expected 200 on org activities, got %d (%s)", rec.Code, rec.Body.String())
		}
		if svc.ReceivedFilter.EntityType != "task" || svc.ReceivedFilter.Action != "task.created" {
			t.Errorf("unexpected filters forwarded: %+v", svc.ReceivedFilter)
		}

		var resp handler.ListActivitiesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Data) != 1 || resp.Pagination.Total != 1 {
			t.Fatalf("unexpected response: %s (%v)", rec.Body.String(), err)
		}

		projURL := "/organizations/" + testOrganizationID + "/projects/" + testProjectID + "/activities"
		rec = executeAuthedOrgRequest(r, http.MethodGet, projURL, "", actorID)
		if rec.Code != http.StatusOK || svc.ProjectCalls != 1 {
			t.Fatalf("expected 200 on project activities, got %d", rec.Code)
		}

		taskURL := "/organizations/" + testOrganizationID + "/projects/" + testProjectID + "/tasks/" + testTaskID + "/activities"
		rec = executeAuthedOrgRequest(r, http.MethodGet, taskURL, "", actorID)
		if rec.Code != http.StatusOK || svc.TaskCalls != 1 {
			t.Fatalf("expected 200 on task activities, got %d", rec.Code)
		}
	})

	t.Run("maps invalid params, not found, and internal errors", func(t *testing.T) {
		svc := &FakeActivityService{}
		r := newActivityTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+testOrganizationID+"/activities?limit=bad", "", actorID)
		if rec.Code != http.StatusBadRequest || svc.OrgCalls != 0 {
			t.Fatalf("expected 400 on bad limit, got %d", rec.Code)
		}

		svc.Err = service.ErrTaskNotFound
		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+testOrganizationID+"/projects/"+testProjectID+"/tasks/"+testTaskID+"/activities", "", actorID)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for missing task, got %d", rec.Code)
		}

		svc.Err = errors.New("secret db failure")
		rec = executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+testOrganizationID+"/activities", "", actorID)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret db failure") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

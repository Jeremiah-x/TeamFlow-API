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

type FakeTaskService struct {
	CreateResult *repository.Task
	CreateErr    error
	CreateCalls  int
	CreateInput  service.CreateTaskInput

	GetResult *repository.Task
	GetErr    error
	GetCalls  int
	GetOrgID  string
	GetProjID string
	GetTaskID string

	ListResult    *service.TaskListResult
	ListOrgResult *service.OrganizationTaskListResult
	ListErr       error
	ListCalls     int
	ListOrgCalls  int
	ListInput     service.ListTasksInput

	UpdateResult *repository.Task
	UpdateErr    error
	UpdateCalls  int
	UpdateOrgID  string
	UpdateProjID string
	UpdateTaskID string
	UpdateInput  service.UpdateTaskInput

	StatusResult *repository.Task
	StatusErr    error
	StatusCalls  int
	StatusValue  string

	PriorityResult *repository.Task
	PriorityErr    error
	PriorityCalls  int
	PriorityValue  string

	AssigneeResult *repository.Task
	AssigneeErr    error
	AssigneeCalls  int
	AssigneeValue  service.Optional[string]

	DeleteErr   error
	DeleteCalls int
}

func (f *FakeTaskService) CreateTask(ctx context.Context, input service.CreateTaskInput) (*repository.Task, error) {
	f.CreateCalls++
	f.CreateInput = input
	return f.CreateResult, f.CreateErr
}

func (f *FakeTaskService) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
	f.GetCalls++
	f.GetOrgID = organizationID
	f.GetProjID = projectID
	f.GetTaskID = taskID
	return f.GetResult, f.GetErr
}

func (f *FakeTaskService) ListTasks(ctx context.Context, input service.ListTasksInput) (*service.TaskListResult, error) {
	f.ListCalls++
	f.ListInput = input
	return f.ListResult, f.ListErr
}

func (f *FakeTaskService) ListOrganizationTasks(ctx context.Context, input service.ListTasksInput) (*service.OrganizationTaskListResult, error) {
	f.ListOrgCalls++
	f.ListInput = input
	return f.ListOrgResult, f.ListErr
}

func (f *FakeTaskService) UpdateTask(ctx context.Context, organizationID, projectID, taskID string, input service.UpdateTaskInput) (*repository.Task, error) {
	f.UpdateCalls++
	f.UpdateOrgID = organizationID
	f.UpdateProjID = projectID
	f.UpdateTaskID = taskID
	f.UpdateInput = input
	return f.UpdateResult, f.UpdateErr
}

func (f *FakeTaskService) UpdateTaskStatus(ctx context.Context, organizationID, projectID, taskID, status string) (*repository.Task, error) {
	f.StatusCalls++
	f.StatusValue = status
	return f.StatusResult, f.StatusErr
}

func (f *FakeTaskService) UpdateTaskPriority(ctx context.Context, organizationID, projectID, taskID, priority string) (*repository.Task, error) {
	f.PriorityCalls++
	f.PriorityValue = priority
	return f.PriorityResult, f.PriorityErr
}

func (f *FakeTaskService) UpdateTaskAssignee(ctx context.Context, organizationID, projectID, taskID string, assigneeID service.Optional[string]) (*repository.Task, error) {
	f.AssigneeCalls++
	f.AssigneeValue = assigneeID
	return f.AssigneeResult, f.AssigneeErr
}

func (f *FakeTaskService) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
	f.DeleteCalls++
	return f.DeleteErr
}

const (
	testTaskID   = "33333333-3333-3333-3333-333333333333"
	testAssignID = "44444444-4444-4444-4444-444444444444"
)

func newTestTask() *repository.Task {
	createdAt := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)
	due := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

	return &repository.Task{
		ID: pgtype.UUID{
			Bytes: [16]byte{0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33},
			Valid: true,
		},
		OrganizationID: pgtype.UUID{
			Bytes: [16]byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11},
			Valid: true,
		},
		ProjectID: pgtype.UUID{
			Bytes: [16]byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22},
			Valid: true,
		},
		Title:       "Implement auth",
		Description: "JWT and middleware",
		Status:      "todo",
		Priority:    "high",
		AssigneeID: pgtype.UUID{
			Bytes: [16]byte{0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44},
			Valid: true,
		},
		DueDate:   pgtype.Timestamptz{Time: due, Valid: true},
		CreatedAt: pgtype.Timestamptz{Time: createdAt, Valid: true},
		UpdatedAt: pgtype.Timestamptz{Time: updatedAt, Valid: true},
	}
}

func newTaskTestRouter(taskService *FakeTaskService) http.Handler {
	h := handler.NewTaskHandler(taskService)
	r := chi.NewRouter()

	r.Get("/organizations/{organization_id}/tasks", h.ListOrganizationTasks)
	r.Post("/organizations/{organization_id}/projects/{project_id}/tasks", h.CreateTask)
	r.Get("/organizations/{organization_id}/projects/{project_id}/tasks", h.ListTasks)
	r.Get("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.GetTaskByID)
	r.Put("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.UpdateTask)
	r.Delete("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}", h.DeleteTask)
	r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/status", h.UpdateTaskStatus)
	r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/assignee", h.UpdateTaskAssignee)
	r.Patch("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/priority", h.UpdateTaskPriority)

	return r
}

func taskBasePath() string {
	return "/organizations/" + testOrganizationID + "/projects/" + testProjectID + "/tasks"
}

func TestTaskHandler_CreateTask(t *testing.T) {
	task := newTestTask()

	tests := []struct {
		name           string
		body           string
		serviceErr     error
		expectedStatus int
		expectedError  string
		expectedCalls  int
	}{
		{
			name:           "creates task successfully",
			body:           `{"title":"Implement auth","description":"JWT and middleware","priority":"high","assignee_id":"44444444-4444-4444-4444-444444444444","due_date":"2027-01-15T12:00:00Z"}`,
			expectedStatus: http.StatusCreated,
			expectedCalls:  1,
		},
		{
			name:           "rejects malformed JSON",
			body:           `{"title":`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects unknown fields",
			body:           `{"title":"Test","unknown":true}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects multiple JSON values",
			body:           `{"title":"One"}{"title":"Two"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "request body must contain a single JSON object",
		},
		{
			name:           "maps project not found to 404",
			body:           `{"title":"Test"}`,
			serviceErr:     service.ErrProjectNotFound,
			expectedStatus: http.StatusNotFound,
			expectedError:  "project not found",
			expectedCalls:  1,
		},
		{
			name:           "maps assignee not member to 400",
			body:           `{"title":"Test","assignee_id":"44444444-4444-4444-4444-444444444444"}`,
			serviceErr:     service.ErrAssigneeNotMember,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "assignee is not a member of this organization",
			expectedCalls:  1,
		},
		{
			name:           "hides internal errors",
			body:           `{"title":"Test"}`,
			serviceErr:     errors.New("secret db error"),
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to create task",
			expectedCalls:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeSvc := &FakeTaskService{
				CreateResult: task,
				CreateErr:    tc.serviceErr,
			}
			rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPost, taskBasePath(), tc.body)

			if rec.Code != tc.expectedStatus {
				t.Fatalf("expected %d, got %d (%s)", tc.expectedStatus, rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)

			if fakeSvc.CreateCalls != tc.expectedCalls {
				t.Fatalf("expected %d calls, got %d", tc.expectedCalls, fakeSvc.CreateCalls)
			}

			if tc.expectedError != "" {
				if strings.Contains(rec.Body.String(), "secret db error") {
					t.Fatal("leaked internal error details")
				}
				var errResp handler.TaskErrorResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
					t.Fatal(err)
				}
				if errResp.Error != tc.expectedError {
					t.Errorf("expected error %q, got %q", tc.expectedError, errResp.Error)
				}
				return
			}

			var resp handler.TaskResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Title != task.Title || resp.AssigneeID == nil || *resp.AssigneeID != testAssignID {
				t.Errorf("unexpected response: %+v", resp)
			}
		})
	}
}

func TestTaskHandler_ListTasks(t *testing.T) {
	task := newTestTask()
	task.AssigneeID = pgtype.UUID{Valid: false}
	task.DueDate = pgtype.Timestamptz{Valid: false}

	t.Run("returns paginated list with filters", func(t *testing.T) {
		fakeSvc := &FakeTaskService{
			ListResult: &service.TaskListResult{
				Tasks:  []repository.Task{*task},
				Limit:  10,
				Offset: 5,
				Total:  1,
			},
		}
		url := taskBasePath() + "?status=todo&priority=high&assignee_id=" + testAssignID + "&search=auth&limit=10&offset=5"
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, url, "")

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if fakeSvc.ListInput.Limit == nil || *fakeSvc.ListInput.Limit != 10 {
			t.Errorf("expected limit 10")
		}
		if fakeSvc.ListInput.Offset == nil || *fakeSvc.ListInput.Offset != 5 {
			t.Errorf("expected offset 5")
		}
		if fakeSvc.ListInput.Search != "auth" || fakeSvc.ListInput.Status != "todo" {
			t.Errorf("unexpected filter input: %+v", fakeSvc.ListInput)
		}

		var resp handler.ListTasksResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Data) != 1 || resp.Pagination.Total != 1 || resp.Pagination.Limit != 10 || resp.Pagination.Offset != 5 {
			t.Errorf("unexpected response: %+v", resp)
		}
		if resp.Data[0].AssigneeID != nil || resp.Data[0].DueDate != nil {
			t.Errorf("expected nil assignee_id and due_date, got %+v", resp.Data[0])
		}
	})

	t.Run("rejects non-integer limit or offset", func(t *testing.T) {
		fakeSvc := &FakeTaskService{}
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"?limit=abc", "")
		if rec.Code != http.StatusBadRequest || fakeSvc.ListCalls != 0 {
			t.Fatalf("expected 400 with 0 calls, got %d (%d calls)", rec.Code, fakeSvc.ListCalls)
		}

		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"?offset=xyz", "")
		if rec.Code != http.StatusBadRequest || fakeSvc.ListCalls != 0 {
			t.Fatalf("expected 400 with 0 calls, got %d (%d calls)", rec.Code, fakeSvc.ListCalls)
		}
	})
}

func TestTaskHandler_UpdateTask_OmittedVsNull(t *testing.T) {
	task := newTestTask()

	t.Run("distinguishes omitted fields from explicit null", func(t *testing.T) {
		fakeSvc := &FakeTaskService{UpdateResult: task}
		body := `{"title":"New Title","assignee_id":null}`
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPut, taskBasePath()+"/"+testTaskID, body)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !fakeSvc.UpdateInput.Title.Set || !fakeSvc.UpdateInput.Title.Valid || fakeSvc.UpdateInput.Title.Value != "New Title" {
			t.Errorf("expected Title Set=true Valid=true, got %+v", fakeSvc.UpdateInput.Title)
		}
		if !fakeSvc.UpdateInput.AssigneeID.Set || fakeSvc.UpdateInput.AssigneeID.Valid {
			t.Errorf("expected AssigneeID Set=true Valid=false (explicit null), got %+v", fakeSvc.UpdateInput.AssigneeID)
		}
		if fakeSvc.UpdateInput.DueDate.Set {
			t.Errorf("expected omitted DueDate Set=false, got %+v", fakeSvc.UpdateInput.DueDate)
		}
		if fakeSvc.UpdateInput.Status.Set || fakeSvc.UpdateInput.Priority.Set {
			t.Errorf("expected omitted status/priority Set=false")
		}
	})
}

func TestTaskHandler_PatchAndDelete(t *testing.T) {
	task := newTestTask()

	t.Run("patch status", func(t *testing.T) {
		fakeSvc := &FakeTaskService{StatusResult: task}
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/status", `{"status":"completed"}`)
		if rec.Code != http.StatusOK || fakeSvc.StatusCalls != 1 || fakeSvc.StatusValue != "completed" {
			t.Fatalf("unexpected result: code=%d calls=%d status=%q", rec.Code, fakeSvc.StatusCalls, fakeSvc.StatusValue)
		}

		// Explicit null status rejected before service call.
		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/status", `{"status":null}`)
		if rec.Code != http.StatusBadRequest || fakeSvc.StatusCalls != 1 {
			t.Fatalf("expected 400 and no extra service call, got %d", rec.Code)
		}
	})

	t.Run("patch priority", func(t *testing.T) {
		fakeSvc := &FakeTaskService{PriorityResult: task}
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/priority", `{"priority":"urgent"}`)
		if rec.Code != http.StatusOK || fakeSvc.PriorityCalls != 1 || fakeSvc.PriorityValue != "urgent" {
			t.Fatalf("unexpected result: code=%d calls=%d priority=%q", rec.Code, fakeSvc.PriorityCalls, fakeSvc.PriorityValue)
		}
	})

	t.Run("patch assignee with null clears assignee", func(t *testing.T) {
		fakeSvc := &FakeTaskService{AssigneeResult: task}
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodPatch, taskBasePath()+"/"+testTaskID+"/assignee", `{"assignee_id":null}`)
		if rec.Code != http.StatusOK || fakeSvc.AssigneeCalls != 1 {
			t.Fatalf("expected 200 and 1 call, got %d (%d)", rec.Code, fakeSvc.AssigneeCalls)
		}
		if !fakeSvc.AssigneeValue.Set || fakeSvc.AssigneeValue.Valid {
			t.Errorf("expected Set=true Valid=false, got %+v", fakeSvc.AssigneeValue)
		}
	})

	t.Run("get task and delete task", func(t *testing.T) {
		fakeSvc := &FakeTaskService{GetResult: task}
		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, taskBasePath()+"/"+testTaskID, "")
		if rec.Code != http.StatusOK || fakeSvc.GetCalls != 1 {
			t.Fatalf("expected 200 on get, got %d", rec.Code)
		}

		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodDelete, taskBasePath()+"/"+testTaskID, "")
		if rec.Code != http.StatusNoContent || fakeSvc.DeleteCalls != 1 || rec.Body.Len() != 0 {
			t.Fatalf("expected 204 empty body on delete, got %d body=%q", rec.Code, rec.Body.String())
		}

		fakeSvc.DeleteErr = service.ErrTaskNotFound
		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodDelete, taskBasePath()+"/"+testTaskID, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on missing task delete, got %d", rec.Code)
		}
	})
}

func TestTaskHandler_ListOrganizationTasks(t *testing.T) {
	task := newTestTask()

	t.Run("returns paginated tasks with project summary and parses filters", func(t *testing.T) {
		fakeSvc := &FakeTaskService{
			ListOrgResult: &service.OrganizationTaskListResult{
				Tasks: []repository.OrganizationTask{
					{
						Task: *task,
						Project: repository.TaskProjectSummary{
							ID:   task.ProjectID,
							Name: "Website Redesign",
						},
					},
				},
				Limit:  20,
				Offset: 0,
				Total:  1,
			},
		}

		url := "/organizations/" + testOrganizationID +
			"/tasks?project_id=" + testProjectID +
			"&status=todo&priority=high&assignee_id=" + testAssignID +
			"&search=auth&due_before=2026-12-31T00:00:00Z&due_after=2026-12-01&limit=20&offset=0"

		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, url, "")
		if rec.Code != http.StatusOK || fakeSvc.ListOrgCalls != 1 {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}

		if fakeSvc.ListInput.ProjectID != testProjectID ||
			fakeSvc.ListInput.Status != "todo" ||
			fakeSvc.ListInput.Priority != "high" ||
			fakeSvc.ListInput.AssigneeID != testAssignID ||
			fakeSvc.ListInput.Search != "auth" ||
			fakeSvc.ListInput.DueBefore == nil ||
			fakeSvc.ListInput.DueAfter == nil {
			t.Errorf("unexpected parsed filters: %+v", fakeSvc.ListInput)
		}

		var resp handler.ListOrganizationTasksResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Data) != 1 || resp.Pagination.Total != 1 ||
			resp.Data[0].Project.ID != testProjectID || resp.Data[0].Project.Name != "Website Redesign" {
			t.Fatalf("unexpected response payload: %+v", resp)
		}
	})

	t.Run("rejects invalid due_before, due_after, and service validation errors", func(t *testing.T) {
		fakeSvc := &FakeTaskService{}
		base := "/organizations/" + testOrganizationID + "/tasks"

		rec := executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, base+"?due_before=not-a-date", "")
		if rec.Code != http.StatusBadRequest || fakeSvc.ListOrgCalls != 0 {
			t.Fatalf("expected 400 for invalid due_before, got %d", rec.Code)
		}

		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, base+"?due_after=not-a-date", "")
		if rec.Code != http.StatusBadRequest || fakeSvc.ListOrgCalls != 0 {
			t.Fatalf("expected 400 for invalid due_after, got %d", rec.Code)
		}

		fakeSvc.ListErr = service.ErrInvalidDateFilter
		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, base, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid date filter, got %d", rec.Code)
		}

		fakeSvc.ListErr = errors.New("secret db failure")
		rec = executeRequest(newTaskTestRouter(fakeSvc), http.MethodGet, base, "")
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret db failure") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

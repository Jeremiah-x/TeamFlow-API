package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

const (
	testJWTSecret = "test-secret-key-for-teamflow"
	testUserID    = "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	testOrgID     = "67648cbc-bd8e-48c8-9031-23feac23bf3c"
)

type FakeOrganizationAuthorizer struct {
	Err            error
	CallCount      int
	UserID         string
	OrganizationID string
	Action         string
}

func (f *FakeOrganizationAuthorizer) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	f.CallCount++
	f.UserID = userID
	f.OrganizationID = organizationID
	f.Action = action

	return f.Err
}

type FakeProjectService struct {
	Project *repository.Project
	Err     error

	CreateCalls    int
	OrganizationID string
	Name           string
	Description    string

	UpdateCalls          int
	UpdateOrganizationID string
	UpdateProjectID      string
	UpdateName           string
	UpdateDescription    string

	DeleteCalls          int
	DeleteOrganizationID string
	DeleteProjectID      string
}

func (f *FakeProjectService) CreateProject(
	ctx context.Context,
	organizationID, name, description string,
) (*repository.Project, error) {
	f.CreateCalls++
	f.OrganizationID = organizationID
	f.Name = name
	f.Description = description

	if f.Err != nil {
		return nil, f.Err
	}

	return f.Project, nil
}

func (f *FakeProjectService) GetProjectByID(
	ctx context.Context,
	organizationID, projectID string,
) (*repository.Project, error) {
	return nil, nil
}

func (f *FakeProjectService) ListProjects(
	ctx context.Context,
	organizationID string,
) ([]repository.Project, error) {
	return nil, nil
}

func (f *FakeProjectService) UpdateProject(
	ctx context.Context,
	organizationID, projectID, name, description string,
) (*repository.Project, error) {
	f.UpdateCalls++
	f.UpdateOrganizationID = organizationID
	f.UpdateProjectID = projectID
	f.UpdateName = name
	f.UpdateDescription = description

	return f.Project, nil
}

func (f *FakeProjectService) DeleteProject(
	ctx context.Context,
	organizationID, projectID string,
) error {
	f.DeleteCalls++
	f.DeleteOrganizationID = organizationID
	f.DeleteProjectID = projectID

	return nil
}

type FakePinger struct{}

func (f *FakePinger) Ping(ctx context.Context) error {
	return nil
}

func TestOrganizationMiddlewareChain(t *testing.T) {
	tests := []struct {
		name           string
		token          string
		authorizerErr  error
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "successful authorization",
			token:          "valid",
			expectedStatus: http.StatusCreated,
			expectedCalls:  1,
		},
		{
			name:           "missing JWT",
			token:          "",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "invalid JWT",
			token:          "invalid",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "membership not found",
			token:          "valid",
			authorizerErr:  service.ErrMembershipNotFound,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "insufficient permissions",
			token:          "valid",
			authorizerErr:  service.ErrInsufficientPermissions,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "unexpected authorization error",
			token:          "valid",
			authorizerErr:  errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedCalls:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeAuthorizer := FakeOrganizationAuthorizer{
				Err: tc.authorizerErr,
			}

			fakeProjectService := &FakeProjectService{
				Project: &repository.Project{
					ID: pgtype.UUID{
						Bytes: [16]byte{
							0x22, 0x22, 0x22, 0x22,
							0x22, 0x22, 0x22, 0x22,
							0x22, 0x22, 0x22, 0x22,
							0x22, 0x22, 0x22, 0x22,
						},
						Valid: true,
					},
					OrganizationID: pgtype.UUID{
						Bytes: [16]byte{
							0x67, 0x64, 0x8c, 0xbc,
							0xbd, 0x8e, 0x48, 0xc8,
							0x90, 0x31, 0x23, 0xfe,
							0xac, 0x23, 0xbf, 0x3c,
						},
						Valid: true,
					},
					Name:        "Project Title",
					Description: "Project description",
				},
			}

			projHandler := handler.NewProjectHandler(fakeProjectService)
			router := server.NewRouter(
				&FakePinger{},
				&handler.AuthHandler{},
				&handler.OrganizationHandler{},
				&handler.InvitationHandler{},
				projHandler,
				&handler.TaskHandler{},
				&handler.CommentHandler{},
				&handler.ActivityHandler{},
				&fakeAuthorizer,
				testJWTSecret,
			)

			body := strings.NewReader(`{"name":"Project Title","description":"Project description"}`)
			req := httptest.NewRequest(
				http.MethodPost,
				"/organizations/"+testOrgID+"/projects",
				body,
			)

			req.Header.Set("Content-Type", "application/json")

			if tc.token == "valid" {
				token, err := auth.GenerateAccessToken(
					testUserID,
					testJWTSecret,
				)
				if err != nil {
					t.Fatalf("failed to generate JWT: %v", err)
				}

				req.Header.Set("Authorization", "Bearer "+token)
			} else if tc.token == "invalid" {
				req.Header.Set("Authorization", "Bearer invalid-token")
			}

			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tc.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d; response: %s",
					tc.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			if tc.name == "successful authorization" {
				var response handler.ProjectResponse

				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatalf("failed to decode project response: %v", err)
				}

				if response.Name != "Project Title" {
					t.Errorf("expected project name %q, got %q", "Project Title", response.Name)
				}

				if fakeProjectService.CreateCalls != 1 {
					t.Errorf(
						"expected project service to be called once, got %d",
						fakeProjectService.CreateCalls,
					)
				}

				if fakeProjectService.OrganizationID != testOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						testOrgID,
						fakeProjectService.OrganizationID,
					)
				}
			}

			if fakeAuthorizer.CallCount != tc.expectedCalls {
				t.Fatalf(
					"expected authorizer to be called %d times, got %d",
					tc.expectedCalls,
					fakeAuthorizer.CallCount,
				)
			}

			if tc.expectedCalls == 1 {
				if fakeAuthorizer.UserID != testUserID {
					t.Errorf(
						"expected user ID %q, got %q",
						testUserID,
						fakeAuthorizer.UserID,
					)
				}

				if fakeAuthorizer.OrganizationID != testOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						testOrgID,
						fakeAuthorizer.OrganizationID,
					)
				}

				if fakeAuthorizer.Action != "create" {
					t.Errorf(
						"expected action %q, got %q",
						"create",
						fakeAuthorizer.Action,
					)
				}
			}

		})
	}
}

func TestProjectMutationMiddlewareChain(t *testing.T) {
	operations := []struct {
		name           string
		method         string
		action         string
		expectedStatus int
	}{
		{
			name:           "update project",
			method:         http.MethodPut,
			action:         "update",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "delete project",
			method:         http.MethodDelete,
			action:         "delete",
			expectedStatus: http.StatusNoContent,
		},
	}

	authCases := []struct {
		name           string
		token          string
		authorizerErr  error
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:          "successful authorization",
			token:         "valid",
			expectedCalls: 1,
		},
		{
			name:           "missing JWT",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "invalid JWT",
			token:          "invalid",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "membership not found",
			token:          "valid",
			authorizerErr:  service.ErrMembershipNotFound,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "insufficient permissions",
			token:          "valid",
			authorizerErr:  service.ErrInsufficientPermissions,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "unexpected authorization error",
			token:          "valid",
			authorizerErr:  errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedCalls:  1,
		},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			for _, authCase := range authCases {
				t.Run(authCase.name, func(t *testing.T) {
					expectedStatus := authCase.expectedStatus
					if authCase.name == "successful authorization" {
						expectedStatus = operation.expectedStatus
					}

					fakeAuthorizer := &FakeOrganizationAuthorizer{
						Err: authCase.authorizerErr,
					}

					fakeProjectService := &FakeProjectService{
						Project: &repository.Project{
							ID: pgtype.UUID{
								Bytes: [16]byte{
									0x22, 0x22, 0x22, 0x22,
									0x22, 0x22, 0x22, 0x22,
									0x22, 0x22, 0x22, 0x22,
									0x22, 0x22, 0x22, 0x22,
								},
								Valid: true,
							},
							OrganizationID: pgtype.UUID{
								Bytes: [16]byte{
									0x67, 0x64, 0x8c, 0xbc,
									0xbd, 0x8e, 0x48, 0xc8,
									0x90, 0x31, 0x23, 0xfe,
									0xac, 0x23, 0xbf, 0x3c,
								},
								Valid: true,
							},
							Name:        "Updated Project",
							Description: "Updated description",
						},
					}

					projHandler := handler.NewProjectHandler(fakeProjectService)
					router := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						&handler.OrganizationHandler{},
						&handler.InvitationHandler{},
						projHandler,
						&handler.TaskHandler{},
						&handler.CommentHandler{},
						&handler.ActivityHandler{},
						fakeAuthorizer,
						testJWTSecret,
					)

					var body *strings.Reader

					if operation.method == http.MethodPut {
						body = strings.NewReader(
							`{"name":"Updated Project","description":"Updated description"}`,
						)
					} else {
						body = strings.NewReader("")
					}

					path := "/organizations/" + testOrgID +
						"/projects/22222222-2222-2222-2222-222222222222"

					req := httptest.NewRequest(operation.method, path, body)

					if operation.method == http.MethodPut {
						req.Header.Set("Content-Type", "application/json")
					}

					if authCase.token == "valid" {
						token, err := auth.GenerateAccessToken(
							testUserID,
							testJWTSecret,
						)
						if err != nil {
							t.Fatalf("failed to generate JWT: %v", err)
						}

						req.Header.Set("Authorization", "Bearer "+token)
					} else if authCase.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid-token")
					}

					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, req)

					if rec.Code != expectedStatus {
						t.Fatalf(
							"expected status %d, got %d; response: %s",
							expectedStatus,
							rec.Code,
							rec.Body.String(),
						)
					}

					if fakeAuthorizer.CallCount != authCase.expectedCalls {
						t.Fatalf(
							"expected authorizer to be called %d times, got %d",
							authCase.expectedCalls,
							fakeAuthorizer.CallCount,
						)
					}

					if authCase.expectedCalls == 1 {
						if fakeAuthorizer.UserID != testUserID {
							t.Errorf(
								"expected user ID %q, got %q",
								testUserID,
								fakeAuthorizer.UserID,
							)
						}

						if fakeAuthorizer.OrganizationID != testOrgID {
							t.Errorf(
								"expected organization ID %q, got %q",
								testOrgID,
								fakeAuthorizer.OrganizationID,
							)
						}

						if fakeAuthorizer.Action != operation.action {
							t.Errorf(
								"expected authorization action %q, got %q",
								operation.action,
								fakeAuthorizer.Action,
							)
						}
					}

					// The project service must only run after successful authorization.
					if authCase.name != "successful authorization" {
						if fakeProjectService.UpdateCalls != 0 {
							t.Errorf("expected update service not to be called")
						}

						if fakeProjectService.DeleteCalls != 0 {
							t.Errorf("expected delete service not to be called")
						}

						return
					}

					if operation.method == http.MethodPut {
						if fakeProjectService.UpdateCalls != 1 {
							t.Fatalf(
								"expected update service to be called once, got %d",
								fakeProjectService.UpdateCalls,
							)
						}

						if fakeProjectService.UpdateOrganizationID != testOrgID {
							t.Errorf(
								"expected organization ID %q, got %q",
								testOrgID,
								fakeProjectService.UpdateOrganizationID,
							)
						}

						if fakeProjectService.UpdateProjectID != "22222222-2222-2222-2222-222222222222" {
							t.Errorf(
								"unexpected project ID: %q",
								fakeProjectService.UpdateProjectID,
							)
						}

						if fakeProjectService.UpdateName != "Updated Project" {
							t.Errorf(
								"expected project name %q, got %q",
								"Updated Project",
								fakeProjectService.UpdateName,
							)
						}

						var response handler.ProjectResponse
						if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
							t.Fatalf("failed to decode update response: %v", err)
						}

						if response.Name != "Updated Project" {
							t.Errorf(
								"expected response project name %q, got %q",
								"Updated Project",
								response.Name,
							)
						}
					} else {
						if fakeProjectService.DeleteCalls != 1 {
							t.Fatalf(
								"expected delete service to be called once, got %d",
								fakeProjectService.DeleteCalls,
							)
						}

						if fakeProjectService.DeleteOrganizationID != testOrgID {
							t.Errorf(
								"expected organization ID %q, got %q",
								testOrgID,
								fakeProjectService.DeleteOrganizationID,
							)
						}

						if fakeProjectService.DeleteProjectID != "22222222-2222-2222-2222-222222222222" {
							t.Errorf(
								"unexpected project ID: %q",
								fakeProjectService.DeleteProjectID,
							)
						}

						if rec.Body.Len() != 0 {
							t.Errorf(
								"expected empty response body for DELETE, got %q",
								rec.Body.String(),
							)
						}
					}
				})
			}
		})
	}
}

type FakeTaskService struct {
	Task          *repository.Task
	ListResult    *service.TaskListResult
	ListOrgResult *service.OrganizationTaskListResult
	TotalCalls    int
	LastOrgID     string
	LastProjID    string
	LastTaskID    string
}

func (f *FakeTaskService) CreateTask(ctx context.Context, input service.CreateTaskInput) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = input.OrganizationID
	f.LastProjID = input.ProjectID
	return f.Task, nil
}

func (f *FakeTaskService) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return f.Task, nil
}

func (f *FakeTaskService) ListTasks(ctx context.Context, input service.ListTasksInput) (*service.TaskListResult, error) {
	f.TotalCalls++
	f.LastOrgID = input.OrganizationID
	f.LastProjID = input.ProjectID
	return f.ListResult, nil
}

func (f *FakeTaskService) ListOrganizationTasks(ctx context.Context, input service.ListTasksInput) (*service.OrganizationTaskListResult, error) {
	f.TotalCalls++
	f.LastOrgID = input.OrganizationID
	f.LastProjID = input.ProjectID
	return f.ListOrgResult, nil
}

func (f *FakeTaskService) UpdateTask(ctx context.Context, organizationID, projectID, taskID string, input service.UpdateTaskInput) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return f.Task, nil
}

func (f *FakeTaskService) UpdateTaskStatus(ctx context.Context, organizationID, projectID, taskID, status string) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return f.Task, nil
}

func (f *FakeTaskService) UpdateTaskPriority(ctx context.Context, organizationID, projectID, taskID, priority string) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return f.Task, nil
}

func (f *FakeTaskService) UpdateTaskAssignee(ctx context.Context, organizationID, projectID, taskID string, assigneeID service.Optional[string]) (*repository.Task, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return f.Task, nil
}

func (f *FakeTaskService) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastProjID = projectID
	f.LastTaskID = taskID
	return nil
}

func TestTaskMiddlewareChain(t *testing.T) {
	const (
		projID = "22222222-2222-2222-2222-222222222222"
		taskID = "33333333-3333-3333-3333-333333333333"
	)

	base := "/organizations/" + testOrgID + "/projects/" + projID + "/tasks"

	operations := []struct {
		name           string
		method         string
		path           string
		body           string
		action         string
		expectedStatus int
		expectTaskID   bool
	}{
		{
			name:           "create task",
			method:         http.MethodPost,
			path:           base,
			body:           `{"title":"Task A"}`,
			action:         "create",
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "list tasks",
			method:         http.MethodGet,
			path:           base,
			action:         "read",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "get task",
			method:         http.MethodGet,
			path:           base + "/" + taskID,
			action:         "read",
			expectedStatus: http.StatusOK,
			expectTaskID:   true,
		},
		{
			name:           "update task",
			method:         http.MethodPut,
			path:           base + "/" + taskID,
			body:           `{"title":"Updated"}`,
			action:         "update",
			expectedStatus: http.StatusOK,
			expectTaskID:   true,
		},
		{
			name:           "delete task",
			method:         http.MethodDelete,
			path:           base + "/" + taskID,
			action:         "delete",
			expectedStatus: http.StatusNoContent,
			expectTaskID:   true,
		},
		{
			name:           "patch task status",
			method:         http.MethodPatch,
			path:           base + "/" + taskID + "/status",
			body:           `{"status":"completed"}`,
			action:         "update",
			expectedStatus: http.StatusOK,
			expectTaskID:   true,
		},
		{
			name:           "patch task assignee",
			method:         http.MethodPatch,
			path:           base + "/" + taskID + "/assignee",
			body:           `{"assignee_id":null}`,
			action:         "update",
			expectedStatus: http.StatusOK,
			expectTaskID:   true,
		},
		{
			name:           "patch task priority",
			method:         http.MethodPatch,
			path:           base + "/" + taskID + "/priority",
			body:           `{"priority":"urgent"}`,
			action:         "update",
			expectedStatus: http.StatusOK,
			expectTaskID:   true,
		},
	}

	authCases := []struct {
		name           string
		token          string
		authorizerErr  error
		expectedStatus int
		expectedCalls  int
	}{
		{name: "successful authorization", token: "valid", expectedCalls: 1},
		{name: "missing JWT", expectedStatus: http.StatusUnauthorized, expectedCalls: 0},
		{name: "invalid JWT", token: "invalid", expectedStatus: http.StatusUnauthorized, expectedCalls: 0},
		{name: "membership not found", token: "valid", authorizerErr: service.ErrMembershipNotFound, expectedStatus: http.StatusForbidden, expectedCalls: 1},
		{name: "insufficient permissions", token: "valid", authorizerErr: service.ErrInsufficientPermissions, expectedStatus: http.StatusForbidden, expectedCalls: 1},
		{name: "unexpected authorization error", token: "valid", authorizerErr: errors.New("db failure"), expectedStatus: http.StatusInternalServerError, expectedCalls: 1},
	}

	sampleTask := &repository.Task{
		ID:             pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		ProjectID:      pgtype.UUID{Bytes: [16]byte{0x22}, Valid: true},
		Title:          "Task A",
		Status:         "todo",
		Priority:       "medium",
	}

	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			for _, ac := range authCases {
				t.Run(ac.name, func(t *testing.T) {
					wantStatus := ac.expectedStatus
					if ac.name == "successful authorization" {
						wantStatus = op.expectedStatus
					}

					fakeAuth := &FakeOrganizationAuthorizer{Err: ac.authorizerErr}
					fakeTaskSvc := &FakeTaskService{
						Task: sampleTask,
						ListResult: &service.TaskListResult{
							Tasks: []repository.Task{*sampleTask},
							Limit: 20,
							Total: 1,
						},
					}

					r := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						&handler.OrganizationHandler{},
						&handler.InvitationHandler{},
						handler.NewProjectHandler(&FakeProjectService{}),
						handler.NewTaskHandler(fakeTaskSvc),
						&handler.CommentHandler{},
						&handler.ActivityHandler{},
						fakeAuth,
						testJWTSecret,
					)

					req := httptest.NewRequest(op.method, op.path, strings.NewReader(op.body))
					if op.body != "" {
						req.Header.Set("Content-Type", "application/json")
					}
					if ac.token == "valid" {
						tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+tok)
					} else if ac.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid")
					}

					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)

					if rec.Code != wantStatus {
						t.Fatalf("expected status %d, got %d (%s)", wantStatus, rec.Code, rec.Body.String())
					}
					if fakeAuth.CallCount != ac.expectedCalls {
						t.Fatalf("expected %d auth calls, got %d", ac.expectedCalls, fakeAuth.CallCount)
					}
					if ac.expectedCalls == 1 && fakeAuth.Action != op.action {
						t.Errorf("expected action %q, got %q", op.action, fakeAuth.Action)
					}

					if ac.name != "successful authorization" {
						if fakeTaskSvc.TotalCalls != 0 {
							t.Errorf("expected task service not to be called when auth fails")
						}
						return
					}

					if fakeTaskSvc.TotalCalls != 1 {
						t.Fatalf("expected 1 task service call, got %d", fakeTaskSvc.TotalCalls)
					}
					if fakeTaskSvc.LastOrgID != testOrgID || fakeTaskSvc.LastProjID != projID {
						t.Errorf("unexpected org/proj IDs: org=%s proj=%s", fakeTaskSvc.LastOrgID, fakeTaskSvc.LastProjID)
					}
					if op.expectTaskID && fakeTaskSvc.LastTaskID != taskID {
						t.Errorf("expected taskID %s, got %s", taskID, fakeTaskSvc.LastTaskID)
					}
				})
			}
		})
	}
}

type FakeRouterOrganizationService struct {
	Org        *repository.Organization
	Orgs       []repository.Organization
	Member     *repository.OrganizationMember
	Members    []repository.OrganizationMember
	Metrics    *repository.OrganizationDashboardMetrics
	TotalCalls int
	LastOrgID  string
	LastUserID string
}

func (f *FakeRouterOrganizationService) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	return nil
}

func (f *FakeRouterOrganizationService) CreateOrganization(ctx context.Context, creatorUserID, name, slug string) (*repository.Organization, error) {
	f.TotalCalls++
	f.LastUserID = creatorUserID
	return f.Org, nil
}

func (f *FakeRouterOrganizationService) ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error) {
	f.TotalCalls++
	f.LastUserID = userID
	return f.Orgs, nil
}

func (f *FakeRouterOrganizationService) GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	return f.Org, nil
}

func (f *FakeRouterOrganizationService) UpdateOrganization(ctx context.Context, organizationID, name string, slug service.Optional[string]) (*repository.Organization, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	return f.Org, nil
}

func (f *FakeRouterOrganizationService) DeleteOrganization(ctx context.Context, organizationID string) error {
	f.TotalCalls++
	f.LastOrgID = organizationID
	return nil
}

func (f *FakeRouterOrganizationService) ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	return f.Members, nil
}

func (f *FakeRouterOrganizationService) GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastUserID = userID
	return f.Member, nil
}

func (f *FakeRouterOrganizationService) UpdateMemberRole(ctx context.Context, actorUserID, organizationID, targetUserID, role string) (*repository.OrganizationMember, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastUserID = targetUserID
	return f.Member, nil
}

func (f *FakeRouterOrganizationService) RemoveMember(ctx context.Context, organizationID, targetUserID string) error {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastUserID = targetUserID
	return nil
}

func (f *FakeRouterOrganizationService) LeaveOrganization(ctx context.Context, actorUserID, organizationID string) error {
	f.TotalCalls++
	f.LastOrgID = organizationID
	f.LastUserID = actorUserID
	return nil
}

func (f *FakeRouterOrganizationService) GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error) {
	f.TotalCalls++
	f.LastOrgID = organizationID
	return f.Metrics, nil
}

func TestOrganizationAndMembershipMiddlewareChain(t *testing.T) {
	const targetUserID = "44444444-4444-4444-4444-444444444444"

	operations := []struct {
		name           string
		method         string
		path           string
		body           string
		action         string // empty when OrganizationAuthMiddleware is not applicable
		expectedStatus int
	}{
		{
			name:           "create organization",
			method:         http.MethodPost,
			path:           "/organizations",
			body:           `{"name":"Acme","slug":"acme"}`,
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "list my organizations",
			method:         http.MethodGet,
			path:           "/organizations",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "get organization",
			method:         http.MethodGet,
			path:           "/organizations/" + testOrgID,
			action:         "read",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "update organization",
			method:         http.MethodPut,
			path:           "/organizations/" + testOrgID,
			body:           `{"name":"Acme Updated"}`,
			action:         "update",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "delete organization",
			method:         http.MethodDelete,
			path:           "/organizations/" + testOrgID,
			action:         "delete",
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "list members",
			method:         http.MethodGet,
			path:           "/organizations/" + testOrgID + "/members",
			action:         "read",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "get member",
			method:         http.MethodGet,
			path:           "/organizations/" + testOrgID + "/members/" + targetUserID,
			action:         "read",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "update member role",
			method:         http.MethodPut,
			path:           "/organizations/" + testOrgID + "/members/" + targetUserID + "/role",
			body:           `{"role":"admin"}`,
			action:         "update",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "remove member",
			method:         http.MethodDelete,
			path:           "/organizations/" + testOrgID + "/members/" + targetUserID,
			action:         "delete",
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "leave organization",
			method:         http.MethodDelete,
			path:           "/organizations/" + testOrgID + "/members/me",
			action:         "read",
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "get dashboard metrics",
			method:         http.MethodGet,
			path:           "/organizations/" + testOrgID + "/dashboard/metrics",
			action:         "read",
			expectedStatus: http.StatusOK,
		},
	}

	sampleOrg := &repository.Organization{
		ID:   pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		Name: "Acme",
		Slug: "acme",
	}
	sampleMember := &repository.OrganizationMember{
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		UserID:         pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
		Email:          "member@example.com",
		FullName:       "Member",
		Role:           "admin",
	}

	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			cases := []struct {
				name          string
				token         string
				authorizerErr error
				wantStatus    int
				wantAuthCalls int
				wantSvcCalls  int
			}{
				{name: "missing JWT", wantStatus: http.StatusUnauthorized},
				{name: "invalid JWT", token: "invalid", wantStatus: http.StatusUnauthorized},
				{name: "success", token: "valid", wantStatus: op.expectedStatus, wantSvcCalls: 1},
			}
			if op.action != "" {
				cases[2].wantAuthCalls = 1
				cases = append(cases,
					struct {
						name          string
						token         string
						authorizerErr error
						wantStatus    int
						wantAuthCalls int
						wantSvcCalls  int
					}{name: "forbidden", token: "valid", authorizerErr: service.ErrInsufficientPermissions, wantStatus: http.StatusForbidden, wantAuthCalls: 1},
				)
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fakeAuth := &FakeOrganizationAuthorizer{Err: tc.authorizerErr}
					fakeOrgSvc := &FakeRouterOrganizationService{
						Org:     sampleOrg,
						Orgs:    []repository.Organization{*sampleOrg},
						Member:  sampleMember,
						Members: []repository.OrganizationMember{*sampleMember},
						Metrics: &repository.OrganizationDashboardMetrics{},
					}

					r := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						handler.NewOrganizationHandler(fakeOrgSvc),
						&handler.InvitationHandler{},
						handler.NewProjectHandler(&FakeProjectService{}),
						&handler.TaskHandler{},
						&handler.CommentHandler{},
						&handler.ActivityHandler{},
						fakeAuth,
						testJWTSecret,
					)

					req := httptest.NewRequest(op.method, op.path, strings.NewReader(op.body))
					if op.body != "" {
						req.Header.Set("Content-Type", "application/json")
					}
					if tc.token == "valid" {
						tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+tok)
					} else if tc.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid")
					}

					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)

					if rec.Code != tc.wantStatus {
						t.Fatalf("expected %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
					}
					if fakeAuth.CallCount != tc.wantAuthCalls {
						t.Fatalf("expected %d auth calls, got %d", tc.wantAuthCalls, fakeAuth.CallCount)
					}
					if tc.wantAuthCalls == 1 && fakeAuth.Action != op.action {
						t.Errorf("expected action %q, got %q", op.action, fakeAuth.Action)
					}
					if fakeOrgSvc.TotalCalls != tc.wantSvcCalls {
						t.Fatalf("expected %d service calls, got %d", tc.wantSvcCalls, fakeOrgSvc.TotalCalls)
					}
				})
			}
		})
	}
}

type FakeRouterInvitationService struct {
	InviteResult *service.InviteMemberResult
	ListResult   []repository.OrganizationInvitation
	AcceptResult *repository.OrganizationMember
	TotalCalls   int
}

func (f *FakeRouterInvitationService) InviteMember(ctx context.Context, actorUserID, organizationID, email, role string) (*service.InviteMemberResult, error) {
	f.TotalCalls++
	return f.InviteResult, nil
}

func (f *FakeRouterInvitationService) ListInvitations(ctx context.Context, actorUserID, organizationID string) ([]repository.OrganizationInvitation, error) {
	f.TotalCalls++
	return f.ListResult, nil
}

func (f *FakeRouterInvitationService) RevokeInvitation(ctx context.Context, actorUserID, organizationID, invitationID string) error {
	f.TotalCalls++
	return nil
}

func (f *FakeRouterInvitationService) AcceptInvitation(ctx context.Context, actorUserID, rawToken string) (*repository.OrganizationMember, error) {
	f.TotalCalls++
	return f.AcceptResult, nil
}

func (f *FakeRouterInvitationService) GetInvitationByToken(ctx context.Context, rawToken string) (*repository.OrganizationInvitation, error) {
	f.TotalCalls++
	return nil, nil
}

func TestInvitationMiddlewareChain(t *testing.T) {
	const invID = "55555555-5555-5555-5555-555555555555"

	operations := []struct {
		name           string
		method         string
		path           string
		body           string
		action         string
		expectedStatus int
	}{
		{
			name:           "invite member",
			method:         http.MethodPost,
			path:           "/organizations/" + testOrgID + "/invitations",
			body:           `{"email":"new@example.com","role":"member"}`,
			action:         "create",
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "list invitations",
			method:         http.MethodGet,
			path:           "/organizations/" + testOrgID + "/invitations",
			action:         "read",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "revoke invitation",
			method:         http.MethodDelete,
			path:           "/organizations/" + testOrgID + "/invitations/" + invID,
			action:         "delete",
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "accept invitation",
			method:         http.MethodPost,
			path:           "/invitations/accept",
			body:           `{"token":"raw-token"}`,
			expectedStatus: http.StatusOK,
		},
	}

	sampleInv := repository.OrganizationInvitation{
		ID:             pgtype.UUID{Bytes: [16]byte{0x55}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		Email:          "new@example.com",
		Role:           "member",
	}
	sampleMember := &repository.OrganizationMember{
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		UserID:         pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
		Email:          "new@example.com",
		FullName:       "New User",
		Role:           "member",
	}

	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			type authCase struct {
				name          string
				token         string
				authorizerErr error
				wantStatus    int
				wantAuthCalls int
				wantSvcCalls  int
			}
			cases := []authCase{
				{name: "missing JWT", wantStatus: http.StatusUnauthorized},
				{name: "invalid JWT", token: "invalid", wantStatus: http.StatusUnauthorized},
				{name: "success", token: "valid", wantStatus: op.expectedStatus, wantSvcCalls: 1},
			}
			if op.action != "" {
				cases[2].wantAuthCalls = 1
				cases = append(cases, authCase{
					name:          "forbidden",
					token:         "valid",
					authorizerErr: service.ErrInsufficientPermissions,
					wantStatus:    http.StatusForbidden,
					wantAuthCalls: 1,
				})
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fakeAuth := &FakeOrganizationAuthorizer{Err: tc.authorizerErr}
					fakeInvSvc := &FakeRouterInvitationService{
						InviteResult: &service.InviteMemberResult{
							Invitation:     &sampleInv,
							RawToken:       "raw-token",
							DeliveryStatus: "deferred",
						},
						ListResult:   []repository.OrganizationInvitation{sampleInv},
						AcceptResult: sampleMember,
					}

					r := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						&handler.OrganizationHandler{},
						handler.NewInvitationHandler(fakeInvSvc),
						handler.NewProjectHandler(&FakeProjectService{}),
						&handler.TaskHandler{},
						&handler.CommentHandler{},
						&handler.ActivityHandler{},
						fakeAuth,
						testJWTSecret,
					)

					req := httptest.NewRequest(op.method, op.path, strings.NewReader(op.body))
					if op.body != "" {
						req.Header.Set("Content-Type", "application/json")
					}
					if tc.token == "valid" {
						tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+tok)
					} else if tc.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid")
					}

					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)

					if rec.Code != tc.wantStatus {
						t.Fatalf("expected %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
					}
					if fakeAuth.CallCount != tc.wantAuthCalls {
						t.Fatalf("expected %d auth calls, got %d", tc.wantAuthCalls, fakeAuth.CallCount)
					}
					if tc.wantAuthCalls == 1 && fakeAuth.Action != op.action {
						t.Errorf("expected action %q, got %q", op.action, fakeAuth.Action)
					}
					if fakeInvSvc.TotalCalls != tc.wantSvcCalls {
						t.Fatalf("expected %d service calls, got %d", tc.wantSvcCalls, fakeInvSvc.TotalCalls)
					}
				})
			}
		})
	}
}

type FakeRouterCommentService struct {
	Comment    *repository.TaskComment
	ListResult *service.CommentListResult
	TotalCalls int
}

func (f *FakeRouterCommentService) CreateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, content string) (*repository.TaskComment, error) {
	f.TotalCalls++
	return f.Comment, nil
}

func (f *FakeRouterCommentService) ListComments(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.CommentListResult, error) {
	f.TotalCalls++
	return f.ListResult, nil
}

func (f *FakeRouterCommentService) UpdateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID, content string) (*repository.TaskComment, error) {
	f.TotalCalls++
	return f.Comment, nil
}

func (f *FakeRouterCommentService) DeleteComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID string) error {
	f.TotalCalls++
	return nil
}

func TestCommentMiddlewareChain(t *testing.T) {
	const (
		projID    = "22222222-2222-2222-2222-222222222222"
		taskID    = "33333333-3333-3333-3333-333333333333"
		commentID = "66666666-6666-6666-6666-666666666666"
	)

	base := "/organizations/" + testOrgID + "/projects/" + projID + "/tasks/" + taskID + "/comments"

	operations := []struct {
		name           string
		method         string
		path           string
		body           string
		action         string
		expectedStatus int
	}{
		{name: "create comment", method: http.MethodPost, path: base, body: `{"content":"Hello"}`, action: "create", expectedStatus: http.StatusCreated},
		{name: "list comments", method: http.MethodGet, path: base, action: "read", expectedStatus: http.StatusOK},
		{name: "update comment", method: http.MethodPut, path: base + "/" + commentID, body: `{"content":"Updated"}`, action: "update", expectedStatus: http.StatusOK},
		{name: "delete comment", method: http.MethodDelete, path: base + "/" + commentID, action: "update", expectedStatus: http.StatusNoContent},
	}

	sampleComment := repository.TaskComment{
		ID:             pgtype.UUID{Bytes: [16]byte{0x66}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		TaskID:         pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
		UserID:         pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
		AuthorName:     "Author",
		Content:        "Hello",
	}

	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			cases := []struct {
				name          string
				token         string
				authorizerErr error
				wantStatus    int
				wantAuthCalls int
				wantSvcCalls  int
			}{
				{name: "missing JWT", wantStatus: http.StatusUnauthorized},
				{name: "invalid JWT", token: "invalid", wantStatus: http.StatusUnauthorized},
				{name: "forbidden", token: "valid", authorizerErr: service.ErrInsufficientPermissions, wantStatus: http.StatusForbidden, wantAuthCalls: 1},
				{name: "success", token: "valid", wantStatus: op.expectedStatus, wantAuthCalls: 1, wantSvcCalls: 1},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fakeAuth := &FakeOrganizationAuthorizer{Err: tc.authorizerErr}
					fakeSvc := &FakeRouterCommentService{
						Comment: &sampleComment,
						ListResult: &service.CommentListResult{
							Comments: []repository.TaskComment{sampleComment},
							Limit:    20,
							Total:    1,
						},
					}

					r := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						&handler.OrganizationHandler{},
						&handler.InvitationHandler{},
						handler.NewProjectHandler(&FakeProjectService{}),
						&handler.TaskHandler{},
						handler.NewCommentHandler(fakeSvc),
						&handler.ActivityHandler{},
						fakeAuth,
						testJWTSecret,
					)

					req := httptest.NewRequest(op.method, op.path, strings.NewReader(op.body))
					if op.body != "" {
						req.Header.Set("Content-Type", "application/json")
					}
					if tc.token == "valid" {
						tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+tok)
					} else if tc.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid")
					}

					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)

					if rec.Code != tc.wantStatus {
						t.Fatalf("expected %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
					}
					if fakeAuth.CallCount != tc.wantAuthCalls {
						t.Fatalf("expected %d auth calls, got %d", tc.wantAuthCalls, fakeAuth.CallCount)
					}
					if tc.wantAuthCalls == 1 && fakeAuth.Action != op.action {
						t.Errorf("expected action %q, got %q", op.action, fakeAuth.Action)
					}
					if fakeSvc.TotalCalls != tc.wantSvcCalls {
						t.Fatalf("expected %d service calls, got %d", tc.wantSvcCalls, fakeSvc.TotalCalls)
					}
				})
			}
		})
	}
}

type FakeRouterActivityService struct {
	Result     *service.ActivityListResult
	TotalCalls int
}

func (f *FakeRouterActivityService) ListOrganizationActivities(ctx context.Context, input service.ListActivitiesInput) (*service.ActivityListResult, error) {
	f.TotalCalls++
	return f.Result, nil
}

func (f *FakeRouterActivityService) ListProjectActivities(ctx context.Context, organizationID, projectID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error) {
	f.TotalCalls++
	return f.Result, nil
}

func (f *FakeRouterActivityService) ListTaskActivities(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error) {
	f.TotalCalls++
	return f.Result, nil
}

func TestActivityMiddlewareChain(t *testing.T) {
	const (
		projID = "22222222-2222-2222-2222-222222222222"
		taskID = "33333333-3333-3333-3333-333333333333"
	)

	paths := []struct {
		name string
		path string
	}{
		{"list organization activities", "/organizations/" + testOrgID + "/activities"},
		{"list project activities", "/organizations/" + testOrgID + "/projects/" + projID + "/activities"},
		{"list task activities", "/organizations/" + testOrgID + "/projects/" + projID + "/tasks/" + taskID + "/activities"},
	}

	sampleAct := repository.OrganizationActivity{
		ID:             pgtype.UUID{Bytes: [16]byte{0x77}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
		EntityType:     "task",
		EntityID:       pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
		Action:         "task.created",
		Metadata:       []byte(`{}`),
	}

	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			cases := []struct {
				name          string
				token         string
				authorizerErr error
				wantStatus    int
				wantAuthCalls int
				wantSvcCalls  int
			}{
				{name: "missing JWT", wantStatus: http.StatusUnauthorized},
				{name: "invalid JWT", token: "invalid", wantStatus: http.StatusUnauthorized},
				{name: "forbidden", token: "valid", authorizerErr: service.ErrInsufficientPermissions, wantStatus: http.StatusForbidden, wantAuthCalls: 1},
				{name: "success", token: "valid", wantStatus: http.StatusOK, wantAuthCalls: 1, wantSvcCalls: 1},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fakeAuth := &FakeOrganizationAuthorizer{Err: tc.authorizerErr}
					fakeSvc := &FakeRouterActivityService{
						Result: &service.ActivityListResult{
							Activities: []repository.OrganizationActivity{sampleAct},
							Limit:      20,
							Total:      1,
						},
					}

					r := server.NewRouter(
						&FakePinger{},
						&handler.AuthHandler{},
						&handler.OrganizationHandler{},
						&handler.InvitationHandler{},
						handler.NewProjectHandler(&FakeProjectService{}),
						&handler.TaskHandler{},
						&handler.CommentHandler{},
						handler.NewActivityHandler(fakeSvc),
						fakeAuth,
						testJWTSecret,
					)

					req := httptest.NewRequest(http.MethodGet, p.path, nil)
					if tc.token == "valid" {
						tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+tok)
					} else if tc.token == "invalid" {
						req.Header.Set("Authorization", "Bearer invalid")
					}

					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)

					if rec.Code != tc.wantStatus {
						t.Fatalf("expected %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
					}
					if fakeAuth.CallCount != tc.wantAuthCalls {
						t.Fatalf("expected %d auth calls, got %d", tc.wantAuthCalls, fakeAuth.CallCount)
					}
					if tc.wantAuthCalls == 1 && fakeAuth.Action != "read" {
						t.Errorf("expected read action, got %q", fakeAuth.Action)
					}
					if fakeSvc.TotalCalls != tc.wantSvcCalls {
						t.Fatalf("expected %d service calls, got %d", tc.wantSvcCalls, fakeSvc.TotalCalls)
					}
				})
			}
		})
	}
}

type FakeRouterUserService struct {
	User         *repository.User
	Tokens       *service.AuthTokens
	LoginCalls   int
	RefreshCalls int
	LogoutCalls  int
	ProfileCalls int
	UpdateCalls  int
	PassCalls    int
}

func (f *FakeRouterUserService) RegisterUser(ctx context.Context, email, password, fullName string) (*repository.User, error) {
	return f.User, nil
}

func (f *FakeRouterUserService) LoginWithTokens(ctx context.Context, email, password string) (*service.AuthTokens, error) {
	f.LoginCalls++
	return f.Tokens, nil
}

func (f *FakeRouterUserService) RefreshTokens(ctx context.Context, rawRefreshToken string) (*service.AuthTokens, error) {
	f.RefreshCalls++
	return f.Tokens, nil
}

func (f *FakeRouterUserService) Logout(ctx context.Context, rawRefreshToken string) error {
	f.LogoutCalls++
	return nil
}

func (f *FakeRouterUserService) GetProfile(ctx context.Context, userID string) (*repository.User, error) {
	f.ProfileCalls++
	return f.User, nil
}

func (f *FakeRouterUserService) UpdateProfile(ctx context.Context, userID, fullName string) (*repository.User, error) {
	f.UpdateCalls++
	return f.User, nil
}

func (f *FakeRouterUserService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	f.PassCalls++
	return nil
}

func (f *FakeRouterUserService) RequestPasswordReset(ctx context.Context, email string) error {
	return nil
}

func (f *FakeRouterUserService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	return nil
}

func TestAuthAndProfileMiddlewareChain(t *testing.T) {
	fakeUserSvc := &FakeRouterUserService{
		User: &repository.User{
			ID:       pgtype.UUID{Bytes: [16]byte{0x3b}, Valid: true},
			Email:    "user@example.com",
			FullName: "User",
		},
		Tokens: &service.AuthTokens{
			AccessToken:  "access",
			RefreshToken: "refresh",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
	}

	r := server.NewRouter(
		&FakePinger{},
		handler.NewAuthHandler(fakeUserSvc),
		&handler.OrganizationHandler{},
		&handler.InvitationHandler{},
		handler.NewProjectHandler(&FakeProjectService{}),
		&handler.TaskHandler{},
		&handler.CommentHandler{},
		&handler.ActivityHandler{},
		&FakeOrganizationAuthorizer{},
		testJWTSecret,
	)

	tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
	if err != nil {
		t.Fatal(err)
	}

	// Public auth routes succeed without JWT
	for _, tc := range []struct {
		path   string
		body   string
		status int
	}{
		{"/auth/login", `{"email":"user@example.com","password":"password123"}`, http.StatusOK},
		{"/auth/refresh", `{"refresh_token":"refresh"}`, http.StatusOK},
		{"/auth/logout", `{"refresh_token":"refresh"}`, http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s: expected %d, got %d (%s)", tc.path, tc.status, rec.Code, rec.Body.String())
		}
	}

	// Protected profile routes reject missing/invalid JWT and succeed with valid JWT
	for _, tc := range []struct {
		method string
		path   string
		body   string
		status int
	}{
		{http.MethodGet, "/profile", "", http.StatusOK},
		{http.MethodPut, "/profile", `{"full_name":"Updated"}`, http.StatusOK},
		{http.MethodPut, "/profile/password", `{"current_password":"old","new_password":"newPassword123"}`, http.StatusNoContent},
	} {
		reqNoAuth := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		recNoAuth := httptest.NewRecorder()
		r.ServeHTTP(recNoAuth, reqNoAuth)
		if recNoAuth.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without JWT: expected 401, got %d", tc.method, tc.path, recNoAuth.Code)
		}

		reqAuth := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		reqAuth.Header.Set("Authorization", "Bearer "+tok)
		recAuth := httptest.NewRecorder()
		r.ServeHTTP(recAuth, reqAuth)
		if recAuth.Code != tc.status {
			t.Fatalf("%s %s with JWT: expected %d, got %d (%s)", tc.method, tc.path, tc.status, recAuth.Code, recAuth.Body.String())
		}
	}
}

func TestOrganizationTasksMiddlewareChain(t *testing.T) {
	path := "/organizations/" + testOrgID + "/tasks"
	sampleTask := repository.OrganizationTask{
		Task: repository.Task{
			ID:             pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
			OrganizationID: pgtype.UUID{Bytes: [16]byte{0x67}, Valid: true},
			ProjectID:      pgtype.UUID{Bytes: [16]byte{0x22}, Valid: true},
			Title:          "Aggregated Task",
			Status:         "todo",
			Priority:       "medium",
		},
		Project: repository.TaskProjectSummary{
			ID:   pgtype.UUID{Bytes: [16]byte{0x22}, Valid: true},
			Name: "Main Project",
		},
	}

	cases := []struct {
		name          string
		token         string
		authorizerErr error
		wantStatus    int
		wantAuthCalls int
		wantSvcCalls  int
	}{
		{name: "missing JWT", wantStatus: http.StatusUnauthorized},
		{name: "invalid JWT", token: "invalid", wantStatus: http.StatusUnauthorized},
		{name: "not a member", token: "valid", authorizerErr: service.ErrMembershipNotFound, wantStatus: http.StatusForbidden, wantAuthCalls: 1},
		{name: "insufficient permissions", token: "valid", authorizerErr: service.ErrInsufficientPermissions, wantStatus: http.StatusForbidden, wantAuthCalls: 1},
		{name: "success", token: "valid", wantStatus: http.StatusOK, wantAuthCalls: 1, wantSvcCalls: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeAuth := &FakeOrganizationAuthorizer{Err: tc.authorizerErr}
			fakeTaskSvc := &FakeTaskService{
				ListOrgResult: &service.OrganizationTaskListResult{
					Tasks: []repository.OrganizationTask{sampleTask},
					Limit: 20,
					Total: 1,
				},
			}

			r := server.NewRouter(
				&FakePinger{},
				&handler.AuthHandler{},
				&handler.OrganizationHandler{},
				&handler.InvitationHandler{},
				handler.NewProjectHandler(&FakeProjectService{}),
				handler.NewTaskHandler(fakeTaskSvc),
				&handler.CommentHandler{},
				&handler.ActivityHandler{},
				fakeAuth,
				testJWTSecret,
			)

			req := httptest.NewRequest(http.MethodGet, path, nil)
			if tc.token == "valid" {
				tok, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+tok)
			} else if tc.token == "invalid" {
				req.Header.Set("Authorization", "Bearer invalid")
			}

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if fakeAuth.CallCount != tc.wantAuthCalls {
				t.Fatalf("expected %d auth calls, got %d", tc.wantAuthCalls, fakeAuth.CallCount)
			}
			if tc.wantAuthCalls == 1 && fakeAuth.Action != "read" {
				t.Errorf("expected read action, got %q", fakeAuth.Action)
			}
			if fakeTaskSvc.TotalCalls != tc.wantSvcCalls {
				t.Fatalf("expected %d service calls, got %d", tc.wantSvcCalls, fakeTaskSvc.TotalCalls)
			}
		})
	}
}

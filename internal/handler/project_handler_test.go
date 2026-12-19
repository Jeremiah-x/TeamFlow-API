package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

// -----------------------------------------------------------------------------
// Fake project service
// -----------------------------------------------------------------------------

type FakeProjectService struct {
	CreateProjectResult  *repository.Project
	CreateProjectErr     error
	CreateProjectCalls   int
	CreateOrganizationID string
	CreateName           string
	CreateDescription    string

	GetProjectResult  *repository.Project
	GetProjectErr     error
	GetProjectCalls   int
	GetOrganizationID string
	GetProjectID      string

	ListProjectsResult []repository.Project
	ListProjectsErr    error
	ListProjectsCalls  int
	ListOrganizationID string

	UpdateProjectResult  *repository.Project
	UpdateProjectErr     error
	UpdateProjectCalls   int
	UpdateOrganizationID string
	UpdateProjectID      string
	UpdateName           string
	UpdateDescription    string

	DeleteProjectErr     error
	DeleteProjectCalls   int
	DeleteOrganizationID string
	DeleteProjectID      string
}

func (f *FakeProjectService) CreateProject(
	ctx context.Context,
	organizationID, name, description string,
) (*repository.Project, error) {
	f.CreateProjectCalls++
	f.CreateOrganizationID = organizationID
	f.CreateName = name
	f.CreateDescription = description

	return f.CreateProjectResult, f.CreateProjectErr
}

func (f *FakeProjectService) GetProjectByID(
	ctx context.Context,
	organizationID, projectID string,
) (*repository.Project, error) {
	f.GetProjectCalls++
	f.GetOrganizationID = organizationID
	f.GetProjectID = projectID

	return f.GetProjectResult, f.GetProjectErr
}

func (f *FakeProjectService) ListProjects(
	ctx context.Context,
	organizationID string,
) ([]repository.Project, error) {
	f.ListProjectsCalls++
	f.ListOrganizationID = organizationID

	return f.ListProjectsResult, f.ListProjectsErr
}

func (f *FakeProjectService) UpdateProject(
	ctx context.Context,
	organizationID, projectID, name, description string,
) (*repository.Project, error) {
	f.UpdateProjectCalls++
	f.UpdateOrganizationID = organizationID
	f.UpdateProjectID = projectID
	f.UpdateName = name
	f.UpdateDescription = description

	return f.UpdateProjectResult, f.UpdateProjectErr
}

func (f *FakeProjectService) DeleteProject(
	ctx context.Context,
	organizationID, projectID string,
) error {
	f.DeleteProjectCalls++
	f.DeleteOrganizationID = organizationID
	f.DeleteProjectID = projectID

	return f.DeleteProjectErr
}

// -----------------------------------------------------------------------------
// Test helpers
// -----------------------------------------------------------------------------

const (
	testOrganizationID = "11111111-1111-1111-1111-111111111111"
	testProjectID      = "22222222-2222-2222-2222-222222222222"
)

func newTestProject() *repository.Project {
	createdAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)

	return &repository.Project{
		ID: pgtype.UUID{
			Bytes: [16]byte{
				0x22, 0x22, 0x22, 0x22,
				0x22, 0x22, 0x11, 0x11,
				0x11, 0x11, 0x11, 0x11,
				0x11, 0x11, 0x11, 0x11,
			},
			Valid: true,
		},
		OrganizationID: pgtype.UUID{
			Bytes: [16]byte{
				0x11, 0x11, 0x11, 0x11,
				0x11, 0x11, 0x11, 0x11,
				0x11, 0x11, 0x11, 0x11,
				0x11, 0x11, 0x11, 0x11,
			},
			Valid: true,
		},
		Name:        "TeamFlow API",
		Description: "Backend project management API",
		CreatedAt: pgtype.Timestamptz{
			Time:  createdAt,
			Valid: true,
		},
		UpdatedAt: pgtype.Timestamptz{
			Time:  updatedAt,
			Valid: true,
		},
	}
}

func newProjectRouter(projectService *FakeProjectService) http.Handler {
	projectHandler := handler.NewProjectHandler(projectService)

	r := chi.NewRouter()

	r.Post("/organizations/{organization_id}/projects", projectHandler.CreateProject)
	r.Get("/organizations/{organization_id}/projects", projectHandler.ListProjects)
	r.Get(
		"/organizations/{organization_id}/projects/{project_id}",
		projectHandler.GetProjectByID,
	)

	r.Put(
		"/organizations/{organization_id}/projects/{project_id}",
		projectHandler.UpdateProject,
	)

	r.Delete(
		"/organizations/{organization_id}/projects/{project_id}",
		projectHandler.DeleteProject,
	)

	return r
}

func executeRequest(
	router http.Handler,
	method, path, body string,
) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func decodeProjectResponse(
	t *testing.T,
	rec *httptest.ResponseRecorder,
) handler.ProjectResponse {
	t.Helper()

	var response handler.ProjectResponse

	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to decode project response: %v", err)
	}

	return response
}

func decodeProjectError(
	t *testing.T,
	rec *httptest.ResponseRecorder,
) handler.ProjectErrorResponse {
	t.Helper()

	var response handler.ProjectErrorResponse

	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to decode error response: %v", err)
	}

	return response
}

func assertJSONContentType(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()

	contentType := rec.Header().Get("Content-Type")

	if contentType != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", contentType)
	}
}

// -----------------------------------------------------------------------------
// CreateProject tests
// -----------------------------------------------------------------------------

func TestCreateProject(t *testing.T) {
	project := newTestProject()

	tests := []struct {
		name           string
		body           string
		serviceErr     error
		serviceResult  *repository.Project
		expectedStatus int
		expectedError  string
		expectedCalls  int
		expectedName   string
		expectedDesc   string
	}{
		{
			name:           "successfully creates project",
			body:           `{"name":"TeamFlow API","description":"Backend project management API"}`,
			serviceResult:  project,
			expectedStatus: http.StatusCreated,
			expectedCalls:  1,
			expectedName:   "TeamFlow API",
			expectedDesc:   "Backend project management API",
		},
		{
			name:           "creates project with empty description",
			body:           `{"name":"TeamFlow API","description":""}`,
			serviceResult:  project,
			expectedStatus: http.StatusCreated,
			expectedCalls:  1,
			expectedName:   "TeamFlow API",
			expectedDesc:   "",
		},
		{
			name:           "rejects malformed JSON",
			body:           `{"name":`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects empty request body",
			body:           "",
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects unknown JSON fields",
			body:           `{"name":"TeamFlow","description":"API","unknown":"value"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects multiple JSON values",
			body:           `{"name":"TeamFlow"} {"name":"Another project"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "request body must contain a single JSON object",
			expectedCalls:  0,
		},
		{
			name:           "rejects oversized request body",
			body:           `{"name":"` + strings.Repeat("a", 1<<20) + `"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects invalid project name",
			body:           `{"name":"","description":"API"}`,
			serviceErr:     service.ErrInvalidProjectName,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "project name is required",
			expectedCalls:  1,
			expectedName:   "",
			expectedDesc:   "API",
		},
		{
			name:           "rejects invalid organization ID",
			body:           `{"name":"TeamFlow"}`,
			serviceErr:     service.ErrInvalidOrganizationID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid organization ID",
			expectedCalls:  1,
			expectedName:   "TeamFlow",
			expectedDesc:   "",
		},
		{
			name:           "rejects duplicate project name",
			body:           `{"name":"TeamFlow"}`,
			serviceErr:     service.ErrProjectAlreadyExists,
			expectedStatus: http.StatusConflict,
			expectedError:  "a project with this name already exists",
			expectedCalls:  1,
			expectedName:   "TeamFlow",
			expectedDesc:   "",
		},
		{
			name:           "handles unexpected service error",
			body:           `{"name":"TeamFlow"}`,
			serviceErr:     errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to create project",
			expectedCalls:  1,
			expectedName:   "TeamFlow",
			expectedDesc:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeService := &FakeProjectService{
				CreateProjectResult: tt.serviceResult,
				CreateProjectErr:    tt.serviceErr,
			}

			router := newProjectRouter(fakeService)

			rec := executeRequest(
				router,
				http.MethodPost,
				"/organizations/"+testOrganizationID+"/projects",
				tt.body,
			)

			if rec.Code != tt.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d. Body: %s",
					tt.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			assertJSONContentType(t, rec)

			if fakeService.CreateProjectCalls != tt.expectedCalls {
				t.Errorf(
					"expected %d service calls, got %d",
					tt.expectedCalls,
					fakeService.CreateProjectCalls,
				)
			}

			if tt.expectedCalls > 0 {
				if fakeService.CreateOrganizationID != testOrganizationID {
					t.Errorf(
						"expected organization ID %q, got %q",
						testOrganizationID,
						fakeService.CreateOrganizationID,
					)
				}

				if fakeService.CreateName != tt.expectedName {
					t.Errorf(
						"expected project name %q, got %q",
						tt.expectedName,
						fakeService.CreateName,
					)
				}

				if fakeService.CreateDescription != tt.expectedDesc {
					t.Errorf(
						"expected description %q, got %q",
						tt.expectedDesc,
						fakeService.CreateDescription,
					)
				}
			}

			if tt.expectedError != "" {
				response := decodeProjectError(t, rec)

				if response.Error != tt.expectedError {
					t.Errorf(
						"expected error %q, got %q",
						tt.expectedError,
						response.Error,
					)
				}

				return
			}

			response := decodeProjectResponse(t, rec)

			if response.ID != project.ID.String() {
				t.Errorf("unexpected project ID: %q", response.ID)
			}

			if response.OrganizationID != project.OrganizationID.String() {
				t.Errorf("unexpected organization ID: %q", response.OrganizationID)
			}

			if response.Name != project.Name {
				t.Errorf("expected name %q, got %q", project.Name, response.Name)
			}

			if response.Description != project.Description {
				t.Errorf(
					"expected description %q, got %q",
					project.Description,
					response.Description,
				)
			}

			if !response.CreatedAt.Equal(project.CreatedAt.Time) {
				t.Errorf("unexpected created_at: %v", response.CreatedAt)
			}

			if !response.UpdatedAt.Equal(project.UpdatedAt.Time) {
				t.Errorf("unexpected updated_at: %v", response.UpdatedAt)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// GetProjectByID tests
// -----------------------------------------------------------------------------

func TestGetProjectByID(t *testing.T) {
	project := newTestProject()

	tests := []struct {
		name           string
		serviceErr     error
		expectedStatus int
		expectedError  string
	}{
		{
			name:           "successfully retrieves project",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "rejects invalid organization ID",
			serviceErr:     service.ErrInvalidOrganizationID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid organization ID",
		},
		{
			name:           "rejects invalid project ID",
			serviceErr:     service.ErrInvalidProjectID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid project ID",
		},
		{
			name:           "returns not found when project does not exist",
			serviceErr:     service.ErrProjectNotFound,
			expectedStatus: http.StatusNotFound,
			expectedError:  "project not found",
		},
		{
			name:           "handles unexpected service error",
			serviceErr:     errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to retrieve project",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeService := &FakeProjectService{
				GetProjectResult: project,
				GetProjectErr:    tt.serviceErr,
			}

			router := newProjectRouter(fakeService)

			rec := executeRequest(
				router,
				http.MethodGet,
				"/organizations/"+testOrganizationID+"/projects/"+testProjectID,
				"",
			)

			if rec.Code != tt.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d. Body: %s",
					tt.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			assertJSONContentType(t, rec)

			if fakeService.GetProjectCalls != 1 {
				t.Fatalf(
					"expected 1 service call, got %d",
					fakeService.GetProjectCalls,
				)
			}

			if fakeService.GetOrganizationID != testOrganizationID {
				t.Errorf(
					"expected organization ID %q, got %q",
					testOrganizationID,
					fakeService.GetOrganizationID,
				)
			}

			if fakeService.GetProjectID != testProjectID {
				t.Errorf(
					"expected project ID %q, got %q",
					testProjectID,
					fakeService.GetProjectID,
				)
			}

			if tt.expectedError != "" {
				response := decodeProjectError(t, rec)

				if response.Error != tt.expectedError {
					t.Errorf(
						"expected error %q, got %q",
						tt.expectedError,
						response.Error,
					)
				}

				return
			}

			response := decodeProjectResponse(t, rec)

			if response.ID != project.ID.String() {
				t.Errorf("unexpected project ID: %q", response.ID)
			}

			if response.OrganizationID != project.OrganizationID.String() {
				t.Errorf("unexpected organization ID: %q", response.OrganizationID)
			}

			if response.Name != project.Name {
				t.Errorf("expected name %q, got %q", project.Name, response.Name)
			}

			if response.Description != project.Description {
				t.Errorf("expected description %q, got %q", project.Description, response.Description)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// ListProjects tests
// -----------------------------------------------------------------------------

func TestListProjects(t *testing.T) {
	project1 := newTestProject()

	project2 := newTestProject()
	project2.Name = "Another project"
	project2.Description = "A second project"

	tests := []struct {
		name           string
		projects       []repository.Project
		serviceErr     error
		expectedStatus int
		expectedError  string
		expectedCount  int
	}{
		{
			name:           "successfully lists projects",
			projects:       []repository.Project{*project1, *project2},
			expectedStatus: http.StatusOK,
			expectedCount:  2,
		},
		{
			name:           "returns empty array when no projects exist",
			projects:       []repository.Project{},
			expectedStatus: http.StatusOK,
			expectedCount:  0,
		},
		{
			name:           "handles nil service result as empty array",
			projects:       nil,
			expectedStatus: http.StatusOK,
			expectedCount:  0,
		},
		{
			name:           "rejects invalid organization ID",
			serviceErr:     service.ErrInvalidOrganizationID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid organization ID",
		},
		{
			name:           "handles unexpected service error",
			serviceErr:     errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to retrieve projects",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeService := &FakeProjectService{
				ListProjectsResult: tt.projects,
				ListProjectsErr:    tt.serviceErr,
			}

			router := newProjectRouter(fakeService)

			rec := executeRequest(
				router,
				http.MethodGet,
				"/organizations/"+testOrganizationID+"/projects",
				"",
			)

			if rec.Code != tt.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d. Body: %s",
					tt.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			assertJSONContentType(t, rec)

			if fakeService.ListProjectsCalls != 1 {
				t.Fatalf(
					"expected 1 service call, got %d",
					fakeService.ListProjectsCalls,
				)
			}

			if fakeService.ListOrganizationID != testOrganizationID {
				t.Errorf(
					"expected organization ID %q, got %q",
					testOrganizationID,
					fakeService.ListOrganizationID,
				)
			}

			if tt.expectedError != "" {
				response := decodeProjectError(t, rec)

				if response.Error != tt.expectedError {
					t.Errorf(
						"expected error %q, got %q",
						tt.expectedError,
						response.Error,
					)
				}

				return
			}

			var responses []handler.ProjectResponse

			if err := json.Unmarshal(rec.Body.Bytes(), &responses); err != nil {
				t.Fatalf("failed to decode project list: %v", err)
			}

			if responses == nil {
				t.Fatal("expected a non-nil JSON array, got nil")
			}

			if len(responses) != tt.expectedCount {
				t.Fatalf(
					"expected %d projects, got %d",
					tt.expectedCount,
					len(responses),
				)
			}

			if tt.expectedCount == 0 {
				if !bytes.Equal(bytes.TrimSpace(rec.Body.Bytes()), []byte("[]")) {
					t.Errorf(
						"expected empty JSON array [], got %s",
						rec.Body.String(),
					)
				}

				return
			}

			if responses[0].Name != project1.Name {
				t.Errorf(
					"expected first project name %q, got %q",
					project1.Name,
					responses[0].Name,
				)
			}

			if responses[1].Name != project2.Name {
				t.Errorf(
					"expected second project name %q, got %q",
					project2.Name,
					responses[1].Name,
				)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// Response conversion tests
// -----------------------------------------------------------------------------

func TestProjectResponseConversion(t *testing.T) {
	project := newTestProject()

	// Exercise conversion through the public HTTP handler.
	fakeService := &FakeProjectService{
		GetProjectResult: project,
	}

	router := newProjectRouter(fakeService)

	rec := executeRequest(
		router,
		http.MethodGet,
		"/organizations/"+testOrganizationID+"/projects/"+testProjectID,
		"",
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	response := decodeProjectResponse(t, rec)

	expected := handler.ProjectResponse{
		ID:             project.ID.String(),
		OrganizationID: project.OrganizationID.String(),
		Name:           project.Name,
		Description:    project.Description,
		CreatedAt:      project.CreatedAt.Time,
		UpdatedAt:      project.UpdatedAt.Time,
	}

	if !reflect.DeepEqual(response, expected) {
		t.Errorf(
			"unexpected project response:\nexpected: %+v\ngot:      %+v",
			expected,
			response,
		)
	}
}

// -----------------------------------------------------------------------------
// UpdateProject tests
// -----------------------------------------------------------------------------

func TestUpdateProject(t *testing.T) {
	project := newTestProject()
	project.Name = "Updated TeamFlow"
	project.Description = "Updated backend API"

	unexpectedErr := errors.New("database connection failed")

	tests := []struct {
		name           string
		body           string
		serviceErr     error
		serviceResult  *repository.Project
		expectedStatus int
		expectedError  string
		expectedCalls  int
		expectedName   string
		expectedDesc   string
	}{
		{
			name:           "successfully updates project",
			body:           `{"name":"Updated TeamFlow","description":"Updated backend API"}`,
			serviceResult:  project,
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
			expectedDesc:   "Updated backend API",
		},
		{
			name:           "updates project with empty description",
			body:           `{"name":"Updated TeamFlow","description":""}`,
			serviceResult:  project,
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
			expectedDesc:   "",
		},
		{
			name:           "rejects malformed JSON",
			body:           `{"name":`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects empty request body",
			body:           "",
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects unknown JSON fields",
			body:           `{"name":"Updated TeamFlow","unknown":"value"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects multiple JSON values",
			body:           `{"name":"Updated TeamFlow"} {"name":"Another project"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "request body must contain a single JSON object",
		},
		{
			name:           "rejects oversized request body",
			body:           `{"name":"` + strings.Repeat("a", 1<<20) + `"}`,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid request body",
		},
		{
			name:           "rejects empty project name",
			body:           `{"name":"","description":"Updated backend API"}`,
			serviceErr:     service.ErrInvalidProjectName,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "project name is required",
			expectedCalls:  1,
			expectedName:   "",
			expectedDesc:   "Updated backend API",
		},
		{
			name:           "rejects invalid organization ID",
			body:           `{"name":"Updated TeamFlow"}`,
			serviceErr:     service.ErrInvalidOrganizationID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid organization ID",
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
		},
		{
			name:           "rejects invalid project ID",
			body:           `{"name":"Updated TeamFlow"}`,
			serviceErr:     service.ErrInvalidProjectID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid project ID",
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
		},
		{
			name:           "returns not found when project does not exist",
			body:           `{"name":"Updated TeamFlow"}`,
			serviceErr:     service.ErrProjectNotFound,
			expectedStatus: http.StatusNotFound,
			expectedError:  "project not found",
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
		},
		{
			name:           "rejects duplicate project name",
			body:           `{"name":"Updated TeamFlow"}`,
			serviceErr:     service.ErrProjectAlreadyExists,
			expectedStatus: http.StatusConflict,
			expectedError:  "a project with this name already exists",
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
		},
		{
			name:           "handles unexpected service error",
			body:           `{"name":"Updated TeamFlow"}`,
			serviceErr:     unexpectedErr,
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to update project",
			expectedCalls:  1,
			expectedName:   "Updated TeamFlow",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeService := &FakeProjectService{
				UpdateProjectResult: tt.serviceResult,
				UpdateProjectErr:    tt.serviceErr,
			}

			router := newProjectRouter(fakeService)

			rec := executeRequest(
				router,
				http.MethodPut,
				"/organizations/"+testOrganizationID+"/projects/"+testProjectID,
				tt.body,
			)

			if rec.Code != tt.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d. Body: %s",
					tt.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			if fakeService.UpdateProjectCalls != tt.expectedCalls {
				t.Fatalf(
					"expected %d service calls, got %d",
					tt.expectedCalls,
					fakeService.UpdateProjectCalls,
				)
			}

			if tt.expectedCalls > 0 {
				if fakeService.UpdateOrganizationID != testOrganizationID {
					t.Errorf(
						"expected organization ID %q, got %q",
						testOrganizationID,
						fakeService.UpdateOrganizationID,
					)
				}

				if fakeService.UpdateProjectID != testProjectID {
					t.Errorf(
						"expected project ID %q, got %q",
						testProjectID,
						fakeService.UpdateProjectID,
					)
				}

				if fakeService.UpdateName != tt.expectedName {
					t.Errorf(
						"expected project name %q, got %q",
						tt.expectedName,
						fakeService.UpdateName,
					)
				}

				if fakeService.UpdateDescription != tt.expectedDesc {
					t.Errorf(
						"expected description %q, got %q",
						tt.expectedDesc,
						fakeService.UpdateDescription,
					)
				}
			}

			if tt.expectedError != "" {
				assertJSONContentType(t, rec)

				response := decodeProjectError(t, rec)

				if response.Error != tt.expectedError {
					t.Errorf(
						"expected error %q, got %q",
						tt.expectedError,
						response.Error,
					)
				}

				return
			}

			assertJSONContentType(t, rec)

			response := decodeProjectResponse(t, rec)

			if response.ID != project.ID.String() {
				t.Errorf("unexpected project ID: %q", response.ID)
			}

			if response.OrganizationID != project.OrganizationID.String() {
				t.Errorf("unexpected organization ID: %q", response.OrganizationID)
			}

			if response.Name != project.Name {
				t.Errorf(
					"expected project name %q, got %q",
					project.Name,
					response.Name,
				)
			}

			if response.Description != project.Description {
				t.Errorf(
					"expected description %q, got %q",
					project.Description,
					response.Description,
				)
			}

			if !response.CreatedAt.Equal(project.CreatedAt.Time) {
				t.Errorf("unexpected created_at: %v", response.CreatedAt)
			}

			if !response.UpdatedAt.Equal(project.UpdatedAt.Time) {
				t.Errorf("unexpected updated_at: %v", response.UpdatedAt)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// DeleteProject tests
// -----------------------------------------------------------------------------

func TestDeleteProject(t *testing.T) {
	unexpectedErr := errors.New("database connection failed")

	tests := []struct {
		name           string
		serviceErr     error
		expectedStatus int
		expectedError  string
		expectedCalls  int
	}{
		{
			name:           "successfully deletes project",
			expectedStatus: http.StatusNoContent,
			expectedCalls:  1,
		},
		{
			name:           "rejects invalid organization ID",
			serviceErr:     service.ErrInvalidOrganizationID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid organization ID",
			expectedCalls:  1,
		},
		{
			name:           "rejects invalid project ID",
			serviceErr:     service.ErrInvalidProjectID,
			expectedStatus: http.StatusBadRequest,
			expectedError:  "invalid project ID",
			expectedCalls:  1,
		},
		{
			name:           "returns not found when project does not exist",
			serviceErr:     service.ErrProjectNotFound,
			expectedStatus: http.StatusNotFound,
			expectedError:  "project not found",
			expectedCalls:  1,
		},
		{
			name:           "handles unexpected service error",
			serviceErr:     unexpectedErr,
			expectedStatus: http.StatusInternalServerError,
			expectedError:  "failed to delete project",
			expectedCalls:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeService := &FakeProjectService{
				DeleteProjectErr: tt.serviceErr,
			}

			router := newProjectRouter(fakeService)

			rec := executeRequest(
				router,
				http.MethodDelete,
				"/organizations/"+testOrganizationID+"/projects/"+testProjectID,
				"",
			)

			if rec.Code != tt.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d. Body: %s",
					tt.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			if fakeService.DeleteProjectCalls != tt.expectedCalls {
				t.Fatalf(
					"expected %d service calls, got %d",
					tt.expectedCalls,
					fakeService.DeleteProjectCalls,
				)
			}

			if fakeService.DeleteOrganizationID != testOrganizationID {
				t.Errorf(
					"expected organization ID %q, got %q",
					testOrganizationID,
					fakeService.DeleteOrganizationID,
				)
			}

			if fakeService.DeleteProjectID != testProjectID {
				t.Errorf(
					"expected project ID %q, got %q",
					testProjectID,
					fakeService.DeleteProjectID,
				)
			}

			if tt.expectedError != "" {
				assertJSONContentType(t, rec)

				response := decodeProjectError(t, rec)

				if response.Error != tt.expectedError {
					t.Errorf(
						"expected error %q, got %q",
						tt.expectedError,
						response.Error,
					)
				}

				return
			}

			// HTTP 204 responses must not contain a response body.
			if rec.Body.Len() != 0 {
				t.Errorf(
					"expected empty response body, got %q",
					rec.Body.String(),
				)
			}
		})
	}
}

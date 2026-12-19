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
				projHandler,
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
						projHandler,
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

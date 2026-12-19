package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeProjectRepository struct {
	Project                *repository.Project
	Projects               []repository.Project
	Err                    error
	CreateProjectCount     int
	GetProjectByIDCount    int
	ListProjectsCount      int
	ReceivedProject        repository.Project
	ReceivedOrganizationID string
	ReceivedProjectID      string
	UpdateProjectCount     int
	DeleteProjectCount     int
	ReceivedName           string
	ReceivedDescription    string
}

func (r *FakeProjectRepository) CreateProject(
	ctx context.Context,
	project repository.Project,
) (*repository.Project, error) {
	r.CreateProjectCount++
	r.ReceivedProject = project

	if r.Err != nil {
		return nil, r.Err
	}

	return r.Project, nil
}

func (r *FakeProjectRepository) GetProjectByID(
	ctx context.Context,
	organizationID, projectID string,
) (*repository.Project, error) {
	r.GetProjectByIDCount++
	r.ReceivedOrganizationID = organizationID
	r.ReceivedProjectID = projectID

	if r.Err != nil {
		return nil, r.Err
	}

	return r.Project, nil
}

func (r *FakeProjectRepository) ListProjects(
	ctx context.Context,
	organizationID string,
) ([]repository.Project, error) {
	r.ListProjectsCount++
	r.ReceivedOrganizationID = organizationID

	if r.Err != nil {
		return nil, r.Err
	}

	return r.Projects, nil
}

func (r *FakeProjectRepository) UpdateProject(
	ctx context.Context,
	organizationID, projectID, name, description string,
) (*repository.Project, error) {
	r.UpdateProjectCount++
	r.ReceivedOrganizationID = organizationID
	r.ReceivedProjectID = projectID
	r.ReceivedName = name
	r.ReceivedDescription = description

	if r.Err != nil {
		return nil, r.Err
	}

	return r.Project, nil
}

func (r *FakeProjectRepository) DeleteProject(
	ctx context.Context,
	organizationID, projectID string,
) error {
	r.DeleteProjectCount++
	r.ReceivedOrganizationID = organizationID
	r.ReceivedProjectID = projectID

	if r.Err != nil {
		return r.Err
	}

	return nil
}

func TestCreateProject(t *testing.T) {
	ctx := context.Background()

	var orgID pgtype.UUID
	if err := orgID.Scan("550e8400-e29b-41d4-a716-446655440000"); err != nil {
		t.Fatal(err)
	}

	expectedProject := &repository.Project{
		OrganizationID: orgID,
		Name:           "TeamFlow",
		Description:    "Project management platform",
	}

	tests := []struct {
		name             string
		organizationID   string
		projectName      string
		description      string
		repoProject      *repository.Project
		repoErr          error
		expectedErr      error
		expectRepoCalled bool
	}{
		{
			name:             "success",
			organizationID:   "550e8400-e29b-41d4-a716-446655440000",
			projectName:      "TeamFlow",
			description:      "Project management platform",
			repoProject:      expectedProject,
			expectRepoCalled: true,
		},
		{
			name:             "empty project name",
			organizationID:   "550e8400-e29b-41d4-a716-446655440000",
			projectName:      "",
			expectedErr:      service.ErrInvalidProjectName,
			expectRepoCalled: false,
		},
		{
			name:             "whitespace-only project name",
			organizationID:   "550e8400-e29b-41d4-a716-446655440000",
			projectName:      "   \t\n ",
			expectedErr:      service.ErrInvalidProjectName,
			expectRepoCalled: false,
		},
		{
			name:             "invalid organization UUID",
			organizationID:   "not-a-valid-uuid",
			projectName:      "TeamFlow",
			expectRepoCalled: false,
		},
		{
			name:           "duplicate project name",
			organizationID: "550e8400-e29b-41d4-a716-446655440000",
			projectName:    "TeamFlow",
			repoErr: &pgconn.PgError{
				Code:           "23505",
				ConstraintName: "unique_project_name_per_organization",
			},
			expectedErr:      service.ErrProjectAlreadyExists,
			expectRepoCalled: true,
		},
		{
			name:             "unexpected repository error",
			organizationID:   "550e8400-e29b-41d4-a716-446655440000",
			projectName:      "TeamFlow",
			repoErr:          errors.New("database connection failed"),
			expectRepoCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &FakeProjectRepository{
				Project: tt.repoProject,
				Err:     tt.repoErr,
			}

			projectService := service.NewProjectService(fakeRepo)

			project, err := projectService.CreateProject(
				ctx,
				tt.organizationID,
				tt.projectName,
				tt.description,
			)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Fatalf("expected error %v, got %v", tt.expectedErr, err)
				}
			}

			if tt.name == "invalid organization UUID" && err == nil {
				t.Fatal("expected an error for invalid organization UUID")
			}

			if tt.name == "unexpected repository error" {
				if err == nil {
					t.Fatal("expected repository error, got nil")
				}

				if !errors.Is(err, tt.repoErr) {
					t.Fatalf("expected wrapped error %v, got %v", tt.repoErr, err)
				}
			}

			if tt.expectedErr == nil && tt.name != "invalid organization UUID" &&
				tt.name != "unexpected repository error" && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			expectedCalls := 0
			if tt.expectRepoCalled {
				expectedCalls = 1
			}

			if fakeRepo.CreateProjectCount != expectedCalls {
				t.Fatalf(
					"expected CreateProject to be called %d times, got %d",
					expectedCalls,
					fakeRepo.CreateProjectCount,
				)
			}

			if err == nil {
				if project == nil {
					t.Fatal("expected project, got nil")
				}

				if project.Name != expectedProject.Name {
					t.Errorf("expected project name %q, got %q",
						expectedProject.Name, project.Name)
				}
			}

			if tt.name == "success" {
				if fakeRepo.ReceivedProject.Name != "TeamFlow" {
					t.Errorf("expected trimmed project name %q, got %q",
						"TeamFlow", fakeRepo.ReceivedProject.Name)
				}

				if fakeRepo.ReceivedProject.Description != tt.description {
					t.Errorf("unexpected description: got %q, want %q",
						fakeRepo.ReceivedProject.Description, tt.description)
				}
			}
		})
	}
}

func TestCreateProject_TrimsProjectName(t *testing.T) {
	fakeRepo := &FakeProjectRepository{
		Project: &repository.Project{
			Name: "TeamFlow",
		},
	}

	projectService := service.NewProjectService(fakeRepo)

	_, err := projectService.CreateProject(
		context.Background(),
		"550e8400-e29b-41d4-a716-446655440000",
		"  TeamFlow  ",
		"Project management platform",
	)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if fakeRepo.ReceivedProject.Name != "TeamFlow" {
		t.Errorf("expected trimmed name %q, got %q",
			"TeamFlow", fakeRepo.ReceivedProject.Name)
	}
}

// TEST SUITE FOR GET PROJECT BY ID

func TestGetProjectByID(t *testing.T) {
	ctx := context.Background()

	const (
		organizationID = "550e8400-e29b-41d4-a716-446655440000"
		projectID      = "660e8400-e29b-41d4-a716-446655440000"
	)

	expectedProject := &repository.Project{
		Name: "TeamFlow",
	}

	unexpectedRepoErr := errors.New("database connection failed")

	tests := []struct {
		name           string
		organizationID string
		projectID      string
		repoProject    *repository.Project
		repoErr        error
		expectedErr    error
		expectedOrgID  string
		expectedProjID string
		expectRepoCall bool
	}{
		{
			name:           "success",
			organizationID: organizationID,
			projectID:      projectID,
			repoProject:    expectedProject,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
			expectRepoCall: true,
		},
		{
			name:           "invalid organization ID",
			organizationID: "invalid-org-id",
			projectID:      projectID,
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "empty organization ID",
			organizationID: "",
			projectID:      projectID,
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "invalid project ID",
			organizationID: organizationID,
			projectID:      "invalid-project-id",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:           "empty project ID",
			organizationID: organizationID,
			projectID:      "",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:           "project not found",
			organizationID: organizationID,
			projectID:      projectID,
			repoErr:        repository.ErrProjectNotFound,
			expectedErr:    service.ErrProjectNotFound,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
			expectRepoCall: true,
		},
		{
			name:           "unexpected repository error",
			organizationID: organizationID,
			projectID:      projectID,
			repoErr:        unexpectedRepoErr,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
			expectRepoCall: true,
		},
		{
			name:           "UUIDs with surrounding whitespace",
			organizationID: "  " + organizationID + "  ",
			projectID:      "  " + projectID + "  ",
			repoProject:    expectedProject,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
			expectRepoCall: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &FakeProjectRepository{
				Project: tt.repoProject,
				Err:     tt.repoErr,
			}

			projectService := service.NewProjectService(fakeRepo)

			project, err := projectService.GetProjectByID(
				ctx,
				tt.organizationID,
				tt.projectID,
			)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Fatalf(
						"expected error %v, got %v",
						tt.expectedErr,
						err,
					)
				}
			}

			if tt.name == "unexpected repository error" {
				if err == nil {
					t.Fatal("expected repository error, got nil")
				}

				if !errors.Is(err, unexpectedRepoErr) {
					t.Errorf(
						"expected wrapped error %v, got %v",
						unexpectedRepoErr,
						err,
					)
				}
			}

			if tt.expectedErr == nil &&
				tt.name != "unexpected repository error" &&
				err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			expectedCalls := 0
			if tt.expectRepoCall {
				expectedCalls = 1
			}

			if fakeRepo.GetProjectByIDCount != expectedCalls {
				t.Fatalf(
					"expected repository to be called %d times, got %d",
					expectedCalls,
					fakeRepo.GetProjectByIDCount,
				)
			}

			if tt.expectRepoCall {
				if fakeRepo.ReceivedOrganizationID != tt.expectedOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						tt.expectedOrgID,
						fakeRepo.ReceivedOrganizationID,
					)
				}

				if fakeRepo.ReceivedProjectID != tt.expectedProjID {
					t.Errorf(
						"expected project ID %q, got %q",
						tt.expectedProjID,
						fakeRepo.ReceivedProjectID,
					)
				}
			}

			if err == nil {
				if project == nil {
					t.Fatal("expected project, got nil")
				}

				if project.Name != expectedProject.Name {
					t.Errorf(
						"expected project name %q, got %q",
						expectedProject.Name,
						project.Name,
					)
				}
			}
		})
	}
}

// TEST SUITE FOR GETTING AN ORGANIZATION PROJECTS LIST

func TestListProjects(t *testing.T) {
	ctx := context.Background()

	const organizationID = "550e8400-e29b-41d4-a716-446655440000"

	expectedProjects := []repository.Project{
		{Name: "TeamFlow"},
		{Name: "Capsoool"},
	}

	unexpectedRepoErr := errors.New("database connection failed")

	tests := []struct {
		name           string
		organizationID string
		repoProjects   []repository.Project
		repoErr        error
		expectedErr    error
		expectRepoCall bool
		expectedCount  int
	}{
		{
			name:           "success with multiple projects",
			organizationID: organizationID,
			repoProjects:   expectedProjects,
			expectRepoCall: true,
			expectedCount:  2,
		},
		{
			name:           "success with no projects",
			organizationID: organizationID,
			repoProjects:   []repository.Project{},
			expectRepoCall: true,
			expectedCount:  0,
		},
		{
			name:           "invalid organization ID",
			organizationID: "invalid-uuid",
			expectRepoCall: false,
		},
		{
			name:           "empty organization ID",
			organizationID: "",
			expectRepoCall: false,
		},
		{
			name:           "unexpected repository error",
			organizationID: organizationID,
			repoErr:        unexpectedRepoErr,
			expectRepoCall: true,
		},
		{
			name:           "organization ID with whitespace",
			organizationID: "  " + organizationID + "  ",
			repoProjects:   expectedProjects,
			expectRepoCall: true,
			expectedCount:  2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &FakeProjectRepository{
				Projects: tt.repoProjects,
				Err:      tt.repoErr,
			}

			projectService := service.NewProjectService(fakeRepo)

			projects, err := projectService.ListProjects(
				ctx,
				tt.organizationID,
			)

			if tt.name == "invalid organization ID" ||
				tt.name == "empty organization ID" {
				if !errors.Is(err, service.ErrInvalidOrganizationID) {
					t.Fatalf(
						"expected ErrInvalidOrganizationID, got %v",
						err,
					)
				}
			}

			if tt.name == "unexpected repository error" {
				if err == nil {
					t.Fatal("expected repository error, got nil")
				}

				if !errors.Is(err, unexpectedRepoErr) {
					t.Errorf(
						"expected wrapped error %v, got %v",
						unexpectedRepoErr,
						err,
					)
				}
			}

			if tt.repoErr == nil &&
				tt.name != "invalid organization ID" &&
				tt.name != "empty organization ID" &&
				err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			expectedCalls := 0
			if tt.expectRepoCall {
				expectedCalls = 1
			}

			if fakeRepo.ListProjectsCount != expectedCalls {
				t.Fatalf(
					"expected repository to be called %d times, got %d",
					expectedCalls,
					fakeRepo.ListProjectsCount,
				)
			}

			if tt.expectRepoCall &&
				fakeRepo.ReceivedOrganizationID != organizationID {
				t.Errorf(
					"expected organization ID %q, got %q",
					organizationID,
					fakeRepo.ReceivedOrganizationID,
				)
			}

			if err == nil {
				if projects == nil {
					t.Fatal("expected non-nil project slice, got nil")
				}

				if len(projects) != tt.expectedCount {
					t.Errorf(
						"expected %d projects, got %d",
						tt.expectedCount,
						len(projects),
					)
				}
			}
		})
	}
}

// --------------------------------------------------
// TEST SUITE FOR UPDATING PROJECTS
// --------------------------------------------------

func TestUpdateProject(t *testing.T) {
	ctx := context.Background()

	const (
		organizationID = "550e8400-e29b-41d4-a716-446655440000"
		projectID      = "660e8400-e29b-41d4-a716-446655440000"
	)

	expectedProject := &repository.Project{
		Name:        "Updated Project",
		Description: "Updated description",
	}

	unexpectedRepoErr := errors.New("database connection failed")

	tests := []struct {
		name                string
		organizationID      string
		projectID           string
		projectName         string
		description         string
		repoProject         *repository.Project
		repoErr             error
		expectedErr         error
		expectRepoCall      bool
		expectedOrgID       string
		expectedProjectID   string
		expectedName        string
		expectedDescription string
	}{
		{
			name:                "success",
			organizationID:      organizationID,
			projectID:           projectID,
			projectName:         "Updated Project",
			description:         "Updated description",
			repoProject:         expectedProject,
			expectRepoCall:      true,
			expectedOrgID:       organizationID,
			expectedProjectID:   projectID,
			expectedName:        "Updated Project",
			expectedDescription: "Updated description",
		},
		{
			name:           "empty project name",
			organizationID: organizationID,
			projectID:      projectID,
			projectName:    "",
			expectedErr:    service.ErrInvalidProjectName,
			expectRepoCall: false,
		},
		{
			name:           "whitespace-only project name",
			organizationID: organizationID,
			projectID:      projectID,
			projectName:    "   \t\n ",
			expectedErr:    service.ErrInvalidProjectName,
			expectRepoCall: false,
		},
		{
			name:           "invalid organization ID",
			organizationID: "invalid-org-id",
			projectID:      projectID,
			projectName:    "Updated Project",
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "empty organization ID",
			organizationID: "",
			projectID:      projectID,
			projectName:    "Updated Project",
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "invalid project ID",
			organizationID: organizationID,
			projectID:      "invalid-project-id",
			projectName:    "Updated Project",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:           "empty project ID",
			organizationID: organizationID,
			projectID:      "",
			projectName:    "Updated Project",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:              "project not found",
			organizationID:    organizationID,
			projectID:         projectID,
			projectName:       "Updated Project",
			repoErr:           repository.ErrProjectNotFound,
			expectedErr:       service.ErrProjectNotFound,
			expectRepoCall:    true,
			expectedOrgID:     organizationID,
			expectedProjectID: projectID,
			expectedName:      "Updated Project",
		},
		{
			name:           "duplicate project name",
			organizationID: organizationID,
			projectID:      projectID,
			projectName:    "Updated Project",
			repoErr: &pgconn.PgError{
				Code:           "23505",
				ConstraintName: "unique_project_name_per_organization",
			},
			expectedErr:       service.ErrProjectAlreadyExists,
			expectRepoCall:    true,
			expectedOrgID:     organizationID,
			expectedProjectID: projectID,
			expectedName:      "Updated Project",
		},
		{
			name:                "unexpected repository error",
			organizationID:      organizationID,
			projectID:           projectID,
			projectName:         "Updated Project",
			description:         "Updated description",
			repoErr:             unexpectedRepoErr,
			expectRepoCall:      true,
			expectedOrgID:       organizationID,
			expectedProjectID:   projectID,
			expectedName:        "Updated Project",
			expectedDescription: "Updated description",
		},
		{
			name:                "UUIDs and name with surrounding whitespace",
			organizationID:      "  " + organizationID + "  ",
			projectID:           "  " + projectID + "  ",
			projectName:         "  Updated Project  ",
			description:         "Updated description",
			repoProject:         expectedProject,
			expectRepoCall:      true,
			expectedOrgID:       organizationID,
			expectedProjectID:   projectID,
			expectedName:        "Updated Project",
			expectedDescription: "Updated description",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &FakeProjectRepository{
				Project: tt.repoProject,
				Err:     tt.repoErr,
			}

			projectService := service.NewProjectService(fakeRepo)

			project, err := projectService.UpdateProject(
				ctx,
				tt.organizationID,
				tt.projectID,
				tt.projectName,
				tt.description,
			)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Fatalf(
						"expected error %v, got %v",
						tt.expectedErr,
						err,
					)
				}
			}

			if tt.name == "unexpected repository error" {
				if err == nil {
					t.Fatal("expected repository error, got nil")
				}

				if !errors.Is(err, unexpectedRepoErr) {
					t.Errorf(
						"expected wrapped error %v, got %v",
						unexpectedRepoErr,
						err,
					)
				}
			}

			if tt.expectedErr == nil &&
				tt.name != "unexpected repository error" &&
				err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			expectedCalls := 0
			if tt.expectRepoCall {
				expectedCalls = 1
			}

			if fakeRepo.UpdateProjectCount != expectedCalls {
				t.Fatalf(
					"expected UpdateProject to be called %d times, got %d",
					expectedCalls,
					fakeRepo.UpdateProjectCount,
				)
			}

			if err == nil {
				if project == nil {
					t.Fatal("expected updated project, got nil")
				}

				if project.Name != expectedProject.Name {
					t.Errorf(
						"expected project name %q, got %q",
						expectedProject.Name,
						project.Name,
					)
				}
			}

			if tt.expectRepoCall {
				if fakeRepo.ReceivedOrganizationID != tt.expectedOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						tt.expectedOrgID,
						fakeRepo.ReceivedOrganizationID,
					)
				}

				if fakeRepo.ReceivedProjectID != tt.expectedProjectID {
					t.Errorf(
						"expected project ID %q, got %q",
						tt.expectedProjectID,
						fakeRepo.ReceivedProjectID,
					)
				}

				if fakeRepo.ReceivedName != tt.expectedName {
					t.Errorf(
						"expected project name %q, got %q",
						tt.expectedName,
						fakeRepo.ReceivedName,
					)
				}

				if fakeRepo.ReceivedDescription != tt.expectedDescription {
					t.Errorf(
						"expected description %q, got %q",
						tt.expectedDescription,
						fakeRepo.ReceivedDescription,
					)
				}
			}
		})
	}
}

// --------------------------------------------------
// TEST SUITE FOR DELETING PROJECTS
// --------------------------------------------------

func TestDeleteProject(t *testing.T) {
	ctx := context.Background()

	const (
		organizationID = "550e8400-e29b-41d4-a716-446655440000"
		projectID      = "660e8400-e29b-41d4-a716-446655440000"
	)

	unexpectedRepoErr := errors.New("database connection failed")

	tests := []struct {
		name           string
		organizationID string
		projectID      string
		repoErr        error
		expectedErr    error
		expectRepoCall bool
		expectedOrgID  string
		expectedProjID string
	}{
		{
			name:           "success",
			organizationID: organizationID,
			projectID:      projectID,
			expectRepoCall: true,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
		},
		{
			name:           "invalid organization ID",
			organizationID: "invalid-org-id",
			projectID:      projectID,
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "empty organization ID",
			organizationID: "",
			projectID:      projectID,
			expectedErr:    service.ErrInvalidOrganizationID,
			expectRepoCall: false,
		},
		{
			name:           "invalid project ID",
			organizationID: organizationID,
			projectID:      "invalid-project-id",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:           "empty project ID",
			organizationID: organizationID,
			projectID:      "",
			expectedErr:    service.ErrInvalidProjectID,
			expectRepoCall: false,
		},
		{
			name:           "project not found",
			organizationID: organizationID,
			projectID:      projectID,
			repoErr:        repository.ErrProjectNotFound,
			expectedErr:    service.ErrProjectNotFound,
			expectRepoCall: true,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
		},
		{
			name:           "unexpected repository error",
			organizationID: organizationID,
			projectID:      projectID,
			repoErr:        unexpectedRepoErr,
			expectRepoCall: true,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
		},
		{
			name:           "UUIDs with surrounding whitespace",
			organizationID: "  " + organizationID + "  ",
			projectID:      "  " + projectID + "  ",
			expectRepoCall: true,
			expectedOrgID:  organizationID,
			expectedProjID: projectID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &FakeProjectRepository{
				Err: tt.repoErr,
			}

			projectService := service.NewProjectService(fakeRepo)

			err := projectService.DeleteProject(
				ctx,
				tt.organizationID,
				tt.projectID,
			)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Fatalf(
						"expected error %v, got %v",
						tt.expectedErr,
						err,
					)
				}
			}

			if tt.name == "unexpected repository error" {
				if err == nil {
					t.Fatal("expected repository error, got nil")
				}

				if !errors.Is(err, unexpectedRepoErr) {
					t.Errorf(
						"expected wrapped error %v, got %v",
						unexpectedRepoErr,
						err,
					)
				}
			}

			if tt.expectedErr == nil &&
				tt.name != "unexpected repository error" &&
				err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			expectedCalls := 0
			if tt.expectRepoCall {
				expectedCalls = 1
			}

			if fakeRepo.DeleteProjectCount != expectedCalls {
				t.Fatalf(
					"expected DeleteProject to be called %d times, got %d",
					expectedCalls,
					fakeRepo.DeleteProjectCount,
				)
			}

			if tt.expectRepoCall {
				if fakeRepo.ReceivedOrganizationID != tt.expectedOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						tt.expectedOrgID,
						fakeRepo.ReceivedOrganizationID,
					)
				}

				if fakeRepo.ReceivedProjectID != tt.expectedProjID {
					t.Errorf(
						"expected project ID %q, got %q",
						tt.expectedProjID,
						fakeRepo.ReceivedProjectID,
					)
				}
			}
		})
	}
}

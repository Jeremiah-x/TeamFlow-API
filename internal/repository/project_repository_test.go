package repository_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const dbURL = "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

// testEnvironment holds dependencies shared by an individual test.
type testEnvironment struct {
	pool *pgxpool.Pool
	repo *repository.ProjectRepository
}

// setupTestEnvironment initializes the database pool and repository.
func setupTestEnvironment(t *testing.T) *testEnvironment {
	t.Helper()

	ctx := context.Background()

	pool, err := database.NewPostgresPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}

	t.Cleanup(pool.Close)

	return &testEnvironment{
		pool: pool,
		repo: repository.NewProjectRepository(pool),
	}
}

// createTestOrganization creates an isolated organization.
// Deleting the organization also deletes its projects through ON DELETE CASCADE.
func createTestOrganization(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()

	slug := fmt.Sprintf("test-org-%d", time.Now().UnixNano())
	name := "Test Organization"

	var id pgtype.UUID

	err := pool.QueryRow(
		context.Background(),
		`
		INSERT INTO organizations (organization_name, slug)
		VALUES ($1, $2)
		RETURNING id
		`,
		name,
		slug,
	).Scan(&id)

	if err != nil {
		t.Fatalf("failed to create test organization: %v", err)
	}

	if !id.Valid {
		t.Fatal("expected a valid organization ID")
	}

	t.Cleanup(func() {
		_, err := pool.Exec(
			context.Background(),
			"DELETE FROM organizations WHERE id = $1",
			id,
		)

		if err != nil {
			t.Errorf("failed to clean up test organization: %v", err)
		}
	})

	return id.String()
}

// createTestProject creates a project belonging to the supplied organization.
func createTestProject(
	t *testing.T,
	repo *repository.ProjectRepository,
	organizationID string,
	name string,
) *repository.Project {
	t.Helper()

	var orgID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		t.Fatalf("failed to parse organization ID: %v", err)
	}

	project := repository.Project{
		OrganizationID: orgID,
		Name:           name,
		Description:    "Integration test project",
	}

	createdProject, err := repo.CreateProject(context.Background(), project)
	if err != nil {
		t.Fatalf("failed to create test project: %v", err)
	}

	return createdProject
}

// --------------------------------------------------
// CREATE PROJECT
// --------------------------------------------------

func TestCreateProject(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	var organizationID pgtype.UUID

	if err := organizationID.Scan(orgID); err != nil {
		t.Fatalf("failed to parse organization ID: %v", err)
	}

	project := repository.Project{
		OrganizationID: organizationID,
		Name:           "My First Project",
		Description:    "My first integration test project",
	}

	createdProject, err := env.repo.CreateProject(
		context.Background(),
		project,
	)

	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	if createdProject == nil {
		t.Fatal("expected a project, got nil")
	}

	if !createdProject.ID.Valid {
		t.Fatal("expected a valid project ID")
	}

	if createdProject.OrganizationID != organizationID {
		t.Errorf(
			"expected organization ID %v, got %v",
			organizationID,
			createdProject.OrganizationID,
		)
	}

	if createdProject.Name != project.Name {
		t.Errorf(
			"expected name %q, got %q",
			project.Name,
			createdProject.Name,
		)
	}

	if createdProject.Description != project.Description {
		t.Errorf(
			"expected description %q, got %q",
			project.Description,
			createdProject.Description,
		)
	}

	if !createdProject.CreatedAt.Valid {
		t.Error("expected a valid created_at timestamp")
	}

	if !createdProject.UpdatedAt.Valid {
		t.Error("expected a valid updated_at timestamp")
	}
}

// --------------------------------------------------
// GET PROJECT BY ID
// --------------------------------------------------

func TestGetProjectByID(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	createdProject := createTestProject(
		t,
		env.repo,
		orgID,
		"Project Retrieval Test",
	)

	project, err := env.repo.GetProjectByID(
		context.Background(),
		orgID,
		createdProject.ID.String(),
	)

	if err != nil {
		t.Fatalf("failed to retrieve project: %v", err)
	}

	if project == nil {
		t.Fatal("expected a project, got nil")
	}

	if project.ID != createdProject.ID {
		t.Errorf("expected ID %v, got %v",
			createdProject.ID, project.ID)
	}

	if project.OrganizationID != createdProject.OrganizationID {
		t.Errorf("expected organization ID %v, got %v",
			createdProject.OrganizationID, project.OrganizationID)
	}

	if project.Name != createdProject.Name {
		t.Errorf("expected name %q, got %q",
			createdProject.Name, project.Name)
	}

	if project.Description != createdProject.Description {
		t.Errorf("expected description %q, got %q",
			createdProject.Description, project.Description)
	}
}

// --------------------------------------------------
// GET PROJECT BY ID - WRONG ORGANIZATION
// --------------------------------------------------

func TestGetProjectByID_WrongOrganization(t *testing.T) {
	env := setupTestEnvironment(t)

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)

	createdProject := createTestProject(
		t,
		env.repo,
		orgAID,
		"Organization A Project",
	)

	// Organization B attempts to retrieve Organization A's project.
	project, err := env.repo.GetProjectByID(
		context.Background(),
		orgBID,
		createdProject.ID.String(),
	)

	if !errors.Is(err, repository.ErrProjectNotFound) {
		t.Fatalf(
			"expected ErrProjectNotFound, got project=%v, error=%v",
			project,
			err,
		)
	}

	if project != nil {
		t.Fatalf("expected nil project, got %v", project)
	}

	// Verify that Organization A can still retrieve its project.
	project, err = env.repo.GetProjectByID(
		context.Background(),
		orgAID,
		createdProject.ID.String(),
	)

	if err != nil {
		t.Fatalf("expected Organization A to retrieve its project: %v", err)
	}

	if project == nil {
		t.Fatal("expected Organization A's project, got nil")
	}
}

// --------------------------------------------------
// GET PROJECT BY ID - NONEXISTENT PROJECT
// --------------------------------------------------

func TestGetProjectByID_NotFound(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	// A valid UUID that doesn't correspond to a project.
	nonexistentProjectID := "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c"

	project, err := env.repo.GetProjectByID(
		context.Background(),
		orgID,
		nonexistentProjectID,
	)

	if !errors.Is(err, repository.ErrProjectNotFound) {
		t.Fatalf(
			"expected ErrProjectNotFound, got project=%v, error=%v",
			project,
			err,
		)
	}

	if project != nil {
		t.Fatalf("expected nil project, got %v", project)
	}
}

// --------------------------------------------------
// LIST PROJECTS - MULTIPLE PROJECTS
// --------------------------------------------------

func TestListProjects_MultipleProjects(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	const projectCount = 3

	expectedNames := []string{
		"Project One",
		"Project Two",
		"Project Three",
	}

	for _, name := range expectedNames {
		createTestProject(t, env.repo, orgID, name)
	}

	projects, err := env.repo.ListProjects(
		context.Background(),
		orgID,
	)

	if err != nil {
		t.Fatalf("failed to list projects: %v", err)
	}

	if len(projects) != projectCount {
		t.Fatalf(
			"expected %d projects, got %d",
			projectCount,
			len(projects),
		)
	}

	actualNames := make(map[string]bool)

	for _, project := range projects {
		actualNames[project.Name] = true

		if project.OrganizationID.String() != orgID {
			t.Errorf(
				"expected organization ID %s, got %s",
				orgID,
				project.OrganizationID.String(),
			)
		}
	}

	for _, name := range expectedNames {
		if !actualNames[name] {
			t.Errorf("expected project %q in result", name)
		}
	}
}

// --------------------------------------------------
// LIST PROJECTS - EMPTY RESULT
// --------------------------------------------------

func TestListProjects_Empty(t *testing.T) {
	env := setupTestEnvironment(t)

	// Every test gets a newly created organization.
	orgID := createTestOrganization(t, env.pool)

	projects, err := env.repo.ListProjects(
		context.Background(),
		orgID,
	)

	if err != nil {
		t.Fatalf("failed to list projects: %v", err)
	}

	if projects == nil {
		t.Fatal("expected an empty slice, got nil")
	}

	if len(projects) != 0 {
		t.Fatalf(
			"expected 0 projects, got %d",
			len(projects),
		)
	}
}

// --------------------------------------------------
// LIST PROJECTS - ORGANIZATION ISOLATION
// --------------------------------------------------

func TestListProjects_OrganizationIsolation(t *testing.T) {
	env := setupTestEnvironment(t)

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)

	createTestProject(t, env.repo, orgAID, "Organization A Project")
	createTestProject(t, env.repo, orgAID, "Organization A Second Project")

	createTestProject(t, env.repo, orgBID, "Organization B Project")

	projectsA, err := env.repo.ListProjects(
		context.Background(),
		orgAID,
	)

	if err != nil {
		t.Fatalf("failed to list Organization A projects: %v", err)
	}

	projectsB, err := env.repo.ListProjects(
		context.Background(),
		orgBID,
	)

	if err != nil {
		t.Fatalf("failed to list Organization B projects: %v", err)
	}

	if len(projectsA) != 2 {
		t.Fatalf("expected 2 projects for Organization A, got %d", len(projectsA))
	}

	if len(projectsB) != 1 {
		t.Fatalf("expected 1 project for Organization B, got %d", len(projectsB))
	}

	for _, project := range projectsA {
		if project.OrganizationID.String() != orgAID {
			t.Errorf("Organization A received a project belonging to another organization")
		}
	}

	for _, project := range projectsB {
		if project.OrganizationID.String() != orgBID {
			t.Errorf("Organization B received a project belonging to another organization")
		}
	}
}

// --------------------------------------------------
// DUPLICATE PROJECT NAME - SAME ORGANIZATION
// --------------------------------------------------

func TestCreateProject_DuplicateNameWithinOrganization(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	createTestProject(t, env.repo, orgID, "Duplicate Project")

	var organizationID pgtype.UUID

	if err := organizationID.Scan(orgID); err != nil {
		t.Fatalf("failed to parse organization ID: %v", err)
	}

	duplicate := repository.Project{
		OrganizationID: organizationID,
		Name:           "Duplicate Project",
		Description:    "This should fail",
	}

	_, err := env.repo.CreateProject(
		context.Background(),
		duplicate,
	)

	if err == nil {
		t.Fatal("expected duplicate project name error, got nil")
	}
}

// --------------------------------------------------
// DUPLICATE PROJECT NAME - DIFFERENT ORGANIZATIONS
// --------------------------------------------------

func TestCreateProject_SameNameDifferentOrganizations(t *testing.T) {
	env := setupTestEnvironment(t)

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)

	createTestProject(t, env.repo, orgAID, "Shared Project Name")

	// The same project name should be allowed in another organization.
	project := createTestProject(
		t,
		env.repo,
		orgBID,
		"Shared Project Name",
	)

	if project == nil {
		t.Fatal("expected project creation to succeed")
	}
}

// --------------------------------------------------
// ORGANIZATION DELETE - PROJECT CASCADE
// --------------------------------------------------

func TestDeleteOrganization_CascadesProjects(t *testing.T) {
	env := setupTestEnvironment(t)

	orgID := createTestOrganization(t, env.pool)

	createdProject := createTestProject(
		t,
		env.repo,
		orgID,
		"Project To Be Deleted",
	)

	_, err := env.pool.Exec(
		context.Background(),
		"DELETE FROM organizations WHERE id = $1",
		orgID,
	)

	if err != nil {
		t.Fatalf("failed to delete organization: %v", err)
	}

	project, err := env.repo.GetProjectByID(
		context.Background(),
		orgID,
		createdProject.ID.String(),
	)

	if !errors.Is(err, repository.ErrProjectNotFound) {
		t.Fatalf(
			"expected project to be deleted by cascade, got project=%v, error=%v",
			project,
			err,
		)
	}
}

// --------------------------------------------------
// UPDATE PROJECT - SUCCESS
// --------------------------------------------------

func TestUpdateProject(t *testing.T) {
	env := setupTestEnvironment(t)
	orgID := createTestOrganization(t, env.pool)

	created := createTestProject(
		t,
		env.repo,
		orgID,
		"Original Project",
	)

	originalUpdatedAt := created.UpdatedAt.Time

	// Ensure the update happens at a measurably later time.
	time.Sleep(10 * time.Millisecond)

	updated, err := env.repo.UpdateProject(
		context.Background(),
		orgID,
		created.ID.String(),
		"Updated Project",
		"Updated description",
	)
	if err != nil {
		t.Fatalf("failed to update project: %v", err)
	}

	if updated == nil {
		t.Fatal("expected updated project, got nil")
	}

	if updated.ID != created.ID {
		t.Errorf("expected project ID %v, got %v", created.ID, updated.ID)
	}

	if updated.OrganizationID != created.OrganizationID {
		t.Errorf(
			"expected organization ID %v, got %v",
			created.OrganizationID,
			updated.OrganizationID,
		)
	}

	if updated.Name != "Updated Project" {
		t.Errorf("expected updated name, got %q", updated.Name)
	}

	if updated.Description != "Updated description" {
		t.Errorf("expected updated description, got %q", updated.Description)
	}

	if !updated.UpdatedAt.Valid {
		t.Fatal("expected valid updated_at timestamp")
	}

	if !updated.UpdatedAt.Time.After(originalUpdatedAt) {
		t.Errorf(
			"expected updated_at to change: before=%v, after=%v",
			originalUpdatedAt,
			updated.UpdatedAt.Time,
		)
	}

	if !updated.CreatedAt.Time.Equal(created.CreatedAt.Time) {
		t.Error("expected created_at to remain unchanged")
	}
}

// --------------------------------------------------
// UPDATE PROJECT - NOT FOUND
// --------------------------------------------------

func TestUpdateProject_NotFound(t *testing.T) {
	env := setupTestEnvironment(t)
	orgID := createTestOrganization(t, env.pool)

	nonexistentProjectID := "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c"

	project, err := env.repo.UpdateProject(
		context.Background(),
		orgID,
		nonexistentProjectID,
		"Updated Project",
		"Updated description",
	)

	if !errors.Is(err, repository.ErrProjectNotFound) {
		t.Fatalf(
			"expected ErrProjectNotFound, got project=%v, error=%v",
			project,
			err,
		)
	}

	if project != nil {
		t.Fatalf("expected nil project, got %v", project)
	}
}

// --------------------------------------------------
// UPDATE PROJECT - WRONG ORGANIZATION
// --------------------------------------------------

func TestUpdateProject_WrongOrganization(t *testing.T) {
	env := setupTestEnvironment(t)

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)

	created := createTestProject(
		t,
		env.repo,
		orgAID,
		"Organization A Project",
	)

	project, err := env.repo.UpdateProject(
		context.Background(),
		orgBID,
		created.ID.String(),
		"Unauthorized Update",
		"Should not be applied",
	)

	if !errors.Is(err, repository.ErrProjectNotFound) {
		t.Fatalf(
			"expected ErrProjectNotFound, got project=%v, error=%v",
			project,
			err,
		)
	}

	if project != nil {
		t.Fatalf("expected nil project, got %v", project)
	}

	// Verify the original organization still owns the unchanged project.
	project, err = env.repo.GetProjectByID(
		context.Background(),
		orgAID,
		created.ID.String(),
	)
	if err != nil {
		t.Fatalf("failed to retrieve original project: %v", err)
	}

	if project.Name != "Organization A Project" {
		t.Errorf("expected original name to remain unchanged, got %q", project.Name)
	}
}

// --------------------------------------------------
// UPDATE PROJECT - DUPLICATE NAME
// --------------------------------------------------

func TestUpdateProject_DuplicateNameWithinOrganization(t *testing.T) {
	env := setupTestEnvironment(t)
	orgID := createTestOrganization(t, env.pool)

	createTestProject(t, env.repo, orgID, "Existing Project")

	target := createTestProject(
		t,
		env.repo,
		orgID,
		"Project To Update",
	)

	_, err := env.repo.UpdateProject(
		context.Background(),
		orgID,
		target.ID.String(),
		"Existing Project",
		"Updated description",
	)

	if err == nil {
		t.Fatal("expected duplicate project name error, got nil")
	}
}

// --------------------------------------------------
// UPDATE PROJECT - SAME NAME DIFFERENT ORGANIZATIONS
// --------------------------------------------------

func TestUpdateProject_SameNameDifferentOrganizations(t *testing.T) {
	env := setupTestEnvironment(t)

	orgAID := createTestOrganization(t, env.pool)
	orgBID := createTestOrganization(t, env.pool)

	createTestProject(t, env.repo, orgAID, "Shared Project")

	target := createTestProject(
		t,
		env.repo,
		orgBID,
		"Project To Update",
	)

	updated, err := env.repo.UpdateProject(
		context.Background(),
		orgBID,
		target.ID.String(),
		"Shared Project",
		"Updated description",
	)

	if err != nil {
		t.Fatalf("expected update to succeed, got %v", err)
	}

	if updated.Name != "Shared Project" {
		t.Errorf("expected shared name, got %q", updated.Name)
	}
}

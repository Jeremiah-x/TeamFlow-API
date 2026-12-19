package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

var (
	ErrInvalidProjectName    = errors.New("invalid project name provided")
	ErrProjectAlreadyExists  = errors.New("project already exists")
	ErrInvalidOrganizationID = errors.New("invalid organization ID")
	ErrInvalidProjectID      = errors.New("invalid project ID")
	ErrProjectNotFound       = errors.New("project not found")
)

type ProjectRepository interface {
	CreateProject(ctx context.Context, project repository.Project) (*repository.Project, error)
	GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error)
	ListProjects(ctx context.Context, organizationID string) ([]repository.Project, error)
	UpdateProject(ctx context.Context, organizationID, projectID, name, description string) (*repository.Project, error)
	DeleteProject(ctx context.Context, organizationID, projectID string) error
}

type ProjectService struct {
	repo ProjectRepository
}

func NewProjectService(repo ProjectRepository) *ProjectService {
	return &ProjectService{
		repo: repo,
	}
}

func (s *ProjectService) CreateProject(ctx context.Context, organizationID, name, description string) (*repository.Project, error) {
	organizationID = strings.TrimSpace(organizationID)
	name = strings.TrimSpace(name)

	if name == "" {
		return nil, ErrInvalidProjectName
	}

	var orgID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOrganizationID, err)
	}

	project := repository.Project{
		OrganizationID: orgID,
		Name:           name,
		Description:    description,
	}

	createdProject, err := s.repo.CreateProject(ctx, project)

	if err != nil {
		if database.IsUniqueViolation(err) {
			return nil, ErrProjectAlreadyExists
		}
		return nil, fmt.Errorf("create project: %w", err)
	}

	return createdProject, nil
}

func (s *ProjectService) GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error) {
	organizationID = strings.TrimSpace(organizationID)
	projectID = strings.TrimSpace(projectID)

	var orgID pgtype.UUID
	var projID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOrganizationID, err)
	}

	if err := projID.Scan(projectID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProjectID, err)
	}

	project, err := s.repo.GetProjectByID(ctx, orgID.String(), projID.String())

	if err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, fmt.Errorf("get project: %w", err)
	}

	return project, nil
}

func (s *ProjectService) ListProjects(ctx context.Context, organizationID string) ([]repository.Project, error) {
	organizationID = strings.TrimSpace(organizationID)

	var orgID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOrganizationID, err)
	}

	projects, err := s.repo.ListProjects(ctx, orgID.String())

	if err != nil {
		return nil, fmt.Errorf("get project list: %w", err)
	}

	return projects, nil
}

func (s *ProjectService) UpdateProject(
	ctx context.Context,
	organizationID, projectID, name, description string,
) (*repository.Project, error) {
	organizationID = strings.TrimSpace(organizationID)
	projectID = strings.TrimSpace(projectID)
	name = strings.TrimSpace(name)

	if name == "" {
		return nil, ErrInvalidProjectName
	}

	var orgID pgtype.UUID
	var projID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOrganizationID, err)
	}

	if err := projID.Scan(projectID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProjectID, err)
	}

	updatedProject, err := s.repo.UpdateProject(
		ctx,
		orgID.String(),
		projID.String(),
		name,
		description,
	)

	if err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return nil, ErrProjectNotFound
		}

		if database.IsUniqueViolation(err) {
			return nil, ErrProjectAlreadyExists
		}

		return nil, fmt.Errorf("update project: %w", err)
	}

	return updatedProject, nil
}

func (s *ProjectService) DeleteProject(
	ctx context.Context,
	organizationID, projectID string,
) error {
	organizationID = strings.TrimSpace(organizationID)
	projectID = strings.TrimSpace(projectID)

	var orgID pgtype.UUID
	var projID pgtype.UUID

	if err := orgID.Scan(organizationID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidOrganizationID, err)
	}

	if err := projID.Scan(projectID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidProjectID, err)
	}

	err := s.repo.DeleteProject(ctx, orgID.String(), projID.String())

	if err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return ErrProjectNotFound
		}

		return fmt.Errorf("delete project: %w", err)
	}

	return nil
}

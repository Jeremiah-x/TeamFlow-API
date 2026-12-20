package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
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

const defaultProjectCacheTTL = 2 * time.Minute

type ProjectService struct {
	repo             ProjectRepository
	txRunner         TxRunner
	activityRecorder ActivityRecorder
	cache            cache.Cache
	cacheTTL         time.Duration
}

func NewProjectService(repo ProjectRepository) *ProjectService {
	return &ProjectService{
		repo:     repo,
		cacheTTL: defaultProjectCacheTTL,
	}
}

func (s *ProjectService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *ProjectService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

// WithCache configures cache-aside reads and post-commit invalidation on the project service.
func (s *ProjectService) WithCache(c cache.Cache, ttl time.Duration) *ProjectService {
	s.cache = c
	if ttl > 0 {
		s.cacheTTL = ttl
	}
	return s
}

func (s *ProjectService) invalidateCache(ctx context.Context, organizationID, projectID string) {
	if s.cache == nil {
		return
	}
	key := cache.ProjectDetailsKey(organizationID, projectID)
	if err := s.cache.Delete(ctx, key); err != nil {
		log.Printf("project cache invalidation failed (key=%s): %v", key, err)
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

	var createdProject *repository.Project
	err := runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		createdProject, err = s.repo.CreateProject(txCtx, project)
		if err != nil {
			if database.IsUniqueViolation(err) {
				return ErrProjectAlreadyExists
			}
			return fmt.Errorf("create project: %w", err)
		}

		return recordActivity(
			txCtx,
			s.activityRecorder,
			orgID,
			"",
			"project",
			createdProject.ID,
			"project.created",
			map[string]any{"name": createdProject.Name},
		)
	})
	if err != nil {
		return nil, err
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

	key := cache.ProjectDetailsKey(orgID.String(), projID.String())
	if s.cache != nil {
		var cached repository.Project
		if err := s.cache.Get(ctx, key, &cached); err == nil {
			return &cached, nil
		} else if !errors.Is(err, cache.ErrCacheMiss) {
			log.Printf("project cache get failed (key=%s): %v", key, err)
		}
	}

	project, err := s.repo.GetProjectByID(ctx, orgID.String(), projID.String())

	if err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, fmt.Errorf("get project: %w", err)
	}

	if s.cache != nil && project != nil {
		if err := s.cache.Set(ctx, key, *project, s.cacheTTL); err != nil {
			log.Printf("project cache set failed (key=%s): %v", key, err)
		}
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

	var updatedProject *repository.Project
	err := runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		updatedProject, err = s.repo.UpdateProject(
			txCtx,
			orgID.String(),
			projID.String(),
			name,
			description,
		)
		if err != nil {
			if errors.Is(err, repository.ErrProjectNotFound) {
				return ErrProjectNotFound
			}
			if database.IsUniqueViolation(err) {
				return ErrProjectAlreadyExists
			}
			return fmt.Errorf("update project: %w", err)
		}

		return recordActivity(
			txCtx,
			s.activityRecorder,
			orgID,
			"",
			"project",
			updatedProject.ID,
			"project.updated",
			map[string]any{"name": updatedProject.Name},
		)
	})
	if err != nil {
		return nil, err
	}

	s.invalidateCache(ctx, orgID.String(), projID.String())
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

	err := runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if err := s.repo.DeleteProject(txCtx, orgID.String(), projID.String()); err != nil {
			if errors.Is(err, repository.ErrProjectNotFound) {
				return ErrProjectNotFound
			}
			return fmt.Errorf("delete project: %w", err)
		}

		return recordActivity(
			txCtx,
			s.activityRecorder,
			orgID,
			"",
			"project",
			projID,
			"project.deleted",
			nil,
		)
	})
	if err != nil {
		return err
	}

	s.invalidateCache(ctx, orgID.String(), projID.String())
	return nil
}

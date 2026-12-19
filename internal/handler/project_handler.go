package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type CreateProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ProjectResponse struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type UpdateProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ProjectErrorResponse struct {
	Error string `json:"error"`
}

type ProjectService interface {
	CreateProject(ctx context.Context, organizationID, name, description string) (*repository.Project, error)
	GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error)
	ListProjects(ctx context.Context, organizationID string) ([]repository.Project, error)

	UpdateProject(ctx context.Context, organizationID, projectID, name, description string) (*repository.Project, error)
	DeleteProject(ctx context.Context, organizationID, projectID string) error
}

type ProjectHandler struct {
	projectService ProjectService
}

func NewProjectHandler(projectService ProjectService) *ProjectHandler {
	return &ProjectHandler{
		projectService: projectService,
	}
}

// CreateProject handles project creation.
func (h *ProjectHandler) CreateProject(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	var req CreateProjectRequest

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&req); err != nil {
		writeProjectError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Ensure that the request contains only one JSON value.
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeProjectError(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return
	}

	project, err := h.projectService.CreateProject(
		r.Context(),
		organizationID,
		req.Name,
		req.Description,
	)

	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidProjectName):
			writeProjectError(w, http.StatusBadRequest, "project name is required")

		case errors.Is(err, service.ErrInvalidOrganizationID):
			writeProjectError(w, http.StatusBadRequest, "invalid organization ID")

		case errors.Is(err, service.ErrProjectAlreadyExists):
			writeProjectError(w, http.StatusConflict, "a project with this name already exists")

		default:
			slog.Error("failed to create project", "error", err)
			writeProjectError(w, http.StatusInternalServerError, "failed to create project")
		}
		return
	}

	writeProjectJSON(w, http.StatusCreated, toProjectResponse(project))
}

// GetProjectByID handles retrieving a single project.
func (h *ProjectHandler) GetProjectByID(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	project, err := h.projectService.GetProjectByID(
		r.Context(),
		organizationID,
		projectID,
	)

	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidOrganizationID):
			writeProjectError(w, http.StatusBadRequest, "invalid organization ID")

		case errors.Is(err, service.ErrInvalidProjectID):
			writeProjectError(w, http.StatusBadRequest, "invalid project ID")

		case errors.Is(err, service.ErrProjectNotFound):
			writeProjectError(w, http.StatusNotFound, "project not found")

		default:
			slog.Error("failed to retrieve project", "error", err)
			writeProjectError(w, http.StatusInternalServerError, "failed to retrieve project")
		}
		return
	}

	writeProjectJSON(w, http.StatusOK, toProjectResponse(project))
}

// ListProjects handles retrieving all projects belonging to an organization.
func (h *ProjectHandler) ListProjects(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	projects, err := h.projectService.ListProjects(
		r.Context(),
		organizationID,
	)

	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidOrganizationID):
			writeProjectError(w, http.StatusBadRequest, "invalid organization ID")

		default:
			slog.Error("failed to list projects", "error", err)
			writeProjectError(w, http.StatusInternalServerError, "failed to retrieve projects")
		}
		return
	}

	// Ensure an empty result is represented as [] rather than null.
	responses := make([]ProjectResponse, 0, len(projects))

	for _, project := range projects {
		responses = append(responses, toProjectResponse(&project))
	}

	writeProjectJSON(w, http.StatusOK, responses)
}

// toProjectResponse converts the repository model into an API response DTO.
func toProjectResponse(project *repository.Project) ProjectResponse {

	return ProjectResponse{
		ID:             project.ID.String(),
		OrganizationID: project.OrganizationID.String(),
		Name:           project.Name,
		Description:    project.Description,
		CreatedAt:      project.CreatedAt.Time,
		UpdatedAt:      project.UpdatedAt.Time,
	}
}

// writeProjectJSON writes a JSON response.
func writeProjectJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode project response", "error", err)
	}
}

// writeProjectError writes a standardized JSON error response.
func writeProjectError(w http.ResponseWriter, status int, message string) {
	writeProjectJSON(w, status, ProjectErrorResponse{
		Error: message,
	})
}

// UpdateProject handles updating an existing project.
func (h *ProjectHandler) UpdateProject(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	var req UpdateProjectRequest

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&req); err != nil {
		writeProjectError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Ensure that the request contains only one JSON value.
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeProjectError(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return
	}

	project, err := h.projectService.UpdateProject(
		r.Context(),
		organizationID,
		projectID,
		req.Name,
		req.Description,
	)

	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidProjectName):
			writeProjectError(w, http.StatusBadRequest, "project name is required")

		case errors.Is(err, service.ErrInvalidOrganizationID):
			writeProjectError(w, http.StatusBadRequest, "invalid organization ID")

		case errors.Is(err, service.ErrInvalidProjectID):
			writeProjectError(w, http.StatusBadRequest, "invalid project ID")

		case errors.Is(err, service.ErrProjectNotFound):
			writeProjectError(w, http.StatusNotFound, "project not found")

		case errors.Is(err, service.ErrProjectAlreadyExists):
			writeProjectError(w, http.StatusConflict, "a project with this name already exists")

		default:
			slog.Error("failed to update project", "error", err)
			writeProjectError(w, http.StatusInternalServerError, "failed to update project")
		}

		return
	}

	writeProjectJSON(w, http.StatusOK, toProjectResponse(project))
}

// DeleteProject handles deleting an existing project.
func (h *ProjectHandler) DeleteProject(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	err := h.projectService.DeleteProject(
		r.Context(),
		organizationID,
		projectID,
	)

	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidOrganizationID):
			writeProjectError(w, http.StatusBadRequest, "invalid organization ID")

		case errors.Is(err, service.ErrInvalidProjectID):
			writeProjectError(w, http.StatusBadRequest, "invalid project ID")

		case errors.Is(err, service.ErrProjectNotFound):
			writeProjectError(w, http.StatusNotFound, "project not found")

		default:
			slog.Error("failed to delete project", "error", err)
			writeProjectError(w, http.StatusInternalServerError, "failed to delete project")
		}

		return
	}

	w.WriteHeader(http.StatusNoContent)
}

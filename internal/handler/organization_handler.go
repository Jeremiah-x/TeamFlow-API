package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type CreateOrganizationRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type UpdateOrganizationRequest struct {
	Name string                `json:"name"`
	Slug OptionalField[string] `json:"slug"`
}

type UpdateMemberRoleRequest struct {
	Role string `json:"role"`
}

type OrganizationResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type OrganizationMemberResponse struct {
	OrganizationID string    `json:"organization_id"`
	UserID         string    `json:"user_id"`
	Email          string    `json:"email"`
	FullName       string    `json:"full_name"`
	Role           string    `json:"role"`
	JoinedAt       time.Time `json:"joined_at"`
}

type ProjectMetricsResponse struct {
	Total  int `json:"total"`
	Active int `json:"active"`
}

type TaskStatusMetricsResponse struct {
	Todo       int `json:"todo"`
	InProgress int `json:"in_progress"`
	InReview   int `json:"in_review"`
	Completed  int `json:"completed"`
	Cancelled  int `json:"cancelled"`
}

type TaskPriorityMetricsResponse struct {
	Low    int `json:"low"`
	Medium int `json:"medium"`
	High   int `json:"high"`
	Urgent int `json:"urgent"`
}

type TaskMetricsResponse struct {
	Total      int                         `json:"total"`
	Overdue    int                         `json:"overdue"`
	DueToday   int                         `json:"due_today"`
	ByStatus   TaskStatusMetricsResponse   `json:"by_status"`
	ByPriority TaskPriorityMetricsResponse `json:"by_priority"`
}

type TeamMetricsResponse struct {
	TotalMembers int `json:"total_members"`
}

type DashboardMetricsResponse struct {
	Projects ProjectMetricsResponse `json:"projects"`
	Tasks    TaskMetricsResponse    `json:"tasks"`
	Team     TeamMetricsResponse    `json:"team"`
}

type OrganizationErrorResponse struct {
	Error string `json:"error"`
}

type OrganizationService interface {
	AuthorizeAction(ctx context.Context, userID, organizationID, action string) error
	CreateOrganization(ctx context.Context, creatorUserID, name, slug string) (*repository.Organization, error)
	ListUserOrganizations(ctx context.Context, userID string) ([]repository.Organization, error)
	GetOrganizationByID(ctx context.Context, organizationID string) (*repository.Organization, error)
	UpdateOrganization(ctx context.Context, organizationID, name string, slug service.Optional[string]) (*repository.Organization, error)
	DeleteOrganization(ctx context.Context, organizationID string) error
	ListMembers(ctx context.Context, organizationID string) ([]repository.OrganizationMember, error)
	GetMember(ctx context.Context, organizationID, userID string) (*repository.OrganizationMember, error)
	UpdateMemberRole(ctx context.Context, actorUserID, organizationID, targetUserID, role string) (*repository.OrganizationMember, error)
	RemoveMember(ctx context.Context, organizationID, targetUserID string) error
	LeaveOrganization(ctx context.Context, actorUserID, organizationID string) error
	GetDashboardMetrics(ctx context.Context, organizationID string) (*repository.OrganizationDashboardMetrics, error)
}

type OrganizationHandler struct {
	orgService OrganizationService
}

func NewOrganizationHandler(orgService OrganizationService) *OrganizationHandler {
	return &OrganizationHandler{
		orgService: orgService,
	}
}

func (h *OrganizationHandler) CreateOrganization(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeOrganizationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req CreateOrganizationRequest
	if !decodeOrgJSONBody(w, r, &req) {
		return
	}

	org, err := h.orgService.CreateOrganization(r.Context(), userID, req.Name, req.Slug)
	if err != nil {
		handleOrganizationServiceError(w, err, "create organization")
		return
	}

	writeOrganizationJSON(w, http.StatusCreated, toOrganizationResponse(org))
}

func (h *OrganizationHandler) ListOrganizations(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeOrganizationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	orgs, err := h.orgService.ListUserOrganizations(r.Context(), userID)
	if err != nil {
		handleOrganizationServiceError(w, err, "list organizations")
		return
	}

	responses := make([]OrganizationResponse, 0, len(orgs))
	for i := range orgs {
		responses = append(responses, toOrganizationResponse(&orgs[i]))
	}

	writeOrganizationJSON(w, http.StatusOK, responses)
}

func (h *OrganizationHandler) GetOrganizationByID(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	org, err := h.orgService.GetOrganizationByID(r.Context(), organizationID)
	if err != nil {
		handleOrganizationServiceError(w, err, "retrieve organization")
		return
	}

	writeOrganizationJSON(w, http.StatusOK, toOrganizationResponse(org))
}

func (h *OrganizationHandler) UpdateOrganization(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	var req UpdateOrganizationRequest
	if !decodeOrgJSONBody(w, r, &req) {
		return
	}

	org, err := h.orgService.UpdateOrganization(r.Context(), organizationID, req.Name, req.Slug.toServiceOptional())
	if err != nil {
		handleOrganizationServiceError(w, err, "update organization")
		return
	}

	writeOrganizationJSON(w, http.StatusOK, toOrganizationResponse(org))
}

func (h *OrganizationHandler) DeleteOrganization(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	if err := h.orgService.DeleteOrganization(r.Context(), organizationID); err != nil {
		handleOrganizationServiceError(w, err, "delete organization")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrganizationHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	members, err := h.orgService.ListMembers(r.Context(), organizationID)
	if err != nil {
		handleOrganizationServiceError(w, err, "list organization members")
		return
	}

	responses := make([]OrganizationMemberResponse, 0, len(members))
	for i := range members {
		responses = append(responses, toOrganizationMemberResponse(&members[i]))
	}

	writeOrganizationJSON(w, http.StatusOK, responses)
}

func (h *OrganizationHandler) GetMember(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	userID := chi.URLParam(r, "user_id")

	member, err := h.orgService.GetMember(r.Context(), organizationID, userID)
	if err != nil {
		handleOrganizationServiceError(w, err, "retrieve organization member")
		return
	}

	writeOrganizationJSON(w, http.StatusOK, toOrganizationMemberResponse(member))
}

func (h *OrganizationHandler) UpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeOrganizationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	targetUserID := chi.URLParam(r, "user_id")

	var req UpdateMemberRoleRequest
	if !decodeOrgJSONBody(w, r, &req) {
		return
	}

	member, err := h.orgService.UpdateMemberRole(r.Context(), actorUserID, organizationID, targetUserID, req.Role)
	if err != nil {
		handleOrganizationServiceError(w, err, "update member role")
		return
	}

	writeOrganizationJSON(w, http.StatusOK, toOrganizationMemberResponse(member))
}

func (h *OrganizationHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	targetUserID := chi.URLParam(r, "user_id")

	if err := h.orgService.RemoveMember(r.Context(), organizationID, targetUserID); err != nil {
		handleOrganizationServiceError(w, err, "remove organization member")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrganizationHandler) LeaveOrganization(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeOrganizationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")

	if err := h.orgService.LeaveOrganization(r.Context(), actorUserID, organizationID); err != nil {
		handleOrganizationServiceError(w, err, "leave organization")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrganizationHandler) GetDashboardMetrics(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	metrics, err := h.orgService.GetDashboardMetrics(r.Context(), organizationID)
	if err != nil {
		handleOrganizationServiceError(w, err, "retrieve dashboard metrics")
		return
	}

	writeOrganizationJSON(w, http.StatusOK, DashboardMetricsResponse{
		Projects: ProjectMetricsResponse{
			Total:  metrics.Projects.Total,
			Active: metrics.Projects.Active,
		},
		Tasks: TaskMetricsResponse{
			Total:    metrics.Tasks.Total,
			Overdue:  metrics.Tasks.Overdue,
			DueToday: metrics.Tasks.DueToday,
			ByStatus: TaskStatusMetricsResponse{
				Todo:       metrics.Tasks.ByStatus.Todo,
				InProgress: metrics.Tasks.ByStatus.InProgress,
				InReview:   metrics.Tasks.ByStatus.InReview,
				Completed:  metrics.Tasks.ByStatus.Completed,
				Cancelled:  metrics.Tasks.ByStatus.Cancelled,
			},
			ByPriority: TaskPriorityMetricsResponse{
				Low:    metrics.Tasks.ByPriority.Low,
				Medium: metrics.Tasks.ByPriority.Medium,
				High:   metrics.Tasks.ByPriority.High,
				Urgent: metrics.Tasks.ByPriority.Urgent,
			},
		},
		Team: TeamMetricsResponse{
			TotalMembers: metrics.Team.TotalMembers,
		},
	})
}

func decodeOrgJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeSingleJSONBody(w, r, dst)
}

func handleOrganizationServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidUserID):
		writeOrganizationError(w, http.StatusBadRequest, "invalid user ID")
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeOrganizationError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidOrganizationName):
		writeOrganizationError(w, http.StatusBadRequest, "organization name is required and must be at most 255 characters")
	case errors.Is(err, service.ErrInvalidOrganizationSlug):
		writeOrganizationError(w, http.StatusBadRequest, "invalid organization slug")
	case errors.Is(err, service.ErrInvalidRole):
		writeOrganizationError(w, http.StatusBadRequest, "invalid organization role")
	case errors.Is(err, service.ErrInsufficientPermissions):
		writeOrganizationError(w, http.StatusForbidden, "insufficient permissions")
	case errors.Is(err, service.ErrOrganizationNotFound):
		writeOrganizationError(w, http.StatusNotFound, "organization not found")
	case errors.Is(err, service.ErrMembershipNotFound):
		writeOrganizationError(w, http.StatusNotFound, "organization member not found")
	case errors.Is(err, service.ErrOrganizationSlugExists):
		writeOrganizationError(w, http.StatusConflict, "an organization with this slug already exists")
	case errors.Is(err, service.ErrLastAdmin):
		writeOrganizationError(w, http.StatusConflict, "cannot remove or demote the last organization administrator")
	default:
		slog.Error("failed to "+operation, "error", err)
		writeOrganizationError(w, http.StatusInternalServerError, "failed to "+operation)
	}
}

func toOrganizationResponse(org *repository.Organization) OrganizationResponse {
	return OrganizationResponse{
		ID:        org.ID.String(),
		Name:      org.Name,
		Slug:      org.Slug,
		CreatedAt: org.CreatedAt.Time,
		UpdatedAt: org.UpdatedAt.Time,
	}
}

func toOrganizationMemberResponse(member *repository.OrganizationMember) OrganizationMemberResponse {
	return OrganizationMemberResponse{
		OrganizationID: member.OrganizationID.String(),
		UserID:         member.UserID.String(),
		Email:          member.Email,
		FullName:       member.FullName,
		Role:           member.Role,
		JoinedAt:       member.JoinedAt.Time,
	}
}

func writeOrganizationJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode organization response", "error", err)
	}
}

func writeOrganizationError(w http.ResponseWriter, status int, message string) {
	writeOrganizationJSON(w, status, OrganizationErrorResponse{
		Error: message,
	})
}

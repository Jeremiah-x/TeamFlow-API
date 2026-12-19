package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type ActivityResponse struct {
	ID             string          `json:"id"`
	OrganizationID string          `json:"organization_id"`
	ActorID        *string         `json:"actor_id"`
	ActorName      string          `json:"actor_name"`
	EntityType     string          `json:"entity_type"`
	EntityID       string          `json:"entity_id"`
	Action         string          `json:"action"`
	Metadata       json.RawMessage `json:"metadata"`
	CreatedAt      time.Time       `json:"created_at"`
}

type ListActivitiesResponse struct {
	Data       []ActivityResponse `json:"data"`
	Pagination PaginationResponse `json:"pagination"`
}

type ActivityErrorResponse struct {
	Error string `json:"error"`
}

type ActivityService interface {
	ListOrganizationActivities(ctx context.Context, input service.ListActivitiesInput) (*service.ActivityListResult, error)
	ListProjectActivities(ctx context.Context, organizationID, projectID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error)
	ListTaskActivities(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.ActivityListResult, error)
}

type ActivityHandler struct {
	activityService ActivityService
}

func NewActivityHandler(activityService ActivityService) *ActivityHandler {
	return &ActivityHandler{
		activityService: activityService,
	}
}

func parsePaginationQuery(w http.ResponseWriter, r *http.Request) (*int, *int, bool) {
	q := r.URL.Query()

	var limitPtr *int
	if q.Has("limit") {
		val, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeActivityError(w, http.StatusBadRequest, "invalid limit query parameter")
			return nil, nil, false
		}
		limitPtr = &val
	}

	var offsetPtr *int
	if q.Has("offset") {
		val, err := strconv.Atoi(q.Get("offset"))
		if err != nil {
			writeActivityError(w, http.StatusBadRequest, "invalid offset query parameter")
			return nil, nil, false
		}
		offsetPtr = &val
	}

	return limitPtr, offsetPtr, true
}

func (h *ActivityHandler) ListOrganizationActivities(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")

	limitPtr, offsetPtr, ok := parsePaginationQuery(w, r)
	if !ok {
		return
	}

	q := r.URL.Query()
	res, err := h.activityService.ListOrganizationActivities(r.Context(), service.ListActivitiesInput{
		OrganizationID: organizationID,
		EntityType:     q.Get("entity_type"),
		ActorID:        q.Get("actor_id"),
		Action:         q.Get("action"),
		Limit:          limitPtr,
		Offset:         offsetPtr,
	})
	if err != nil {
		handleActivityServiceError(w, err, "list organization activities")
		return
	}

	writeActivityListResponse(w, res)
}

func (h *ActivityHandler) ListProjectActivities(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	limitPtr, offsetPtr, ok := parsePaginationQuery(w, r)
	if !ok {
		return
	}

	res, err := h.activityService.ListProjectActivities(r.Context(), organizationID, projectID, limitPtr, offsetPtr)
	if err != nil {
		handleActivityServiceError(w, err, "list project activities")
		return
	}

	writeActivityListResponse(w, res)
}

func (h *ActivityHandler) ListTaskActivities(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	limitPtr, offsetPtr, ok := parsePaginationQuery(w, r)
	if !ok {
		return
	}

	res, err := h.activityService.ListTaskActivities(r.Context(), organizationID, projectID, taskID, limitPtr, offsetPtr)
	if err != nil {
		handleActivityServiceError(w, err, "list task activities")
		return
	}

	writeActivityListResponse(w, res)
}

func writeActivityListResponse(w http.ResponseWriter, res *service.ActivityListResult) {
	items := make([]ActivityResponse, 0, len(res.Activities))
	for i := range res.Activities {
		items = append(items, toActivityResponse(&res.Activities[i]))
	}

	writeActivityJSON(w, http.StatusOK, ListActivitiesResponse{
		Data: items,
		Pagination: PaginationResponse{
			Limit:  res.Limit,
			Offset: res.Offset,
			Total:  res.Total,
		},
	})
}

func handleActivityServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeActivityError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidProjectID):
		writeActivityError(w, http.StatusBadRequest, "invalid project ID")
	case errors.Is(err, service.ErrInvalidTaskID):
		writeActivityError(w, http.StatusBadRequest, "invalid task ID")
	case errors.Is(err, service.ErrInvalidUserID):
		writeActivityError(w, http.StatusBadRequest, "invalid actor ID")
	case errors.Is(err, service.ErrInvalidPagination):
		writeActivityError(w, http.StatusBadRequest, "invalid pagination parameters")
	case errors.Is(err, service.ErrProjectNotFound):
		writeActivityError(w, http.StatusNotFound, "project not found")
	case errors.Is(err, service.ErrTaskNotFound):
		writeActivityError(w, http.StatusNotFound, "task not found")
	default:
		slog.Error("failed to "+operation, "error", err)
		writeActivityError(w, http.StatusInternalServerError, "failed to "+operation)
	}
}

func toActivityResponse(a *repository.OrganizationActivity) ActivityResponse {
	var actorID *string
	if a.ActorID.Valid {
		id := a.ActorID.String()
		actorID = &id
	}

	meta := json.RawMessage(a.Metadata)
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}

	return ActivityResponse{
		ID:             a.ID.String(),
		OrganizationID: a.OrganizationID.String(),
		ActorID:        actorID,
		ActorName:      a.ActorName,
		EntityType:     a.EntityType,
		EntityID:       a.EntityID.String(),
		Action:         a.Action,
		Metadata:       meta,
		CreatedAt:      a.CreatedAt.Time,
	}
}

func writeActivityJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode activity response", "error", err)
	}
}

func writeActivityError(w http.ResponseWriter, status int, message string) {
	writeActivityJSON(w, status, ActivityErrorResponse{
		Error: message,
	})
}

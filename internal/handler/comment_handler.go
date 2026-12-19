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
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type CreateCommentRequest struct {
	Content string `json:"content"`
}

type UpdateCommentRequest struct {
	Content string `json:"content"`
}

type CommentResponse struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	TaskID         string    `json:"task_id"`
	UserID         string    `json:"user_id"`
	AuthorName     string    `json:"author_name"`
	Content        string    `json:"content"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type ListCommentsResponse struct {
	Data       []CommentResponse  `json:"data"`
	Pagination PaginationResponse `json:"pagination"`
}

type CommentErrorResponse struct {
	Error string `json:"error"`
}

type CommentService interface {
	CreateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, content string) (*repository.TaskComment, error)
	ListComments(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.CommentListResult, error)
	UpdateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID, content string) (*repository.TaskComment, error)
	DeleteComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID string) error
}

type CommentHandler struct {
	commentService CommentService
}

func NewCommentHandler(commentService CommentService) *CommentHandler {
	return &CommentHandler{
		commentService: commentService,
	}
}

func (h *CommentHandler) CreateComment(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeCommentError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	var req CreateCommentRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	comment, err := h.commentService.CreateComment(r.Context(), actorUserID, organizationID, projectID, taskID, req.Content)
	if err != nil {
		handleCommentServiceError(w, err, "create comment")
		return
	}

	writeCommentJSON(w, http.StatusCreated, toCommentResponse(comment))
}

func (h *CommentHandler) ListComments(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	q := r.URL.Query()
	var limitPtr *int
	if q.Has("limit") {
		val, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeCommentError(w, http.StatusBadRequest, "invalid limit query parameter")
			return
		}
		limitPtr = &val
	}

	var offsetPtr *int
	if q.Has("offset") {
		val, err := strconv.Atoi(q.Get("offset"))
		if err != nil {
			writeCommentError(w, http.StatusBadRequest, "invalid offset query parameter")
			return
		}
		offsetPtr = &val
	}

	res, err := h.commentService.ListComments(r.Context(), organizationID, projectID, taskID, limitPtr, offsetPtr)
	if err != nil {
		handleCommentServiceError(w, err, "list comments")
		return
	}

	items := make([]CommentResponse, 0, len(res.Comments))
	for i := range res.Comments {
		items = append(items, toCommentResponse(&res.Comments[i]))
	}

	writeCommentJSON(w, http.StatusOK, ListCommentsResponse{
		Data: items,
		Pagination: PaginationResponse{
			Limit:  res.Limit,
			Offset: res.Offset,
			Total:  res.Total,
		},
	})
}

func (h *CommentHandler) UpdateComment(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeCommentError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")
	commentID := chi.URLParam(r, "comment_id")

	var req UpdateCommentRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	updated, err := h.commentService.UpdateComment(
		r.Context(),
		actorUserID,
		organizationID,
		projectID,
		taskID,
		commentID,
		req.Content,
	)
	if err != nil {
		handleCommentServiceError(w, err, "update comment")
		return
	}

	writeCommentJSON(w, http.StatusOK, toCommentResponse(updated))
}

func (h *CommentHandler) DeleteComment(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeCommentError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")
	commentID := chi.URLParam(r, "comment_id")

	if err := h.commentService.DeleteComment(r.Context(), actorUserID, organizationID, projectID, taskID, commentID); err != nil {
		handleCommentServiceError(w, err, "delete comment")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleCommentServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidUserID):
		writeCommentError(w, http.StatusBadRequest, "invalid user ID")
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeCommentError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidProjectID):
		writeCommentError(w, http.StatusBadRequest, "invalid project ID")
	case errors.Is(err, service.ErrInvalidTaskID):
		writeCommentError(w, http.StatusBadRequest, "invalid task ID")
	case errors.Is(err, service.ErrInvalidCommentID):
		writeCommentError(w, http.StatusBadRequest, "invalid comment ID")
	case errors.Is(err, service.ErrInvalidCommentContent):
		writeCommentError(w, http.StatusBadRequest, "comment content is required")
	case errors.Is(err, service.ErrInvalidPagination):
		writeCommentError(w, http.StatusBadRequest, "invalid pagination parameters")
	case errors.Is(err, service.ErrInsufficientPermissions),
		errors.Is(err, service.ErrMembershipNotFound):
		writeCommentError(w, http.StatusForbidden, "insufficient permissions")
	case errors.Is(err, service.ErrTaskNotFound):
		writeCommentError(w, http.StatusNotFound, "task not found")
	case errors.Is(err, service.ErrCommentNotFound):
		writeCommentError(w, http.StatusNotFound, "comment not found")
	default:
		slog.Error("failed to "+operation, "error", err)
		writeCommentError(w, http.StatusInternalServerError, "failed to "+operation)
	}
}

func toCommentResponse(c *repository.TaskComment) CommentResponse {
	return CommentResponse{
		ID:             c.ID.String(),
		OrganizationID: c.OrganizationID.String(),
		TaskID:         c.TaskID.String(),
		UserID:         c.UserID.String(),
		AuthorName:     c.AuthorName,
		Content:        c.Content,
		CreatedAt:      c.CreatedAt.Time,
		UpdatedAt:      c.UpdatedAt.Time,
	}
}

func writeCommentJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode comment response", "error", err)
	}
}

func writeCommentError(w http.ResponseWriter, status int, message string) {
	writeCommentJSON(w, status, CommentErrorResponse{
		Error: message,
	})
}

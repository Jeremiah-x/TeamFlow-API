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

type NotificationResponse struct {
	ID             string          `json:"id"`
	OrganizationID string          `json:"organization_id"`
	UserID         string          `json:"user_id"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	Body           string          `json:"body"`
	Data           json.RawMessage `json:"data"`
	ReadAt         *time.Time      `json:"read_at"`
	CreatedAt      time.Time       `json:"created_at"`
}

type ListNotificationsResponse struct {
	Data       []NotificationResponse `json:"data"`
	Pagination PaginationResponse     `json:"pagination"`
}

type NotificationErrorResponse struct {
	Error string `json:"error"`
}

type NotificationService interface {
	ListNotifications(ctx context.Context, input service.ListNotificationsInput) (*service.NotificationListResult, error)
	MarkAsRead(ctx context.Context, organizationID, userID, notificationID string) (*repository.Notification, error)
}

type NotificationHandler struct {
	notifService NotificationService
}

func NewNotificationHandler(notifService NotificationService) *NotificationHandler {
	return &NotificationHandler{notifService: notifService}
}

func (h *NotificationHandler) ListNotifications(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeNotificationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")

	q := r.URL.Query()
	var unreadOnly bool
	if q.Has("unread_only") {
		parsed, err := strconv.ParseBool(q.Get("unread_only"))
		if err != nil {
			writeNotificationError(w, http.StatusBadRequest, "invalid unread_only query parameter")
			return
		}
		unreadOnly = parsed
	}

	var limitPtr *int
	if q.Has("limit") {
		val, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeNotificationError(w, http.StatusBadRequest, "invalid limit query parameter")
			return
		}
		limitPtr = &val
	}

	var offsetPtr *int
	if q.Has("offset") {
		val, err := strconv.Atoi(q.Get("offset"))
		if err != nil {
			writeNotificationError(w, http.StatusBadRequest, "invalid offset query parameter")
			return
		}
		offsetPtr = &val
	}

	res, err := h.notifService.ListNotifications(r.Context(), service.ListNotificationsInput{
		OrganizationID: organizationID,
		UserID:         userID,
		UnreadOnly:     unreadOnly,
		Limit:          limitPtr,
		Offset:         offsetPtr,
	})
	if err != nil {
		handleNotificationServiceError(w, err, "list notifications")
		return
	}

	items := make([]NotificationResponse, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, toNotificationResponse(&res.Items[i]))
	}

	writeNotificationJSON(w, http.StatusOK, ListNotificationsResponse{
		Data: items,
		Pagination: PaginationResponse{
			Limit:  res.Limit,
			Offset: res.Offset,
			Total:  res.Total,
		},
	})
}

func (h *NotificationHandler) MarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeNotificationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	notificationID := chi.URLParam(r, "notification_id")

	updated, err := h.notifService.MarkAsRead(r.Context(), organizationID, userID, notificationID)
	if err != nil {
		handleNotificationServiceError(w, err, "mark notification read")
		return
	}

	writeNotificationJSON(w, http.StatusOK, toNotificationResponse(updated))
}

func toNotificationResponse(n *repository.Notification) NotificationResponse {
	data := json.RawMessage("{}")
	if len(n.Data) > 0 {
		data = json.RawMessage(n.Data)
	}

	var readAt *time.Time
	if n.ReadAt.Valid {
		t := n.ReadAt.Time
		readAt = &t
	}

	return NotificationResponse{
		ID:             n.ID.String(),
		OrganizationID: n.OrganizationID.String(),
		UserID:         n.UserID.String(),
		Type:           n.Type,
		Title:          n.Title,
		Body:           n.Body,
		Data:           data,
		ReadAt:         readAt,
		CreatedAt:      n.CreatedAt.Time,
	}
}

func handleNotificationServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeNotificationError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidUserID):
		writeNotificationError(w, http.StatusBadRequest, "invalid user ID")
	case errors.Is(err, service.ErrInvalidNotificationID):
		writeNotificationError(w, http.StatusBadRequest, "invalid notification ID")
	case errors.Is(err, service.ErrInvalidPagination):
		writeNotificationError(w, http.StatusBadRequest, "invalid pagination parameters")
	case errors.Is(err, service.ErrNotificationNotFound):
		writeNotificationError(w, http.StatusNotFound, "notification not found")
	default:
		slog.Error("unexpected error in notification handler", "operation", operation, "error", err)
		writeNotificationError(w, http.StatusInternalServerError, "internal server error")
	}
}

func writeNotificationError(w http.ResponseWriter, status int, msg string) {
	writeNotificationJSON(w, status, NotificationErrorResponse{Error: msg})
}

func writeNotificationJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("failed to encode notification JSON response", "error", err)
	}
}

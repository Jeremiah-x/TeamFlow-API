package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeNotificationService struct {
	listRes    *service.NotificationListResult
	listErr    error
	readNotif  *repository.Notification
	readErr    error
	lastInput  service.ListNotificationsInput
	lastReadID string
}

func (f *fakeNotificationService) ListNotifications(ctx context.Context, input service.ListNotificationsInput) (*service.NotificationListResult, error) {
	f.lastInput = input
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listRes, nil
}

func (f *fakeNotificationService) MarkAsRead(ctx context.Context, organizationID, userID, notificationID string) (*repository.Notification, error) {
	f.lastReadID = notificationID
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.readNotif, nil
}

func TestNotificationHandler(t *testing.T) {
	var orgUUID, userUUID, notifUUID pgtype.UUID
	_ = orgUUID.Scan("11111111-1111-1111-1111-111111111111")
	_ = userUUID.Scan("22222222-2222-2222-2222-222222222222")
	_ = notifUUID.Scan("33333333-3333-3333-3333-333333333333")
	now := time.Now().UTC()

	t.Run("ListNotifications success with unread_only and pagination", func(t *testing.T) {
		svc := &fakeNotificationService{
			listRes: &service.NotificationListResult{
				Items: []repository.Notification{{
					ID:             notifUUID,
					OrganizationID: orgUUID,
					UserID:         userUUID,
					Type:           "task.assigned",
					Title:          "Task assigned",
					Body:           "Body",
					Data:           []byte(`{"entity_id":"44444444-4444-4444-4444-444444444444"}`),
					CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
				}},
				Limit:  10,
				Offset: 5,
				Total:  1,
			},
		}
		h := handler.NewNotificationHandler(svc)

		r := chi.NewRouter()
		r.Get("/organizations/{organization_id}/notifications", h.ListNotifications)

		req := httptest.NewRequest(http.MethodGet, "/organizations/"+orgUUID.String()+"/notifications?unread_only=true&limit=10&offset=5", nil)
		req = req.WithContext(auth.ContextWithUserID(req.Context(), userUUID.String()))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !svc.lastInput.UnreadOnly || svc.lastInput.UserID != userUUID.String() {
			t.Fatalf("expected authenticated userID and unread_only=true, got %+v", svc.lastInput)
		}

		var body handler.ListNotificationsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.Pagination.Total != 1 || len(body.Data) != 1 || body.Data[0].ReadAt != nil {
			t.Fatalf("unexpected response body: %+v", body)
		}
	})

	t.Run("ListNotifications invalid unread_only returns 400", func(t *testing.T) {
		h := handler.NewNotificationHandler(&fakeNotificationService{})
		r := chi.NewRouter()
		r.Get("/organizations/{organization_id}/notifications", h.ListNotifications)

		req := httptest.NewRequest(http.MethodGet, "/organizations/"+orgUUID.String()+"/notifications?unread_only=maybe", nil)
		req = req.WithContext(auth.ContextWithUserID(req.Context(), userUUID.String()))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("MarkNotificationRead success and not found", func(t *testing.T) {
		svc := &fakeNotificationService{
			readNotif: &repository.Notification{
				ID:             notifUUID,
				OrganizationID: orgUUID,
				UserID:         userUUID,
				Type:           "task.assigned",
				Title:          "Task assigned",
				Body:           "Body",
				ReadAt:         pgtype.Timestamptz{Time: now, Valid: true},
				CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
			},
		}
		h := handler.NewNotificationHandler(svc)
		r := chi.NewRouter()
		r.Patch("/organizations/{organization_id}/notifications/{notification_id}/read", h.MarkNotificationRead)

		req := httptest.NewRequest(http.MethodPatch, "/organizations/"+orgUUID.String()+"/notifications/"+notifUUID.String()+"/read", nil)
		req = req.WithContext(auth.ContextWithUserID(req.Context(), userUUID.String()))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		svc.readErr = service.ErrNotificationNotFound
		req2 := httptest.NewRequest(http.MethodPatch, "/organizations/"+orgUUID.String()+"/notifications/"+notifUUID.String()+"/read", nil)
		req2 = req2.WithContext(auth.ContextWithUserID(req2.Context(), userUUID.String()))
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)

		if rec2.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec2.Code)
		}
	})

	t.Run("Missing authenticated user returns 401", func(t *testing.T) {
		h := handler.NewNotificationHandler(&fakeNotificationService{})
		r := chi.NewRouter()
		r.Get("/organizations/{organization_id}/notifications", h.ListNotifications)

		req := httptest.NewRequest(http.MethodGet, "/organizations/"+orgUUID.String()+"/notifications", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})
}

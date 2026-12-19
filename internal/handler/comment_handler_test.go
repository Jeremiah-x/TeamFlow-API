package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeCommentService struct {
	Comment     *repository.TaskComment
	ListResult  *service.CommentListResult
	Err         error
	CreateCalls int
	ListCalls   int
	UpdateCalls int
	DeleteCalls int
}

func (f *FakeCommentService) CreateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, content string) (*repository.TaskComment, error) {
	f.CreateCalls++
	return f.Comment, f.Err
}

func (f *FakeCommentService) ListComments(ctx context.Context, organizationID, projectID, taskID string, limitPtr, offsetPtr *int) (*service.CommentListResult, error) {
	f.ListCalls++
	return f.ListResult, f.Err
}

func (f *FakeCommentService) UpdateComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID, content string) (*repository.TaskComment, error) {
	f.UpdateCalls++
	return f.Comment, f.Err
}

func (f *FakeCommentService) DeleteComment(ctx context.Context, actorUserID, organizationID, projectID, taskID, commentID string) error {
	f.DeleteCalls++
	return f.Err
}

func newCommentTestRouter(svc *FakeCommentService) http.Handler {
	h := handler.NewCommentHandler(svc)
	r := chi.NewRouter()

	r.Post("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments", h.CreateComment)
	r.Get("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments", h.ListComments)
	r.Put("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments/{comment_id}", h.UpdateComment)
	r.Delete("/organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments/{comment_id}", h.DeleteComment)

	return r
}

func sampleComment() *repository.TaskComment {
	now := time.Date(2026, 12, 19, 15, 30, 0, 0, time.UTC)
	return &repository.TaskComment{
		ID:             pgtype.UUID{Bytes: [16]byte{0x66}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x11}, Valid: true},
		TaskID:         pgtype.UUID{Bytes: [16]byte{0x33}, Valid: true},
		UserID:         pgtype.UUID{Bytes: [16]byte{0x44}, Valid: true},
		AuthorName:     "Jane Doe",
		Content:        "Ready for review",
		CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		UpdatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
	}
}

func TestCommentHandler(t *testing.T) {
	const actorID = "44444444-4444-4444-4444-444444444444"
	const commentID = "66666666-6666-6666-6666-666666666666"
	base := taskBasePath() + "/" + testTaskID + "/comments"

	t.Run("CRUD endpoints succeed", func(t *testing.T) {
		c := sampleComment()
		svc := &FakeCommentService{
			Comment: c,
			ListResult: &service.CommentListResult{
				Comments: []repository.TaskComment{*c},
				Limit:    20,
				Offset:   0,
				Total:    1,
			},
		}
		r := newCommentTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodPost, base, `{"content":"Ready for review"}`, actorID)
		if rec.Code != http.StatusCreated || svc.CreateCalls != 1 {
			t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
		}

		rec = executeAuthedOrgRequest(r, http.MethodGet, base, "", actorID)
		if rec.Code != http.StatusOK || svc.ListCalls != 1 {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var listResp handler.ListCommentsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || len(listResp.Data) != 1 || listResp.Pagination.Total != 1 {
			t.Fatalf("unexpected list response: %s (%v)", rec.Body.String(), err)
		}

		rec = executeAuthedOrgRequest(r, http.MethodPut, base+"/"+commentID, `{"content":"Edited"}`, actorID)
		if rec.Code != http.StatusOK || svc.UpdateCalls != 1 {
			t.Fatalf("expected 200 on update, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodDelete, base+"/"+commentID, "", actorID)
		if rec.Code != http.StatusNoContent || svc.DeleteCalls != 1 {
			t.Fatalf("expected 204 on delete, got %d", rec.Code)
		}
	})

	t.Run("maps validation, forbidden, not found, and internal errors", func(t *testing.T) {
		svc := &FakeCommentService{}
		r := newCommentTestRouter(svc)

		// Bad query param -> 400
		rec := executeAuthedOrgRequest(r, http.MethodGet, base+"?limit=nope", "", actorID)
		if rec.Code != http.StatusBadRequest || svc.ListCalls != 0 {
			t.Fatalf("expected 400 for bad limit, got %d", rec.Code)
		}

		cases := []struct {
			err        error
			wantStatus int
		}{
			{service.ErrInvalidCommentContent, http.StatusBadRequest},
			{service.ErrInsufficientPermissions, http.StatusForbidden},
			{service.ErrCommentNotFound, http.StatusNotFound},
			{service.ErrTaskNotFound, http.StatusNotFound},
			{errors.New("secret sql panic"), http.StatusInternalServerError},
		}

		for _, tc := range cases {
			svc.Err = tc.err
			rec := executeAuthedOrgRequest(r, http.MethodPut, base+"/"+commentID, `{"content":"Test"}`, actorID)
			if rec.Code != tc.wantStatus {
				t.Errorf("for err %v: expected %d, got %d", tc.err, tc.wantStatus, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "secret sql panic") {
				t.Errorf("leaked internal error details")
			}
		}
	})
}

package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeInvitationService struct {
	InviteResult *service.InviteMemberResult
	ListResult   []repository.OrganizationInvitation
	PreviewInv   *repository.OrganizationInvitation
	AcceptResult *repository.OrganizationMember
	Err          error

	InviteCalls  int
	ListCalls    int
	RevokeCalls  int
	AcceptCalls  int
	PreviewCalls int
}

func (f *FakeInvitationService) InviteMember(ctx context.Context, actorUserID, organizationID, email, role string) (*service.InviteMemberResult, error) {
	f.InviteCalls++
	return f.InviteResult, f.Err
}

func (f *FakeInvitationService) ListInvitations(ctx context.Context, actorUserID, organizationID string) ([]repository.OrganizationInvitation, error) {
	f.ListCalls++
	return f.ListResult, f.Err
}

func (f *FakeInvitationService) RevokeInvitation(ctx context.Context, actorUserID, organizationID, invitationID string) error {
	f.RevokeCalls++
	return f.Err
}

func (f *FakeInvitationService) AcceptInvitation(ctx context.Context, actorUserID, rawToken string) (*repository.OrganizationMember, error) {
	f.AcceptCalls++
	return f.AcceptResult, f.Err
}

func (f *FakeInvitationService) GetInvitationByToken(ctx context.Context, rawToken string) (*repository.OrganizationInvitation, error) {
	f.PreviewCalls++
	return f.PreviewInv, f.Err
}

func newInvitationTestRouter(svc *FakeInvitationService) http.Handler {
	h := handler.NewInvitationHandler(svc)
	r := chi.NewRouter()

	r.Post("/organizations/{organization_id}/invitations", h.InviteMember)
	r.Get("/organizations/{organization_id}/invitations", h.ListInvitations)
	r.Delete("/organizations/{organization_id}/invitations/{invitation_id}", h.RevokeInvitation)
	r.Get("/invitations/{token}", h.GetInvitationByToken)
	r.Post("/invitations/accept", h.AcceptInvitation)
	r.Post("/invitations/{token}/accept", h.AcceptInvitationByToken)

	return r
}

func sampleInvitation() *repository.OrganizationInvitation {
	now := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	return &repository.OrganizationInvitation{
		ID:             pgtype.UUID{Bytes: [16]byte{0x55}, Valid: true},
		OrganizationID: pgtype.UUID{Bytes: [16]byte{0x11}, Valid: true},
		Email:          "newuser@example.com",
		Role:           "member",
		TokenHash:      "secret-token-hash",
		InvitedBy:      pgtype.UUID{Bytes: [16]byte{0x22}, Valid: true},
		ExpiresAt:      pgtype.Timestamptz{Time: now.Add(7 * 24 * time.Hour), Valid: true},
		CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
	}
}

func TestInvitationHandler(t *testing.T) {
	const (
		actorID = "11111111-1111-1111-1111-111111111111"
		orgID   = "22222222-2222-2222-2222-222222222222"
		invID   = "33333333-3333-3333-3333-333333333333"
	)

	t.Run("invite member creates invitation and never leaks token hash", func(t *testing.T) {
		inv := sampleInvitation()
		svc := &FakeInvitationService{
			InviteResult: &service.InviteMemberResult{
				Invitation:     inv,
				RawToken:       "raw-token-123",
				DeliveryStatus: "deferred",
			},
		}
		r := newInvitationTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodPost, "/organizations/"+orgID+"/invitations", `{"email":"newuser@example.com","role":"member"}`, actorID)
		if rec.Code != http.StatusCreated || svc.InviteCalls != 1 {
			t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "secret-token-hash") {
			t.Fatal("response leaked token_hash")
		}

		var resp handler.CreateInvitationResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Token != "raw-token-123" || resp.DeliveryStatus != "deferred" {
			t.Errorf("unexpected create response: %+v", resp)
		}
	})

	t.Run("list, revoke, and accept", func(t *testing.T) {
		inv := sampleInvitation()
		svc := &FakeInvitationService{
			ListResult:   []repository.OrganizationInvitation{*inv},
			AcceptResult: sampleMember(),
		}
		r := newInvitationTestRouter(svc)

		rec := executeAuthedOrgRequest(r, http.MethodGet, "/organizations/"+orgID+"/invitations", "", actorID)
		if rec.Code != http.StatusOK || svc.ListCalls != 1 {
			t.Fatalf("expected 200 on list, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "secret-token-hash") {
			t.Fatal("list response leaked token_hash")
		}

		rec = executeAuthedOrgRequest(r, http.MethodDelete, "/organizations/"+orgID+"/invitations/"+invID, "", actorID)
		if rec.Code != http.StatusNoContent || svc.RevokeCalls != 1 {
			t.Fatalf("expected 204 on revoke, got %d", rec.Code)
		}

		rec = executeAuthedOrgRequest(r, http.MethodPost, "/invitations/accept", `{"token":"raw-token-123"}`, actorID)
		if rec.Code != http.StatusOK || svc.AcceptCalls != 1 {
			t.Fatalf("expected 200 on accept, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("error mappings and missing auth", func(t *testing.T) {
		svc := &FakeInvitationService{}
		r := newInvitationTestRouter(svc)

		req := httptest.NewRequest(http.MethodPost, "/invitations/accept", strings.NewReader(`{"token":"abc"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 when user missing from context, got %d", rec.Code)
		}

		// Explicit context check for status mappings
		cases := []struct {
			err        error
			wantStatus int
		}{
			{service.ErrInvalidInvitationToken, http.StatusBadRequest},
			{service.ErrInvitationExpired, http.StatusBadRequest},
			{service.ErrInvitationEmailMismatch, http.StatusForbidden},
			{service.ErrInvitationNotFound, http.StatusNotFound},
			{service.ErrInvitationRevoked, http.StatusConflict},
			{service.ErrInvitationAlreadyAccepted, http.StatusConflict},
			{errors.New("secret db error"), http.StatusInternalServerError},
		}

		for _, tc := range cases {
			svc.Err = tc.err
			req := httptest.NewRequest(http.MethodPost, "/invitations/accept", strings.NewReader(`{"token":"abc"}`))
			req = req.WithContext(middleware.ContextWithUserID(req.Context(), actorID))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("for err %v: expected %d, got %d (%s)", tc.err, tc.wantStatus, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "secret db error") {
				t.Errorf("leaked internal error details")
			}
		}
	})

	t.Run("GET /invitations/{token} and POST /invitations/{token}/accept", func(t *testing.T) {
		inv := sampleInvitation()
		inv.OrganizationName = "Acme Studio"
		svc := &FakeInvitationService{
			PreviewInv:   inv,
			AcceptResult: sampleMember(),
		}
		r := newInvitationTestRouter(svc)

		// Public GET /invitations/{token} succeeds without auth and omits token hash.
		req := httptest.NewRequest(http.MethodGet, "/invitations/raw-token-xyz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || svc.PreviewCalls != 1 {
			t.Fatalf("expected 200 on token preview, got %d (%s)", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "secret-token-hash") {
			t.Fatal("preview leaked token_hash")
		}

		var preview handler.InvitationPreviewResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if preview.OrganizationName != "Acme Studio" || preview.Status != "pending" {
			t.Fatalf("unexpected preview payload: %+v", preview)
		}

		// POST /invitations/{token}/accept requires auth and returns member on success.
		unauthReq := httptest.NewRequest(http.MethodPost, "/invitations/raw-token-xyz/accept", nil)
		unauthRec := httptest.NewRecorder()
		r.ServeHTTP(unauthRec, unauthReq)
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 when unauthenticated, got %d", unauthRec.Code)
		}

		acceptRec := executeAuthedOrgRequest(r, http.MethodPost, "/invitations/raw-token-xyz/accept", "", actorID)
		if acceptRec.Code != http.StatusOK || svc.AcceptCalls != 1 {
			t.Fatalf("expected 200 on POST /invitations/{token}/accept, got %d (%s)", acceptRec.Code, acceptRec.Body.String())
		}
	})
}

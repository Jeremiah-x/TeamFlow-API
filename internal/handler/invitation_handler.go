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

type InviteMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type AcceptInvitationRequest struct {
	Token string `json:"token"`
}

type InvitationResponse struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	Email          string     `json:"email"`
	Role           string     `json:"role"`
	InvitedBy      *string    `json:"invited_by"`
	ExpiresAt      time.Time  `json:"expires_at"`
	AcceptedAt     *time.Time `json:"accepted_at"`
	RevokedAt      *time.Time `json:"revoked_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type CreateInvitationResponse struct {
	InvitationResponse
	DeliveryStatus string `json:"delivery_status"`
	Token          string `json:"token,omitempty"`
}

type InvitationErrorResponse struct {
	Error string `json:"error"`
}

type InvitationService interface {
	InviteMember(ctx context.Context, actorUserID, organizationID, email, role string) (*service.InviteMemberResult, error)
	ListInvitations(ctx context.Context, actorUserID, organizationID string) ([]repository.OrganizationInvitation, error)
	RevokeInvitation(ctx context.Context, actorUserID, organizationID, invitationID string) error
	AcceptInvitation(ctx context.Context, actorUserID, rawToken string) (*repository.OrganizationMember, error)
}

type InvitationHandler struct {
	invService InvitationService
}

func NewInvitationHandler(invService InvitationService) *InvitationHandler {
	return &InvitationHandler{
		invService: invService,
	}
}

func (h *InvitationHandler) InviteMember(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeInvitationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")

	var req InviteMemberRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	res, err := h.invService.InviteMember(r.Context(), actorUserID, organizationID, req.Email, req.Role)
	if err != nil {
		handleInvitationServiceError(w, err, "create invitation")
		return
	}

	writeInvitationJSON(w, http.StatusCreated, CreateInvitationResponse{
		InvitationResponse: toInvitationResponse(res.Invitation),
		DeliveryStatus:     res.DeliveryStatus,
		Token:              res.RawToken,
	})
}

func (h *InvitationHandler) ListInvitations(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeInvitationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")

	invitations, err := h.invService.ListInvitations(r.Context(), actorUserID, organizationID)
	if err != nil {
		handleInvitationServiceError(w, err, "list invitations")
		return
	}

	responses := make([]InvitationResponse, 0, len(invitations))
	for i := range invitations {
		responses = append(responses, toInvitationResponse(&invitations[i]))
	}

	writeInvitationJSON(w, http.StatusOK, responses)
}

func (h *InvitationHandler) RevokeInvitation(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeInvitationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	organizationID := chi.URLParam(r, "organization_id")
	invitationID := chi.URLParam(r, "invitation_id")

	if err := h.invService.RevokeInvitation(r.Context(), actorUserID, organizationID, invitationID); err != nil {
		handleInvitationServiceError(w, err, "revoke invitation")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *InvitationHandler) AcceptInvitation(w http.ResponseWriter, r *http.Request) {
	actorUserID, ok := middleware.GetUserID(r.Context())
	if !ok || actorUserID == "" {
		writeInvitationError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req AcceptInvitationRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	member, err := h.invService.AcceptInvitation(r.Context(), actorUserID, req.Token)
	if err != nil {
		handleInvitationServiceError(w, err, "accept invitation")
		return
	}

	writeInvitationJSON(w, http.StatusOK, toOrganizationMemberResponse(member))
}

func handleInvitationServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidUserID):
		writeInvitationError(w, http.StatusBadRequest, "invalid user ID")
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeInvitationError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidInvitationID):
		writeInvitationError(w, http.StatusBadRequest, "invalid invitation ID")
	case errors.Is(err, service.ErrInvalidInvitationEmail):
		writeInvitationError(w, http.StatusBadRequest, "invalid invitation email")
	case errors.Is(err, service.ErrInvalidRole):
		writeInvitationError(w, http.StatusBadRequest, "invalid organization role")
	case errors.Is(err, service.ErrInvalidInvitationToken):
		writeInvitationError(w, http.StatusBadRequest, "invitation token is required")
	case errors.Is(err, service.ErrInvitationExpired):
		writeInvitationError(w, http.StatusBadRequest, "invitation has expired")
	case errors.Is(err, service.ErrInsufficientPermissions),
		errors.Is(err, service.ErrMembershipNotFound),
		errors.Is(err, service.ErrInvitationEmailMismatch):
		writeInvitationError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrInvitationNotFound),
		errors.Is(err, service.ErrUserNotFound):
		writeInvitationError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrInvitationAlreadyExists),
		errors.Is(err, service.ErrInvitationRevoked),
		errors.Is(err, service.ErrInvitationAlreadyAccepted),
		errors.Is(err, service.ErrAlreadyOrganizationMember):
		writeInvitationError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("failed to "+operation, "error", err)
		writeInvitationError(w, http.StatusInternalServerError, "failed to "+operation)
	}
}

func toInvitationResponse(inv *repository.OrganizationInvitation) InvitationResponse {
	var invitedBy *string
	if inv.InvitedBy.Valid {
		id := inv.InvitedBy.String()
		invitedBy = &id
	}

	var acceptedAt *time.Time
	if inv.AcceptedAt.Valid {
		t := inv.AcceptedAt.Time
		acceptedAt = &t
	}

	var revokedAt *time.Time
	if inv.RevokedAt.Valid {
		t := inv.RevokedAt.Time
		revokedAt = &t
	}

	return InvitationResponse{
		ID:             inv.ID.String(),
		OrganizationID: inv.OrganizationID.String(),
		Email:          inv.Email,
		Role:           inv.Role,
		InvitedBy:      invitedBy,
		ExpiresAt:      inv.ExpiresAt.Time,
		AcceptedAt:     acceptedAt,
		RevokedAt:      revokedAt,
		CreatedAt:      inv.CreatedAt.Time,
	}
}

func writeInvitationJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode invitation response", "error", err)
	}
}

func writeInvitationError(w http.ResponseWriter, status int, message string) {
	writeInvitationJSON(w, status, InvitationErrorResponse{
		Error: message,
	})
}

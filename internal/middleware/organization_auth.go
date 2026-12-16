package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type OrganizationAuthorizer interface {
	AuthorizeAction(ctx context.Context, userID, organizationID, action string) error
}

func OrganizationAuthMiddleware(orgService OrganizationAuthorizer, action string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID, ok := GetUserID(r.Context())
			if !ok || userID == "" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			orgID := chi.URLParam(r, "organization_id")

			if orgID == "" {
				http.Error(w, "Organization ID is required", http.StatusBadRequest)
				return
			}

			err := orgService.AuthorizeAction(r.Context(), userID, orgID, action)

			if err != nil {
				if errors.Is(err, service.ErrInsufficientPermissions) || errors.Is(err, service.ErrMembershipNotFound) {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
				http.Error(w, "An unexpected error occurred", http.StatusInternalServerError)
				slog.Error(err.Error())
				return
			}

			h.ServeHTTP(w, r)

		})
	}
}

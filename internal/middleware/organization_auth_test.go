package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeOrganizationAuthorizer struct {
	Err            error
	CallCount      int
	UserID         string
	OrganizationID string
	Action         string
}

func (o *FakeOrganizationAuthorizer) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	o.CallCount++
	if o.Err != nil {
		return o.Err
	}

	return nil
}

func TestOrganizationAuthMiddleware(t *testing.T) {
	tests := []struct {
		name              string
		err               error
		expectedStatus    int
		userID            string
		orgID             string
		expectNext        bool
		expectedCallCount int
	}{
		{
			name:              "missing user id",
			err:               service.ErrInsufficientPermissions,
			expectedStatus:    http.StatusUnauthorized,
			expectNext:        false,
			expectedCallCount: 0,
		},
		{
			name:              "empty user id",
			err:               service.ErrInsufficientPermissions,
			expectedStatus:    http.StatusUnauthorized,
			userID:            "",
			expectNext:        false,
			expectedCallCount: 0,
		},
		{
			name:              "missing org id",
			err:               service.ErrNoOrganizationIDProvided,
			expectedStatus:    http.StatusBadRequest,
			userID:            "3b84acc2-65e2-4cb0-9eda-045525aa846f",
			expectNext:        false,
			expectedCallCount: 0,
		},
		{
			name:              "success",
			err:               nil,
			userID:            "3b84acc2-65e2-4cb0-9eda-045525aa846f",
			orgID:             "3b434sds-ae11-43b0-9ere-435525aa43d3",
			expectedStatus:    http.StatusOK,
			expectNext:        true,
			expectedCallCount: 1,
		},
		{
			name:              "membership not found",
			err:               service.ErrMembershipNotFound,
			expectedStatus:    http.StatusForbidden,
			userID:            "3b84acc2-65e2-4cb0-9eda-045525aa846f",
			orgID:             "3b434sds-ae11-43b0-9ere-435525aa43d3",
			expectNext:        false,
			expectedCallCount: 1,
		},
		{
			name:              "insufficient permissions",
			err:               service.ErrInsufficientPermissions,
			expectedStatus:    http.StatusForbidden,
			userID:            "3b84acc2-65e2-4cb0-9eda-045525aa846f",
			orgID:             "3b434sds-ae11-43b0-9ere-435525aa43d3",
			expectNext:        false,
			expectedCallCount: 1,
		},
		{
			name:              "unexpected service error",
			err:               errors.New("unexpected server error"),
			expectedStatus:    http.StatusInternalServerError,
			userID:            "3b84acc2-65e2-4cb0-9eda-045525aa846f",
			orgID:             "3b434sds-ae11-43b0-9ere-435525aa43d3",
			expectNext:        false,
			expectedCallCount: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := chi.NewRouter()
			fkOrgAuth := &FakeOrganizationAuthorizer{
				Err:            tc.err,
				UserID:         tc.userID,
				OrganizationID: tc.orgID,
			}

			nextCalled := false
			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			})

			handler := middleware.OrganizationAuthMiddleware(fkOrgAuth, "")(nextHandler)

			r.Get("/protected/{organization_id}", handler.ServeHTTP)
			r.Get("/protected/", handler.ServeHTTP)

			req := httptest.NewRequest(http.MethodGet, "/protected/"+tc.orgID, nil)

			if tc.userID != "" {
				ctx := middleware.ContextWithUserID(req.Context(), tc.userID)
				req = req.WithContext(ctx)
			}

			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != tc.expectedStatus {
				t.Fatalf("expected %v, got %v", tc.expectedStatus, rec.Code)
			}

			if nextCalled != tc.expectNext {
				t.Fatalf("expected nextHandler called=%v, got %v", tc.expectNext, nextCalled)
			}

			if fkOrgAuth.CallCount != tc.expectedCallCount {
				t.Fatalf("expected to be called %v time(s), got called %v time(s)", tc.expectedCallCount, fkOrgAuth.CallCount)
			}

			if tc.userID != fkOrgAuth.UserID {
				t.Fatalf("expected %v, got %v", tc.userID, fkOrgAuth.UserID)
			}

			if tc.orgID != fkOrgAuth.OrganizationID {
				t.Fatalf("expected %v, got %v", tc.orgID, fkOrgAuth.OrganizationID)
			}

		})
	}
}

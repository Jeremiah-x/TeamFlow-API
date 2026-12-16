package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

const (
	testJWTSecret = "test-secret-key-for-teamflow"
	testUserID    = "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	testOrgID     = "3b434sds-ae11-43b0-9ere-435525aa43d3"
)

type FakeOrganizationAuthorizer struct {
	Err            error
	CallCount      int
	UserID         string
	OrganizationID string
	Action         string
}

func (f *FakeOrganizationAuthorizer) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	f.CallCount++
	f.UserID = userID
	f.OrganizationID = organizationID
	f.Action = action

	return f.Err
}

type FakePinger struct{}

func (f *FakePinger) Ping(ctx context.Context) error {
	return nil
}

func TestOrganizationMiddlewareChain(t *testing.T) {
	tests := []struct {
		name           string
		token          string
		authorizerErr  error
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "successful authorization",
			token:          "valid",
			expectedStatus: http.StatusCreated,
			expectedCalls:  1,
		},
		{
			name:           "missing JWT",
			token:          "",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "invalid JWT",
			token:          "invalid",
			expectedStatus: http.StatusUnauthorized,
			expectedCalls:  0,
		},
		{
			name:           "membership not found",
			token:          "valid",
			authorizerErr:  service.ErrMembershipNotFound,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "insufficient permissions",
			token:          "valid",
			authorizerErr:  service.ErrInsufficientPermissions,
			expectedStatus: http.StatusForbidden,
			expectedCalls:  1,
		},
		{
			name:           "unexpected authorization error",
			token:          "valid",
			authorizerErr:  errors.New("database connection failed"),
			expectedStatus: http.StatusInternalServerError,
			expectedCalls:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeAuthorizer := FakeOrganizationAuthorizer{
				Err: tc.authorizerErr,
			}

			router := server.NewRouter(
				&FakePinger{},
				&handler.AuthHandler{},
				&fakeAuthorizer,
				testJWTSecret,
			)

			req := httptest.NewRequest(
				http.MethodPost,
				"/organizations/"+testOrgID+"/projects",
				nil,
			)

			if tc.token == "valid" {
				token, err := auth.GenerateAccessToken(
					testUserID,
					testJWTSecret,
				)
				if err != nil {
					t.Fatalf("failed to generate JWT: %v", err)
				}

				req.Header.Set("Authorization", "Bearer "+token)
			} else if tc.token == "invalid" {
				req.Header.Set("Authorization", "Bearer invalid-token")
			}

			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tc.expectedStatus {
				t.Fatalf(
					"expected status %d, got %d; response: %s",
					tc.expectedStatus,
					rec.Code,
					rec.Body.String(),
				)
			}

			if tc.name == "successful authorization" {
				if rec.Body.String() != "project handler reached" {
					t.Fatalf("expected project handler to execute, got %q", rec.Body.String())
				}
			}

			if fakeAuthorizer.CallCount != tc.expectedCalls {
				t.Fatalf(
					"expected authorizer to be called %d times, got %d",
					tc.expectedCalls,
					fakeAuthorizer.CallCount,
				)
			}

			if tc.expectedCalls == 1 {
				if fakeAuthorizer.UserID != testUserID {
					t.Errorf(
						"expected user ID %q, got %q",
						testUserID,
						fakeAuthorizer.UserID,
					)
				}

				if fakeAuthorizer.OrganizationID != testOrgID {
					t.Errorf(
						"expected organization ID %q, got %q",
						testOrgID,
						fakeAuthorizer.OrganizationID,
					)
				}

				if fakeAuthorizer.Action != "create" {
					t.Errorf(
						"expected action %q, got %q",
						"create",
						fakeAuthorizer.Action,
					)
				}
			}

		})
	}
}

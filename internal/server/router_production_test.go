package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
)

func TestRouter_DebugRoutesAndCORS(t *testing.T) {
	newRouterWithOpts := func(opts ...server.RouterOption) http.Handler {
		return server.NewRouter(
			&FakePinger{},
			&handler.AuthHandler{},
			&handler.OrganizationHandler{},
			&handler.InvitationHandler{},
			&handler.ProjectHandler{},
			&handler.TaskHandler{},
			&handler.CommentHandler{},
			&handler.ActivityHandler{},
			&FakeOrganizationAuthorizer{},
			testJWTSecret,
			opts...,
		)
	}

	t.Run("production mode disables /slow and /hello while keeping /health active", func(t *testing.T) {
		r := newRouterWithOpts(server.WithDebugRoutes(false))

		for _, path := range []string{"/slow", "/hello"} {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404 for %s in production, got %d", path, rec.Code)
			}
		}

		healthRec := httptest.NewRecorder()
		r.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if healthRec.Code != http.StatusOK {
			t.Fatalf("expected 200 for /health in production, got %d", healthRec.Code)
		}
	})

	t.Run("development mode preserves /hello", func(t *testing.T) {
		r := newRouterWithOpts(server.WithDebugRoutes(true))

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hello", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for /hello in development, got %d", rec.Code)
		}
	})

	t.Run("router handles CORS preflight before auth middleware", func(t *testing.T) {
		r := newRouterWithOpts(server.WithCORS([]string{"https://app.teamflow.dev"}, false))

		preReq := httptest.NewRequest(http.MethodOptions, "/organizations", nil)
		preReq.Header.Set("Origin", "https://app.teamflow.dev")
		preReq.Header.Set("Access-Control-Request-Method", "POST")
		preReq.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
		preRec := httptest.NewRecorder()
		r.ServeHTTP(preRec, preReq)

		if preRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 preflight without auth rejection, got %d", preRec.Code)
		}
		if preRec.Header().Get("Access-Control-Allow-Origin") != "https://app.teamflow.dev" {
			t.Fatalf("expected Allow-Origin header, got %q", preRec.Header().Get("Access-Control-Allow-Origin"))
		}
	})
}

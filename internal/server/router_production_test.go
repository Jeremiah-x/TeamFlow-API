package server_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/observability"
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

	t.Run("structured logging, readiness probe, and protected internal metrics", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := observability.NewJSONLogger(slog.LevelInfo, &logBuf)
		reg := observability.NewRegistry()

		r := newRouterWithOpts(
			server.WithLogger(logger),
			server.WithMetrics(reg),
			server.WithJobsHandler(nil, "ops-secret-token"),
			server.WithRedisHealth(&FakePinger{}),
			server.WithDebugRoutes(true),
		)

		// Verify /ready returns 200 and request logger emits structured JSON for non-probe routes.
		readyRec := httptest.NewRecorder()
		r.ServeHTTP(readyRec, httptest.NewRequest(http.MethodGet, "/ready", nil))
		if readyRec.Code != http.StatusOK {
			t.Fatalf("expected /ready 200, got %d", readyRec.Code)
		}

		helloReq := httptest.NewRequest(http.MethodGet, "/hello", nil)
		helloReq.Header.Set("X-Request-Id", "req-phase-c-123")
		helloRec := httptest.NewRecorder()
		r.ServeHTTP(helloRec, helloReq)
		if helloRec.Code != http.StatusOK {
			t.Fatalf("expected /hello 200, got %d", helloRec.Code)
		}

		var logEntry map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(logBuf.String())), &logEntry); err != nil {
			t.Fatalf("expected structured JSON log line, got %q (%v)", logBuf.String(), err)
		}
		if logEntry["request_id"] != "req-phase-c-123" || logEntry["route"] != "/hello" {
			t.Fatalf("unexpected log entry fields: %+v", logEntry)
		}

		// /internal/metrics rejects unauthenticated callers and exposes Prometheus text for valid ops token.
		unauthRec := httptest.NewRecorder()
		r.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/internal/metrics", nil))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without ops token, got %d", unauthRec.Code)
		}

		authReq := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
		authReq.Header.Set("Authorization", "Bearer ops-secret-token")
		authRec := httptest.NewRecorder()
		r.ServeHTTP(authRec, authReq)
		if authRec.Code != http.StatusOK {
			t.Fatalf("expected 200 for /internal/metrics with valid ops token, got %d", authRec.Code)
		}
		if !strings.Contains(authRec.Body.String(), `teamflow_http_requests_total{method="GET",route="/hello",status="200"} 1`) {
			t.Fatalf("expected /hello metric in Prometheus body, got:\n%s", authRec.Body.String())
		}
	})
}

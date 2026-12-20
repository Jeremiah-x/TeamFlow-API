package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
)

func TestInternalAdminMiddleware(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("rejects all requests when admin token is unconfigured", func(t *testing.T) {
		mw := middleware.InternalAdminMiddleware("")(okHandler)
		req := httptest.NewRequest(http.MethodGet, "/internal/jobs/queues", nil)
		req.Header.Set("Authorization", "Bearer anything")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when disabled, got %d", rec.Code)
		}
	})

	t.Run("enforces exact bearer token", func(t *testing.T) {
		mw := middleware.InternalAdminMiddleware("ops-secret-123")(okHandler)

		// Missing Authorization header -> 401
		req1 := httptest.NewRequest(http.MethodGet, "/internal/jobs/queues", nil)
		rec1 := httptest.NewRecorder()
		mw.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec1.Code)
		}

		// Wrong bearer token -> 403
		req2 := httptest.NewRequest(http.MethodGet, "/internal/jobs/queues", nil)
		req2.Header.Set("Authorization", "Bearer wrong-token")
		rec2 := httptest.NewRecorder()
		mw.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for invalid token, got %d", rec2.Code)
		}

		// Valid bearer token -> 200
		req3 := httptest.NewRequest(http.MethodGet, "/internal/jobs/queues", nil)
		req3.Header.Set("Authorization", "Bearer ops-secret-123")
		rec3 := httptest.NewRecorder()
		mw.ServeHTTP(rec3, req3)
		if rec3.Code != http.StatusOK {
			t.Fatalf("expected 200 for valid admin token, got %d", rec3.Code)
		}
	})
}

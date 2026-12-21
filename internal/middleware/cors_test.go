package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
)

func TestCORS(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("allows explicit origin, methods, headers, and OPTIONS preflight", func(t *testing.T) {
		mw := middleware.CORS(middleware.CORSConfig{
			AllowedOrigins:   []string{"https://app.teamflow.dev"},
			AllowCredentials: true,
		})(okHandler)

		preReq := httptest.NewRequest(http.MethodOptions, "/organizations", nil)
		preReq.Header.Set("Origin", "https://app.teamflow.dev")
		preReq.Header.Set("Access-Control-Request-Method", "PATCH")
		preReq.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
		preRec := httptest.NewRecorder()
		mw.ServeHTTP(preRec, preReq)

		if preRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 for preflight, got %d", preRec.Code)
		}
		if got := preRec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.teamflow.dev" {
			t.Fatalf("expected echoed origin, got %q", got)
		}
		if got := preRec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
			t.Fatalf("expected Allow-Credentials true for explicit origin, got %q", got)
		}
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
			if !strings.Contains(preRec.Header().Get("Access-Control-Allow-Methods"), method) {
				t.Fatalf("missing method %s in %q", method, preRec.Header().Get("Access-Control-Allow-Methods"))
			}
		}
		for _, hdr := range []string{"Authorization", "Content-Type"} {
			if !strings.Contains(preRec.Header().Get("Access-Control-Allow-Headers"), hdr) {
				t.Fatalf("missing header %s in %q", hdr, preRec.Header().Get("Access-Control-Allow-Headers"))
			}
		}
	})

	t.Run("rejects disallowed origin cleanly without Allow-Origin header", func(t *testing.T) {
		mw := middleware.CORS(middleware.CORSConfig{
			AllowedOrigins: []string{"https://app.teamflow.dev"},
		})(okHandler)

		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req.Header.Set("Origin", "https://evil.example.com")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("disallowed origin must not receive Allow-Origin header, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("never allows wildcard origin with credentials", func(t *testing.T) {
		mw := middleware.CORS(middleware.CORSConfig{
			AllowedOrigins:   []string{"*"},
			AllowCredentials: true,
		})(okHandler)

		req := httptest.NewRequest(http.MethodGet, "/organizations", nil)
		req.Header.Set("Origin", "https://app.teamflow.dev")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("wildcard with credentials must never emit Allow-Origin or Allow-Credentials, got origin=%q creds=%q",
				rec.Header().Get("Access-Control-Allow-Origin"),
				rec.Header().Get("Access-Control-Allow-Credentials"),
			)
		}
	})

	t.Run("wildcard allowed without credentials emits * without Allow-Credentials", func(t *testing.T) {
		mw := middleware.CORS(middleware.CORSConfig{
			AllowedOrigins:   []string{"*"},
			AllowCredentials: false,
		})(okHandler)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("Origin", "https://app.teamflow.dev")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("unexpected headers: origin=%q creds=%q",
				rec.Header().Get("Access-Control-Allow-Origin"),
				rec.Header().Get("Access-Control-Allow-Credentials"),
			)
		}
	})
}

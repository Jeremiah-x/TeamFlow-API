package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
)

func TestAuthMiddleware_MissingToken(t *testing.T) {
	nextHandlerCalled := false

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextHandlerCalled = true
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.AuthMiddleware("test-secret")(nextHandler)

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected http.StatusUnauthorized error, got %v", rec.Code)
	}

	if nextHandlerCalled {
		t.Fatalf("expected nextHandlerCalled to be false")
	}
}

func TestAuthMiddleware_MalformedToken(t *testing.T) {
	nextHandlerCalled := false

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextHandlerCalled = true
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.AuthMiddleware("test-secret")(nextHandler)

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer")

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected http.StatusUnauthorized error, got %v", rec.Code)
	}

	if nextHandlerCalled {
		t.Fatalf("expected nextHandlerCalled to be false")
	}
}

func TestAuthMiddleware_InvalidToken(t *testing.T) {
	nextHandlerCalled := false

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextHandlerCalled = true
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.AuthMiddleware("test-secret")(nextHandler)

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer this-is-not-a-valid-jwt")

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected http.StatusUnauthorized error, got %v", rec.Code)
	}

	if nextHandlerCalled {
		t.Fatalf("expected nextHandlerCalled to be false")
	}
}

func TestAuthMiddleware_ValidToken(t *testing.T) {
	testSecret := "my-test-secret"
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	nextHandlerCalled := false

	token, err := auth.GenerateAccessToken(userID, testSecret)
	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	var receivedUserID string
	var userIDAvailable bool

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextHandlerCalled = true
		receivedUserID, userIDAvailable = middleware.GetUserID(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.AuthMiddleware(testSecret)(nextHandler)

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected http.StatusOk, got %v", rec.Code)
	}

	if !userIDAvailable {
		t.Fatal("expected user ID in request context")
	}

	if receivedUserID != userID {
		t.Fatalf("expected user ID %q, got %q", userID, receivedUserID)
	}

	if !nextHandlerCalled {
		t.Fatalf("expected nextHandlerCalled to be true")
	}
}

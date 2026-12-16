package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeUserService struct {
	CallCount int
	User      *repository.User
	Err       error
}

func (s *FakeUserService) RegisterUser(ctx context.Context,
	email,
	password,
	fullName string) (*repository.User, error) {
	s.CallCount++
	if s.Err != nil {
		return nil, s.Err
	}

	if s.User == nil {
		return nil, nil
	}

	user := *s.User

	return &user, nil

}

func TestRegister_InvalidJSON(t *testing.T) {

	var fkSrv FakeUserService
	fkSrv.User = &repository.User{
		ID:           pgtype.UUID{Valid: true},
		Email:        "test@email.com",
		PasswordHash: "fake_password_hash",
	}
	authHandler := NewAuthHandler(&fkSrv)

	req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{"email":"invalid-json"`))

	rec := httptest.NewRecorder()

	authHandler.Register(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}

	if fkSrv.CallCount != 0 {
		t.Fatalf("service should not have been called")
	}

}

func TestRegister_Success(t *testing.T) {
	var fkSrv FakeUserService

	fkSrv.User = &repository.User{
		ID:           pgtype.UUID{Valid: true},
		Email:        "test@email.com",
		PasswordHash: "fake_password_hash",
		CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	h := NewAuthHandler(&fkSrv)

	req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{"email":"test@email.com","password":"12345678","full_name":"Testing"}`))

	rec := httptest.NewRecorder()

	h.Register(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("registration should be successful, expected %d, got %d", http.StatusCreated, rec.Code)
	}

	if fkSrv.CallCount != 1 {
		t.Fatalf("expected service to be called once, got called %d", fkSrv.CallCount)
	}

	var resBody RegisterResponse

	if err := json.NewDecoder(rec.Body).Decode(&resBody); err != nil {
		t.Fatalf("should not receive invalid json payload")
	}

	if resBody.ID != fkSrv.User.ID.String() {
		t.Fatalf("expected the same id to be returned")
	}

	if resBody.Email != fkSrv.User.Email {
		t.Fatalf("expected the same email address to be returned")
	}
	if resBody.FullName != fkSrv.User.FullName {
		t.Fatalf("expected the same full name to be returned")
	}
	if !resBody.CreatedAt.Equal(fkSrv.User.CreatedAt.Time) {
		t.Fatalf("expected the same created_at to be returned")
	}

}

func TestRegister_DuplicateEmail(t *testing.T) {
	var fkSrv FakeUserService
	fkSrv.Err = service.ErrEmailAlreadyExists

	h := NewAuthHandler(&fkSrv)

	req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{"email":"test@email.com","password":"12345678","full_name":"Testing"}`))

	rec := httptest.NewRecorder()

	h.Register(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected %d, got %d", http.StatusConflict, rec.Code)
	}

	var response map[string]string

	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if response["error"] != "An account with this email already exists" {
		t.Fatalf("unexpected error message: %s", response["error"])
	}

	if fkSrv.CallCount != 1 {
		t.Fatalf("expected service to be called once, got %d", fkSrv.CallCount)
	}

}

func TestRegister_InternalServerError(t *testing.T) {
	var fkSrv FakeUserService
	fkSrv.Err = errors.New("database connection failed")

	h := NewAuthHandler(&fkSrv)

	req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{"email":"test@email.com","password":"12345678","full_name":"Testing"}`))

	rec := httptest.NewRecorder()

	h.Register(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected %d, got %d", http.StatusInternalServerError, rec.Code)
	}

	body := rec.Body.String()
	var response map[string]string

	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if response["error"] != "An unexpected error occurred" {
		t.Fatalf("unexpected error message: %s", response["error"])
	}

	if strings.Contains(body, "database connection failed") {
		t.Fatal("internal database error should not be exposed to the client")
	}

	if fkSrv.CallCount != 1 {
		t.Fatalf("expected service to be called once, got %d", fkSrv.CallCount)
	}
}

func TestProfile_Success(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"

	authHandler := NewAuthHandler(nil)

	req := httptest.NewRequest(http.MethodGet, "/profile", nil)

	ctx := middleware.ContextWithUserID(req.Context(), userID)
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()

	authHandler.Profile(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("expected application/json, got %q", got)
	}

	var response map[string]string

	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if response["user_id"] != userID {
		t.Fatalf("expected user_id %q, got %q", userID, response["user_id"])
	}
}

func TestProfile_Unauthorized(t *testing.T) {
	authHandler := NewAuthHandler(nil)

	req := httptest.NewRequest(http.MethodGet, "/profile", nil)

	rec := httptest.NewRecorder()

	authHandler.Profile(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, rec.Code)
	}
}

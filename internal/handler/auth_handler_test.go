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
	CallCount       int
	User            *repository.User
	Tokens          *service.AuthTokens
	Err             error
	LoginCalls      int
	RefreshCall     int
	LogoutCalls     int
	UpdateCalls     int
	PassCalls       int
	ForgotPassCalls int
	ResetPassCalls  int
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

func (s *FakeUserService) LoginWithTokens(ctx context.Context, email, password string) (*service.AuthTokens, error) {
	s.LoginCalls++
	if s.Err != nil {
		return nil, s.Err
	}
	return s.Tokens, nil
}

func (s *FakeUserService) RefreshTokens(ctx context.Context, rawRefreshToken string) (*service.AuthTokens, error) {
	s.RefreshCall++
	if s.Err != nil {
		return nil, s.Err
	}
	return s.Tokens, nil
}

func (s *FakeUserService) Logout(ctx context.Context, rawRefreshToken string) error {
	s.LogoutCalls++
	return s.Err
}

func (s *FakeUserService) GetProfile(ctx context.Context, userID string) (*repository.User, error) {
	s.CallCount++
	if s.Err != nil {
		return nil, s.Err
	}
	return s.User, nil
}

func (s *FakeUserService) UpdateProfile(ctx context.Context, userID, fullName string) (*repository.User, error) {
	s.UpdateCalls++
	if s.Err != nil {
		return nil, s.Err
	}
	return s.User, nil
}

func (s *FakeUserService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	s.PassCalls++
	return s.Err
}

func (s *FakeUserService) RequestPasswordReset(ctx context.Context, email string) error {
	s.ForgotPassCalls++
	return s.Err
}

func (s *FakeUserService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	s.ResetPassCalls++
	return s.Err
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

func TestAuthHandler_LoginRefreshLogoutAndProfile(t *testing.T) {
	const userID = "3b84acc2-65e2-4cb0-9eda-045525aa846f"

	t.Run("Login returns tokens and rejects invalid credentials", func(t *testing.T) {
		svc := &FakeUserService{
			Tokens: &service.AuthTokens{
				AccessToken:  "jwt-access",
				RefreshToken: "raw-refresh",
				TokenType:    "Bearer",
				ExpiresIn:    900,
			},
		}
		h := NewAuthHandler(svc)

		req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"a@b.com","password":"secret123"}`))
		rec := httptest.NewRecorder()
		h.Login(rec, req)
		if rec.Code != http.StatusOK || svc.LoginCalls != 1 {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}

		svc.Err = service.ErrInvalidCredentials
		req = httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"a@b.com","password":"wrong"}`))
		rec = httptest.NewRecorder()
		h.Login(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("Refresh and Logout", func(t *testing.T) {
		svc := &FakeUserService{
			Tokens: &service.AuthTokens{
				AccessToken:  "jwt-new",
				RefreshToken: "raw-new",
				TokenType:    "Bearer",
				ExpiresIn:    900,
			},
		}
		h := NewAuthHandler(svc)

		req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"old"}`))
		rec := httptest.NewRecorder()
		h.Refresh(rec, req)
		if rec.Code != http.StatusOK || svc.RefreshCall != 1 {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		svc.Err = service.ErrRefreshTokenRevoked
		req = httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"reused"}`))
		rec = httptest.NewRecorder()
		h.Refresh(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on revoked refresh token, got %d", rec.Code)
		}

		svc.Err = nil
		req = httptest.NewRequest(http.MethodPost, "/auth/logout", strings.NewReader(`{"refresh_token":"old"}`))
		rec = httptest.NewRecorder()
		h.Logout(rec, req)
		if rec.Code != http.StatusNoContent || svc.LogoutCalls != 1 {
			t.Fatalf("expected 204 on logout, got %d", rec.Code)
		}
	})

	t.Run("GetProfile, UpdateProfile, and ChangePassword never leak password hash", func(t *testing.T) {
		svc := &FakeUserService{
			User: &repository.User{
				ID:           pgtype.UUID{Bytes: [16]byte{0x3b}, Valid: true},
				Email:        "user@example.com",
				PasswordHash: "SUPER_SECRET_HASH",
				FullName:     "Updated Name",
				CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
				UpdatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
			},
		}
		h := NewAuthHandler(svc)

		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), userID))
		rec := httptest.NewRecorder()
		h.Profile(rec, req)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "SUPER_SECRET_HASH") {
			t.Fatalf("unexpected profile response: code=%d body=%s", rec.Code, rec.Body.String())
		}

		// Rejects unknown fields like role or email on UpdateProfile.
		req = httptest.NewRequest(http.MethodPut, "/profile", strings.NewReader(`{"full_name":"X","role":"admin"}`))
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), userID))
		rec = httptest.NewRecorder()
		h.UpdateProfile(rec, req)
		if rec.Code != http.StatusBadRequest || svc.UpdateCalls != 0 {
			t.Fatalf("expected 400 when protected/unknown field supplied, got %d", rec.Code)
		}

		req = httptest.NewRequest(http.MethodPut, "/profile", strings.NewReader(`{"full_name":"Updated Name"}`))
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), userID))
		rec = httptest.NewRecorder()
		h.UpdateProfile(rec, req)
		if rec.Code != http.StatusOK || svc.UpdateCalls != 1 || strings.Contains(rec.Body.String(), "SUPER_SECRET_HASH") {
			t.Fatalf("unexpected update profile response: code=%d body=%s", rec.Code, rec.Body.String())
		}

		req = httptest.NewRequest(http.MethodPut, "/profile/password", strings.NewReader(`{"current_password":"old","new_password":"newPassword123"}`))
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), userID))
		rec = httptest.NewRecorder()
		h.ChangePassword(rec, req)
		if rec.Code != http.StatusNoContent || svc.PassCalls != 1 {
			t.Fatalf("expected 204 on password change, got %d", rec.Code)
		}
	})
}

func TestForgotAndResetPassword(t *testing.T) {
	t.Run("ForgotPassword returns 202 and maps ErrInvalidInput to 400", func(t *testing.T) {
		svc := &FakeUserService{}
		h := NewAuthHandler(svc)

		req := httptest.NewRequest(http.MethodPost, "/auth/forgot-password", strings.NewReader(`{"email":"user@example.com"}`))
		rec := httptest.NewRecorder()
		h.ForgotPassword(rec, req)
		if rec.Code != http.StatusAccepted || svc.ForgotPassCalls != 1 {
			t.Fatalf("expected 202 on ForgotPassword, got %d (%s)", rec.Code, rec.Body.String())
		}

		svc.Err = service.ErrInvalidInput
		badReq := httptest.NewRequest(http.MethodPost, "/auth/forgot-password", strings.NewReader(`{"email":"bad"}`))
		badRec := httptest.NewRecorder()
		h.ForgotPassword(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on invalid email, got %d", badRec.Code)
		}
	})

	t.Run("ResetPassword returns 200 and maps token errors to 400", func(t *testing.T) {
		svc := &FakeUserService{}
		h := NewAuthHandler(svc)

		req := httptest.NewRequest(http.MethodPost, "/auth/reset-password", strings.NewReader(`{"token":"raw-tok","new_password":"newStrongPassword123"}`))
		rec := httptest.NewRecorder()
		h.ResetPassword(rec, req)
		if rec.Code != http.StatusOK || svc.ResetPassCalls != 1 {
			t.Fatalf("expected 200 on ResetPassword, got %d (%s)", rec.Code, rec.Body.String())
		}

		for _, errCase := range []error{
			service.ErrInvalidPasswordResetToken,
			service.ErrPasswordResetTokenExpired,
			service.ErrPasswordResetTokenUsed,
			service.ErrInvalidInput,
		} {
			svc.Err = errCase
			badReq := httptest.NewRequest(http.MethodPost, "/auth/reset-password", strings.NewReader(`{"token":"tok","new_password":"newStrongPassword123"}`))
			badRec := httptest.NewRecorder()
			h.ResetPassword(badRec, badReq)
			if badRec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %v, got %d", errCase, badRec.Code)
			}
		}
	})
}

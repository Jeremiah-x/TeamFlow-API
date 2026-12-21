package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	FullName string `json:"full_name"`
}

type RegisterResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	CreatedAt time.Time `json:"created_at"`
}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type AuthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

type ProfileResponse struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type UpdateProfileRequest struct {
	FullName string `json:"full_name"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

type ResetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

type UserService interface {
	RegisterUser(ctx context.Context, email, password, fullName string) (*repository.User, error)
	LoginWithTokens(ctx context.Context, email, password string) (*service.AuthTokens, error)
	RefreshTokens(ctx context.Context, rawRefreshToken string) (*service.AuthTokens, error)
	Logout(ctx context.Context, rawRefreshToken string) error
	GetProfile(ctx context.Context, userID string) (*repository.User, error)
	UpdateProfile(ctx context.Context, userID, fullName string) (*repository.User, error)
	ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error
	RequestPasswordReset(ctx context.Context, email string) error
	ResetPassword(ctx context.Context, rawToken, newPassword string) error
}

type AuthHandler struct {
	userService UserService
}

func NewAuthHandler(userService UserService) *AuthHandler {
	return &AuthHandler{
		userService: userService,
	}
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var reqInput RegisterRequest

	w.Header().Set("Content-Type", "application/json")

	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&reqInput)

	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		response := map[string]string{"error": "Invalid JSON payload"}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			log.Println(err)
			return
		}
		return
	}

	user, err := h.userService.RegisterUser(r.Context(), reqInput.Email, reqInput.Password, reqInput.FullName)

	if err != nil {
		if errors.Is(err, service.ErrInvalidInput) {
			w.WriteHeader(http.StatusBadRequest)
			if err := json.NewEncoder(w).Encode(map[string]string{"error": err.Error()}); err != nil {
				log.Println(err)
			}
			return
		}

		if errors.Is(err, service.ErrEmailAlreadyExists) {
			w.WriteHeader(http.StatusConflict)
			if err := json.NewEncoder(w).Encode(map[string]string{"error": "An account with this email already exists"}); err != nil {
				log.Println(err)
			}

			return
		}

		w.WriteHeader(http.StatusInternalServerError)
		if err := json.NewEncoder(w).Encode(map[string]string{"error": "An unexpected error occurred"}); err != nil {
			log.Println(err)
		}
		return
	}

	userResp := RegisterResponse{
		ID:        user.ID.String(),
		Email:     user.Email,
		FullName:  user.FullName,
		CreatedAt: user.CreatedAt.Time,
	}

	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(userResp); err != nil {
		log.Println(err)
	}
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	tokens, err := h.userService.LoginWithTokens(r.Context(), req.Email, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeAuthError(w, http.StatusBadRequest, "invalid email or password format")
		case errors.Is(err, service.ErrInvalidCredentials):
			writeAuthError(w, http.StatusUnauthorized, "invalid email or password")
		default:
			slog.Error("failed to login user", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusOK, AuthTokenResponse{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		TokenType:    tokens.TokenType,
		ExpiresIn:    tokens.ExpiresIn,
	})
}

func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req RefreshTokenRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	tokens, err := h.userService.RefreshTokens(r.Context(), req.RefreshToken)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidRefreshToken),
			errors.Is(err, service.ErrRefreshTokenExpired),
			errors.Is(err, service.ErrRefreshTokenRevoked):
			writeAuthError(w, http.StatusUnauthorized, "invalid or expired refresh token")
		default:
			slog.Error("failed to refresh token", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusOK, AuthTokenResponse{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		TokenType:    tokens.TokenType,
		ExpiresIn:    tokens.ExpiresIn,
	})
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	var req RefreshTokenRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if err := h.userService.Logout(r.Context(), req.RefreshToken); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidRefreshToken):
			writeAuthError(w, http.StatusBadRequest, "refresh token is required")
		default:
			slog.Error("failed to logout user", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) Profile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userID, ok := middleware.GetUserID(r.Context())

	if !ok || userID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if h.userService == nil {
		if err := json.NewEncoder(w).Encode(map[string]string{"user_id": userID}); err != nil {
			log.Println(err)
		}
		return
	}

	user, err := h.userService.GetProfile(r.Context(), userID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidUserID):
			writeAuthError(w, http.StatusBadRequest, "invalid user ID")
		case errors.Is(err, service.ErrUserNotFound):
			writeAuthError(w, http.StatusNotFound, "user not found")
		default:
			slog.Error("failed to get profile", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusOK, toProfileResponse(user))
}

func (h *AuthHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeAuthError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req UpdateProfileRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	updated, err := h.userService.UpdateProfile(r.Context(), userID, req.FullName)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidUserID):
			writeAuthError(w, http.StatusBadRequest, "invalid user ID")
		case errors.Is(err, service.ErrInvalidInput):
			writeAuthError(w, http.StatusBadRequest, "full_name is required and must be at most 255 characters")
		case errors.Is(err, service.ErrUserNotFound):
			writeAuthError(w, http.StatusNotFound, "user not found")
		default:
			slog.Error("failed to update profile", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusOK, toProfileResponse(updated))
}

func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserID(r.Context())
	if !ok || userID == "" {
		writeAuthError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req ChangePasswordRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if err := h.userService.ChangePassword(r.Context(), userID, req.CurrentPassword, req.NewPassword); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidUserID):
			writeAuthError(w, http.StatusBadRequest, "invalid user ID")
		case errors.Is(err, service.ErrInvalidInput):
			writeAuthError(w, http.StatusBadRequest, "current_password and new_password (min 8 characters) are required")
		case errors.Is(err, service.ErrInvalidCredentials):
			writeAuthError(w, http.StatusUnauthorized, "current password is incorrect")
		case errors.Is(err, service.ErrUserNotFound):
			writeAuthError(w, http.StatusNotFound, "user not found")
		default:
			slog.Error("failed to change password", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// ForgotPassword initiates an outbox-backed password reset email while avoiding email enumeration.
func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req ForgotPasswordRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if err := h.userService.RequestPasswordReset(r.Context(), req.Email); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeAuthError(w, http.StatusBadRequest, "valid email is required")
		default:
			slog.Error("failed to request password reset", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusAccepted, map[string]string{
		"message": "if an account exists for that email, password reset instructions have been sent",
	})
}

// ResetPassword validates a reset token, updates the password, and revokes active refresh tokens.
func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req ResetPasswordRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if err := h.userService.ResetPassword(r.Context(), req.Token, req.NewPassword); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidPasswordResetToken),
			errors.Is(err, service.ErrPasswordResetTokenExpired),
			errors.Is(err, service.ErrPasswordResetTokenUsed),
			errors.Is(err, service.ErrInvalidInput):
			writeAuthError(w, http.StatusBadRequest, err.Error())
		default:
			slog.Error("failed to reset password", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "an unexpected error occurred")
		}
		return
	}

	writeAuthJSON(w, http.StatusOK, map[string]string{
		"message": "password has been reset successfully",
	})
}

func toProfileResponse(u *repository.User) ProfileResponse {
	return ProfileResponse{
		ID:        u.ID.String(),
		UserID:    u.ID.String(),
		Email:     u.Email,
		FullName:  u.FullName,
		CreatedAt: u.CreatedAt.Time,
		UpdatedAt: u.UpdatedAt.Time,
	}
}

func writeAuthJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode auth response", "error", err)
	}
}

func writeAuthError(w http.ResponseWriter, status int, message string) {
	writeAuthJSON(w, status, map[string]string{
		"error": message,
	})
}

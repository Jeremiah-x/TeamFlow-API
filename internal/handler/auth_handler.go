package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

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

type AuthHandler struct {
	userService *service.UserService
}

func NewAuthHandler(userService *service.UserService) *AuthHandler {
	return &AuthHandler{
		userService: userService,
	}
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var reqInput RegisterRequest

	w.Header().Set("Content-Type", "application/json")

	err := json.NewDecoder(r.Body).Decode(&reqInput)

	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		response := map[string]string{"error": "Invalid JSON payload"}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			// http.Error(w, err.Error(), http.StatusInternalServerError)
			log.Println(err)
			return
		}
		return
	}

	user, err := h.userService.RegisterUser(r.Context(), reqInput.Email, reqInput.Password, reqInput.FullName)

	if err != nil {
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

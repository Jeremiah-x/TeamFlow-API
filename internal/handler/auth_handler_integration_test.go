package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeOrgAuthorizer struct{}

func (f *FakeOrgAuthorizer) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
	return nil
}

func TestRegister_IntegrationTest(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)

	if err != nil {
		t.Fatalf("failed to connect to PostgreSQL: %v", err)
	}

	t.Cleanup(pool.Close)

	userRepo := repository.NewUserRepository(pool)
	userSrv := service.NewUserService(userRepo)
	authHandler := handler.NewAuthHandler(userSrv)

	projHandler := handler.NewProjectHandler(&service.ProjectService{})

	fkOrgAuthorizer := FakeOrgAuthorizer{}
	r := server.NewRouter(pool, authHandler, &handler.OrganizationHandler{}, &handler.InvitationHandler{}, projHandler, &handler.TaskHandler{}, &handler.CommentHandler{}, &fkOrgAuthorizer, "")
	testEmail := fmt.Sprintf("integration-%d@example.com", time.Now().UnixNano())

	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", testEmail); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})

	password := "securepassword123"
	fullName := "Integration Test User"

	payload := `{
		"email": "` + testEmail + `",
		"password": "` + password + `",
		"full_name": "` + fullName + `"
	}`

	req := httptest.NewRequest(
		http.MethodPost,
		"/auth/register",
		strings.NewReader(payload),
	)

	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected %d, got %d", http.StatusCreated, rec.Code)
	}

	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("expectd json response, got %v", rec.Header().Get("Content-Type"))
	}

	var resBody handler.RegisterResponse

	if err := json.NewDecoder(rec.Body).Decode(&resBody); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resBody.Email != testEmail {
		t.Fatalf("expected the same email %v, got %v", testEmail, resBody.Email)
	}

	if resBody.FullName != fullName {
		t.Fatalf("expected the same name %v, got %v", fullName, resBody.FullName)
	}

	if resBody.ID == "" {
		t.Fatalf("expected a valid uuid")
	}

	if resBody.CreatedAt.IsZero() {
		t.Fatalf("expected a non-zero created_at time")
	}

	var hashedPassword string

	err = pool.QueryRow(ctx, "SELECT password_hash FROM users WHERE email = $1", testEmail).Scan(&hashedPassword)

	if err != nil {
		t.Fatalf("error retrieving password hash: %v", err)
	}

	isValid, err := auth.VerifyPassword(password, hashedPassword)

	if err != nil {
		t.Fatalf("failed to verify stored password: %v", err)
	}

	if !isValid {
		t.Fatalf("expects database password hash to match original password")
	}
}

func TestRegister_Integration_DuplicateEmail(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)

	if err != nil {
		t.Fatalf("failed to connect to PostgreSQL: %v", err)
	}

	t.Cleanup(pool.Close)

	userRepo := repository.NewUserRepository(pool)
	userSrv := service.NewUserService(userRepo)
	authHandler := handler.NewAuthHandler(userSrv)

	fkOrgAuthorizer := FakeOrgAuthorizer{}
	projHandler := handler.NewProjectHandler(&service.ProjectService{})

	r := server.NewRouter(pool, authHandler, &handler.OrganizationHandler{}, &handler.InvitationHandler{}, projHandler, &handler.TaskHandler{}, &handler.CommentHandler{}, &fkOrgAuthorizer, "")
	testEmail := fmt.Sprintf("integration-%d@example.com", time.Now().UnixNano())

	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", testEmail); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})

	password := "securepassword123"
	fullName := "Integration Test User"
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("error hashing password: %v", err)
	}
	testUser := repository.User{Email: testEmail, PasswordHash: passwordHash, FullName: fullName}

	_, err = userRepo.CreateUser(ctx, testUser)

	if err != nil {
		t.Fatalf("failed to create initial test user: %v", err)
	}

	payload := `{
		"email": "` + testEmail + `",
		"password": "` + password + `",
		"full_name": "` + fullName + `"
	}`

	req := httptest.NewRequest(
		http.MethodPost,
		"/auth/register",
		strings.NewReader(payload),
	)

	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected %d, got %d", http.StatusConflict, rec.Code)
	}

	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("expected json response, got %v", rec.Header().Get("Content-Type"))
	}

	body := rec.Body.String()
	var response map[string]string

	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if response["error"] != "An account with this email already exists" {
		t.Fatalf("unexpected error response: %v", response["error"])
	}

	var createdUserCount int

	err = pool.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE email = $1", testEmail).Scan(&createdUserCount)

	if err != nil {
		t.Fatalf("error query users count: %v", err)
	}

	if createdUserCount != 1 {
		t.Fatalf("expected 1 user, got %v", createdUserCount)
	}
}

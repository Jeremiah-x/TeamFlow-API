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
	r := server.NewRouter(pool, authHandler, &handler.OrganizationHandler{}, &handler.InvitationHandler{}, projHandler, &handler.TaskHandler{}, &handler.CommentHandler{}, &handler.ActivityHandler{}, &fkOrgAuthorizer, "")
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

	r := server.NewRouter(pool, authHandler, &handler.OrganizationHandler{}, &handler.InvitationHandler{}, projHandler, &handler.TaskHandler{}, &handler.CommentHandler{}, &handler.ActivityHandler{}, &fkOrgAuthorizer, "")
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

func TestAuthLifecycle_Integration(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)
	if err != nil {
		t.Fatalf("failed to connect to PostgreSQL: %v", err)
	}
	t.Cleanup(pool.Close)

	const jwtSecret = "integration-jwt-secret"
	txManager := database.NewTxManager(pool)
	userRepo := repository.NewUserRepository(pool)
	rtRepo := repository.NewRefreshTokenRepository(pool)
	userSrv := service.NewUserService(userRepo).WithAuth(rtRepo, txManager, jwtSecret)
	authHandler := handler.NewAuthHandler(userSrv)

	r := server.NewRouter(
		pool,
		authHandler,
		&handler.OrganizationHandler{},
		&handler.InvitationHandler{},
		handler.NewProjectHandler(&service.ProjectService{}),
		&handler.TaskHandler{},
		&handler.CommentHandler{},
		&handler.ActivityHandler{},
		&FakeOrgAuthorizer{},
		jwtSecret,
	)

	testEmail := fmt.Sprintf("auth-flow-%d@example.com", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", testEmail)
	})

	// 1. Register
	regReq := httptest.NewRequest(http.MethodPost, "/auth/register", strings.NewReader(`{"email":"`+testEmail+`","password":"initialPassword123","full_name":"Flow User"}`))
	regRec := httptest.NewRecorder()
	r.ServeHTTP(regRec, regReq)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register failed: %d %s", regRec.Code, regRec.Body.String())
	}

	// 2. Login
	loginReq := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"`+testEmail+`","password":"initialPassword123"}`))
	loginRec := httptest.NewRecorder()
	r.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginTokens handler.AuthTokenResponse
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginTokens); err != nil {
		t.Fatal(err)
	}
	if loginTokens.AccessToken == "" || loginTokens.RefreshToken == "" {
		t.Fatalf("expected access and refresh tokens, got %+v", loginTokens)
	}

	// 3. Get & Update Profile
	profReq := httptest.NewRequest(http.MethodGet, "/profile", nil)
	profReq.Header.Set("Authorization", "Bearer "+loginTokens.AccessToken)
	profRec := httptest.NewRecorder()
	r.ServeHTTP(profRec, profReq)
	if profRec.Code != http.StatusOK {
		t.Fatalf("get profile failed: %d %s", profRec.Code, profRec.Body.String())
	}

	updReq := httptest.NewRequest(http.MethodPut, "/profile", strings.NewReader(`{"full_name":"Updated Flow User"}`))
	updReq.Header.Set("Authorization", "Bearer "+loginTokens.AccessToken)
	updRec := httptest.NewRecorder()
	r.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK || !strings.Contains(updRec.Body.String(), "Updated Flow User") {
		t.Fatalf("update profile failed: %d %s", updRec.Code, updRec.Body.String())
	}

	// 4. Refresh token rotation
	refReq := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"`+loginTokens.RefreshToken+`"}`))
	refRec := httptest.NewRecorder()
	r.ServeHTTP(refRec, refReq)
	if refRec.Code != http.StatusOK {
		t.Fatalf("refresh failed: %d %s", refRec.Code, refRec.Body.String())
	}
	var rotated handler.AuthTokenResponse
	if err := json.Unmarshal(refRec.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	if rotated.RefreshToken == "" || rotated.RefreshToken == loginTokens.RefreshToken {
		t.Fatal("expected rotated refresh token")
	}

	// 5. Reuse of old refresh token fails and invalidates rotated token
	reuseReq := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"`+loginTokens.RefreshToken+`"}`))
	reuseRec := httptest.NewRecorder()
	r.ServeHTTP(reuseRec, reuseReq)
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on refresh token reuse, got %d", reuseRec.Code)
	}

	// 6. Login again, change password, verify old refresh token revoked, and login with new password
	loginRec2 := httptest.NewRecorder()
	r.ServeHTTP(loginRec2, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"`+testEmail+`","password":"initialPassword123"}`)))
	var loginTokens2 handler.AuthTokenResponse
	_ = json.Unmarshal(loginRec2.Body.Bytes(), &loginTokens2)

	pwReq := httptest.NewRequest(http.MethodPut, "/profile/password", strings.NewReader(`{"current_password":"initialPassword123","new_password":"newStrongPassword123"}`))
	pwReq.Header.Set("Authorization", "Bearer "+loginTokens2.AccessToken)
	pwRec := httptest.NewRecorder()
	r.ServeHTTP(pwRec, pwReq)
	if pwRec.Code != http.StatusNoContent {
		t.Fatalf("change password failed: %d %s", pwRec.Code, pwRec.Body.String())
	}

	// Refresh token issued before password change must now be rejected.
	revokedReq := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"`+loginTokens2.RefreshToken+`"}`))
	revokedRec := httptest.NewRecorder()
	r.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected refresh token revoked on password change, got %d", revokedRec.Code)
	}

	// 7. Login with new password & logout
	loginRec3 := httptest.NewRecorder()
	r.ServeHTTP(loginRec3, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"`+testEmail+`","password":"newStrongPassword123"}`)))
	if loginRec3.Code != http.StatusOK {
		t.Fatalf("login with new password failed: %d", loginRec3.Code)
	}
	var loginTokens3 handler.AuthTokenResponse
	_ = json.Unmarshal(loginRec3.Body.Bytes(), &loginTokens3)

	logoutRec := httptest.NewRecorder()
	r.ServeHTTP(logoutRec, httptest.NewRequest(http.MethodPost, "/auth/logout", strings.NewReader(`{"refresh_token":"`+loginTokens3.RefreshToken+`"}`)))
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout failed: %d", logoutRec.Code)
	}

	afterLogoutRec := httptest.NewRecorder()
	r.ServeHTTP(afterLogoutRec, httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"`+loginTokens3.RefreshToken+`"}`)))
	if afterLogoutRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterLogoutRec.Code)
	}
}

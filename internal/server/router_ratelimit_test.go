package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
	"github.com/jeremiah-x2/teamflow-api/internal/server"
)

func TestRouter_DistributedRateLimitingIntegration(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	ctx := context.Background()
	redisClient, err := cache.NewRedisClient(ctx, addr, os.Getenv("REDIS_PASSWORD"), 11)
	if err != nil {
		t.Fatalf("connect test redis: %v", err)
	}
	_ = redisClient.FlushDB(ctx).Err()
	t.Cleanup(func() {
		_ = redisClient.FlushDB(context.Background()).Err()
		_ = redisClient.Close()
	})

	limiter, err := ratelimit.NewRedisLimiter(redisClient)
	if err != nil {
		t.Fatalf("NewRedisLimiter: %v", err)
	}

	authSvc := &FakeRouterUserService{}
	orgAuth := &FakeOrganizationAuthorizer{}
	invSvc := &FakeRouterInvitationService{}
	orgSvc := &FakeRouterOrganizationService{}

	r := server.NewRouter(
		&FakePinger{},
		handler.NewAuthHandler(authSvc),
		handler.NewOrganizationHandler(orgSvc),
		handler.NewInvitationHandler(invSvc),
		&handler.ProjectHandler{},
		&handler.TaskHandler{},
		&handler.CommentHandler{},
		&handler.ActivityHandler{},
		orgAuth,
		testJWTSecret,
		server.WithRateLimiter(limiter, server.RateLimitConfig{
			AuthPerMin:       2,
			UserPerMin:       3,
			InvitePerHour:    1,
			PassResetPerHour: 1,
		}),
	)

	// 1. Auth endpoint enforces per-IP limit (2/min).
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{invalid`))
		req.RemoteAddr = "203.0.113.55:1000"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("auth request %d unexpectedly rate limited", i+1)
		}
	}
	authBlockedReq := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{invalid`))
	authBlockedReq.RemoteAddr = "203.0.113.55:1001"
	authBlockedRec := httptest.NewRecorder()
	r.ServeHTTP(authBlockedRec, authBlockedReq)
	if authBlockedRec.Code != http.StatusTooManyRequests || authBlockedRec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After on 3rd auth request, got %d headers=%v", authBlockedRec.Code, authBlockedRec.Header())
	}

	// 2. Forgot-password enforces its dedicated hourly per-IP limit independently of /auth/login.
	fpReq1 := httptest.NewRequest(http.MethodPost, "/auth/forgot-password", strings.NewReader(`{"email":"user@example.com"}`))
	fpReq1.RemoteAddr = "203.0.113.77:2000"
	fpRec1 := httptest.NewRecorder()
	r.ServeHTTP(fpRec1, fpReq1)
	if fpRec1.Code != http.StatusAccepted {
		t.Fatalf("expected first forgot-password 202, got %d", fpRec1.Code)
	}

	fpReq2 := httptest.NewRequest(http.MethodPost, "/auth/forgot-password", strings.NewReader(`{"email":"user@example.com"}`))
	fpReq2.RemoteAddr = "203.0.113.77:2001"
	fpRec2 := httptest.NewRecorder()
	r.ServeHTTP(fpRec2, fpReq2)
	if fpRec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 2nd forgot-password attempt from same IP, got %d", fpRec2.Code)
	}

	// 3. Invitation creation enforces hourly per-user limit even across different organization IDs.
	token, err := auth.GenerateAccessToken(testUserID, testJWTSecret)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}

	invReq1 := httptest.NewRequest(http.MethodPost, "/organizations/org-one/invitations", strings.NewReader(`{bad-json`))
	invReq1.Header.Set("Authorization", "Bearer "+token)
	invRec1 := httptest.NewRecorder()
	r.ServeHTTP(invRec1, invReq1)
	if invRec1.Code == http.StatusTooManyRequests {
		t.Fatalf("first invitation attempt should not be rate limited")
	}

	invReq2 := httptest.NewRequest(http.MethodPost, "/organizations/org-two/invitations", strings.NewReader(`{bad-json`))
	invReq2.Header.Set("Authorization", "Bearer "+token)
	invRec2 := httptest.NewRecorder()
	r.ServeHTTP(invRec2, invReq2)
	if invRec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 2nd invitation attempt across different org, got %d", invRec2.Code)
	}
}

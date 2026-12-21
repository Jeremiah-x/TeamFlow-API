package middleware_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
)

type fakeLimiter struct {
	counts map[string]int
	err    error
}

func newFakeLimiter() *fakeLimiter {
	return &fakeLimiter{counts: make(map[string]int)}
}

func (f *fakeLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (ratelimit.Result, error) {
	if f.err != nil {
		return ratelimit.Result{}, f.err
	}
	f.counts[key]++
	count := f.counts[key]
	allowed := count <= limit
	rem := limit - count
	if rem < 0 {
		rem = 0
	}
	var retryAfter time.Duration
	if !allowed {
		retryAfter = 45 * time.Second
	}
	return ratelimit.Result{
		Allowed:    allowed,
		Limit:      limit,
		Remaining:  rem,
		ResetAt:    time.Now().UTC().Add(window),
		RetryAfter: retryAfter,
	}, nil
}

func TestRateLimit_HeadersAnd429(t *testing.T) {
	limiter := newFakeLimiter()
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mw := middleware.AuthIPRateLimit(limiter, 2, time.Minute, nil)(okHandler)

	// Requests 1 and 2 pass with decreasing remaining header.
	for i, wantRem := range []string{"1", "0"} {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "203.0.113.10:50000"
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("req %d: expected 200, got %d", i+1, rec.Code)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "2" || rec.Header().Get("X-RateLimit-Remaining") != wantRem {
			t.Fatalf("req %d: unexpected headers: %+v", i+1, rec.Header())
		}
	}

	// Request 3 returns 429 + Retry-After.
	req3 := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req3.RemoteAddr = "203.0.113.10:50001"
	rec3 := httptest.NewRecorder()
	mw.ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec3.Code)
	}
	if rec3.Header().Get("Retry-After") != "45" {
		t.Fatalf("expected Retry-After=45, got %q", rec3.Header().Get("Retry-After"))
	}

	// Different IP gets its own independent limit.
	reqOtherIP := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	reqOtherIP.RemoteAddr = "203.0.113.99:50002"
	recOtherIP := httptest.NewRecorder()
	mw.ServeHTTP(recOtherIP, reqOtherIP)
	if recOtherIP.Code != http.StatusOK {
		t.Fatalf("expected independent IP request to pass, got %d", recOtherIP.Code)
	}
}

func TestRateLimit_TrustedProxyIPHandling(t *testing.T) {
	_, trustedCIDR, _ := net.ParseCIDR("10.0.0.0/8")

	t.Run("untrusted peer cannot spoof X-Forwarded-For", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "198.51.100.7:1234"
		req.Header.Set("X-Forwarded-For", "1.1.1.1")
		req.Header.Set("X-Real-IP", "2.2.2.2")

		got := middleware.ClientIP(req, []*net.IPNet{trustedCIDR})
		if got != "198.51.100.7" {
			t.Fatalf("expected direct peer IP 198.51.100.7 when peer is untrusted, got %q", got)
		}
	})

	t.Run("trusted proxy resolves rightmost untrusted X-Forwarded-For IP", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "10.0.1.5:4321"
		req.Header.Set("X-Forwarded-For", "8.8.8.8, 198.51.100.25, 10.0.2.9")

		got := middleware.ClientIP(req, []*net.IPNet{trustedCIDR})
		if got != "198.51.100.25" {
			t.Fatalf("expected rightmost untrusted client IP 198.51.100.25, got %q", got)
		}
	})
}

func TestRateLimit_RedisFailurePolicies(t *testing.T) {
	limiter := &fakeLimiter{err: errors.New("redis connection refused")}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("auth and invitation endpoints fail closed with 503 on Redis outage", func(t *testing.T) {
		authMW := middleware.AuthIPRateLimit(limiter, 5, time.Minute, nil)(okHandler)
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "198.51.100.7:1234"
		rec := httptest.NewRecorder()
		authMW.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 fail-closed for auth endpoint, got %d", rec.Code)
		}

		invMW := middleware.InvitationRateLimit(limiter, 10, time.Hour)(okHandler)
		invReq := httptest.NewRequest(http.MethodPost, "/organizations/org-1/invitations", nil)
		invReq = invReq.WithContext(middleware.ContextWithUserID(invReq.Context(), "user-1"))
		invRec := httptest.NewRecorder()
		invMW.ServeHTTP(invRec, invReq)
		if invRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 fail-closed for invitation creation, got %d", invRec.Code)
		}
	})

	t.Run("authenticated user API policy fails open on Redis outage", func(t *testing.T) {
		userMW := middleware.UserAPIRateLimit(limiter, 120, time.Minute)(okHandler)
		req := httptest.NewRequest(http.MethodGet, "/organizations", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), "user-1"))
		rec := httptest.NewRecorder()
		userMW.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 fail-open for general user API, got %d", rec.Code)
		}
	})
}

func TestRateLimit_InvitationLimitNotBypassedAcrossOrganizations(t *testing.T) {
	limiter := newFakeLimiter()
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mw := middleware.InvitationRateLimit(limiter, 1, time.Hour)(okHandler)

	req1 := httptest.NewRequest(http.MethodPost, "/organizations/org-a/invitations", nil)
	req1 = req1.WithContext(middleware.ContextWithUserID(req1.Context(), "user-1"))
	rec1 := httptest.NewRecorder()
	mw.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected first invite 201, got %d", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/organizations/org-b/invitations", nil)
	req2 = req2.WithContext(middleware.ContextWithUserID(req2.Context(), "user-1"))
	rec2 := httptest.NewRecorder()
	mw.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second invite in different org by same user to hit 429, got %d", rec2.Code)
	}
}

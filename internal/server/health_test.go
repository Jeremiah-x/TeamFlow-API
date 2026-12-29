package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeDB struct {
	err error
}

func (f fakeDB) Ping(ctx context.Context) error {
	return f.err
}

func TestHealthHandler(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		target         string
		expectedStatus int
		expectedBody   string
		db             fakeDB
		redis          Pinger
	}{
		{
			name:           "Fake DB: err = nil",
			method:         http.MethodGet,
			target:         "/health",
			expectedStatus: http.StatusOK,
			expectedBody:   `{"status":"ok","database":"connected"}`,
			db: fakeDB{
				err: nil,
			},
		},
		{
			name:           "Fake DB and Redis connected",
			method:         http.MethodGet,
			target:         "/health",
			expectedStatus: http.StatusOK,
			expectedBody:   `{"status":"ok","database":"connected","redis":"connected"}`,
			db:             fakeDB{err: nil},
			redis:          fakeDB{err: nil},
		},
		{
			name:           "Fake DB connected and Redis disconnected fails open",
			method:         http.MethodGet,
			target:         "/health",
			expectedStatus: http.StatusOK,
			expectedBody:   `{"status":"ok","database":"connected","redis":"disconnected"}`,
			db:             fakeDB{err: nil},
			redis:          fakeDB{err: errors.New("redis unavailable")},
		},
		{
			name:           "FakeDB: err = database unavailable",
			method:         http.MethodGet,
			target:         "/health",
			expectedStatus: http.StatusServiceUnavailable,
			expectedBody:   `{"status":"error","database":"disconnected"}`,
			db: fakeDB{
				err: errors.New("database unavailable"),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &Server{
				DB:    tc.db,
				Redis: tc.redis,
			}
			req := httptest.NewRequest(tc.method, tc.target, nil)

			rec := httptest.NewRecorder()

			server.healthHandler(rec, req)

			if rec.Code != tc.expectedStatus {
				t.Fatalf("expected status %d, got %d", tc.expectedStatus, rec.Code)
			}

			if rec.Body.String() != tc.expectedBody {
				t.Errorf("expected body %q, got %q", tc.expectedBody, rec.Body.String())
			}

		})
	}

}

func TestReadyHandler(t *testing.T) {
	tests := []struct {
		name           string
		expectedStatus int
		expectedBody   string
		db             fakeDB
		redis          Pinger
	}{
		{
			name:           "DB connected without Redis configured",
			expectedStatus: http.StatusOK,
			expectedBody:   `{"status":"ready","database":"connected"}`,
			db:             fakeDB{err: nil},
		},
		{
			name:           "DB and Redis connected",
			expectedStatus: http.StatusOK,
			expectedBody:   `{"status":"ready","database":"connected","redis":"connected"}`,
			db:             fakeDB{err: nil},
			redis:          fakeDB{err: nil},
		},
		{
			name:           "DB connected and Redis disconnected returns 503",
			expectedStatus: http.StatusServiceUnavailable,
			expectedBody:   `{"status":"not_ready","database":"connected","redis":"disconnected"}`,
			db:             fakeDB{err: nil},
			redis:          fakeDB{err: errors.New("redis unavailable")},
		},
		{
			name:           "DB disconnected returns 503",
			expectedStatus: http.StatusServiceUnavailable,
			expectedBody:   `{"status":"not_ready","database":"disconnected"}`,
			db:             fakeDB{err: errors.New("database unavailable")},
			redis:          fakeDB{err: nil},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &Server{
				DB:    tc.db,
				Redis: tc.redis,
			}
			req := httptest.NewRequest(http.MethodGet, "/ready", nil)
			rec := httptest.NewRecorder()

			server.readyHandler(rec, req)

			if rec.Code != tc.expectedStatus {
				t.Fatalf("expected status %d, got %d", tc.expectedStatus, rec.Code)
			}
			if rec.Body.String() != tc.expectedBody {
				t.Errorf("expected body %q, got %q", tc.expectedBody, rec.Body.String())
			}
		})
	}
}

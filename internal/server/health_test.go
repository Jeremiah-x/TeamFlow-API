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
				DB: tc.db,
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

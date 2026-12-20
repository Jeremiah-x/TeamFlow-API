package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

type fakeJobInspector struct {
	queues   []jobs.QueueSummary
	failed   []jobs.FailedJobInfo
	retryErr error
	err      error
}

func (f *fakeJobInspector) ListQueues(ctx context.Context) ([]jobs.QueueSummary, error) {
	return f.queues, f.err
}

func (f *fakeJobInspector) ListFailedJobs(ctx context.Context, queue string, page, pageSize int) ([]jobs.FailedJobInfo, error) {
	return f.failed, f.err
}

func (f *fakeJobInspector) RetryFailedJob(ctx context.Context, queue, taskID string) error {
	return f.retryErr
}

func TestJobsHandler(t *testing.T) {
	insp := &fakeJobInspector{
		queues: []jobs.QueueSummary{{Queue: jobs.QueueDefault, Archived: 1}},
		failed: []jobs.FailedJobInfo{{
			ID:           "job-1",
			Type:         jobs.TypeInvitationSend,
			Queue:        jobs.QueueDefault,
			RecordID:     "inv-1",
			Retried:      5,
			MaxRetry:     5,
			LastErr:      "422 invalid email",
			LastFailedAt: time.Now().UTC(),
		}},
	}
	h := handler.NewJobsHandler(insp)
	r := chi.NewRouter()
	r.Get("/internal/jobs/queues", h.ListQueues)
	r.Get("/internal/jobs/failed", h.ListFailedJobs)
	r.Post("/internal/jobs/failed/{queue}/{task_id}/retry", h.RetryFailedJob)

	t.Run("lists queues and failed jobs with query validation", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/jobs/queues", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on queues, got %d", rec.Code)
		}

		recFailed := httptest.NewRecorder()
		r.ServeHTTP(recFailed, httptest.NewRequest(http.MethodGet, "/internal/jobs/failed?queue=default&page=1&page_size=10", nil))
		if recFailed.Code != http.StatusOK {
			t.Fatalf("expected 200 on failed jobs, got %d (%s)", recFailed.Code, recFailed.Body.String())
		}
		var body struct {
			Jobs []jobs.FailedJobInfo `json:"jobs"`
		}
		if err := json.Unmarshal(recFailed.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Jobs) != 1 || body.Jobs[0].RecordID != "inv-1" {
			t.Fatalf("unexpected failed jobs response: %+v", body)
		}

		badQueue := httptest.NewRecorder()
		r.ServeHTTP(badQueue, httptest.NewRequest(http.MethodGet, "/internal/jobs/failed?queue=unknown", nil))
		if badQueue.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid queue, got %d", badQueue.Code)
		}
	})

	t.Run("retries failed job and maps missing job to 404", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/jobs/failed/default/job-1/retry", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on retry, got %d", rec.Code)
		}

		insp.retryErr = asynq.ErrTaskNotFound
		recMissing := httptest.NewRecorder()
		r.ServeHTTP(recMissing, httptest.NewRequest(http.MethodPost, "/internal/jobs/failed/default/job-missing/retry", nil))
		if recMissing.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on missing task retry, got %d", recMissing.Code)
		}
	})
}

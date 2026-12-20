package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
)

// JobInspector defines the internal operational queue inspection operations exposed to ops handlers.
type JobInspector interface {
	ListQueues(ctx context.Context) ([]jobs.QueueSummary, error)
	ListFailedJobs(ctx context.Context, queue string, page, pageSize int) ([]jobs.FailedJobInfo, error)
	RetryFailedJob(ctx context.Context, queue, taskID string) error
}

// JobsHandler exposes protected administrative endpoints to inspect and retry failed Asynq jobs.
type JobsHandler struct {
	inspector JobInspector
}

// NewJobsHandler constructs a JobsHandler.
func NewJobsHandler(inspector JobInspector) *JobsHandler {
	return &JobsHandler{inspector: inspector}
}

// ListQueues returns depth and archived/retry counts for each Asynq queue.
func (h *JobsHandler) ListQueues(w http.ResponseWriter, r *http.Request) {
	queues, err := h.inspector.ListQueues(r.Context())
	if err != nil {
		slog.Error("failed to list queues", "error", err)
		writeJobsJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to inspect queues"})
		return
	}
	writeJobsJSON(w, http.StatusOK, map[string]any{"queues": queues})
}

// ListFailedJobs returns redacted summaries of dead-lettered (archived) jobs in the selected queue.
func (h *JobsHandler) ListFailedJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	queue := q.Get("queue")
	if queue == "" {
		queue = jobs.QueueDefault
	}
	if !jobs.IsValidQueue(queue) {
		writeJobsJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid queue"})
		return
	}

	page := 1
	if q.Has("page") {
		parsed, err := strconv.Atoi(q.Get("page"))
		if err != nil || parsed < 1 {
			writeJobsJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid page"})
			return
		}
		page = parsed
	}

	pageSize := 20
	if q.Has("page_size") {
		parsed, err := strconv.Atoi(q.Get("page_size"))
		if err != nil || parsed < 1 || parsed > 100 {
			writeJobsJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid page_size"})
			return
		}
		pageSize = parsed
	}

	failed, err := h.inspector.ListFailedJobs(r.Context(), queue, page, pageSize)
	if err != nil {
		slog.Error("failed to list failed jobs", "queue", queue, "error", err)
		writeJobsJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to inspect failed jobs"})
		return
	}

	writeJobsJSON(w, http.StatusOK, map[string]any{
		"queue":     queue,
		"page":      page,
		"page_size": pageSize,
		"jobs":      failed,
	})
}

// RetryFailedJob schedules an archived job for immediate retry execution.
func (h *JobsHandler) RetryFailedJob(w http.ResponseWriter, r *http.Request) {
	queue := chi.URLParam(r, "queue")
	taskID := chi.URLParam(r, "task_id")

	if !jobs.IsValidQueue(queue) {
		writeJobsJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid queue"})
		return
	}
	if taskID == "" {
		writeJobsJSON(w, http.StatusBadRequest, map[string]string{"error": "task_id is required"})
		return
	}

	if err := h.inspector.RetryFailedJob(r.Context(), queue, taskID); err != nil {
		if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) {
			writeJobsJSON(w, http.StatusNotFound, map[string]string{"error": "failed job not found"})
			return
		}
		slog.Error("failed to retry archived job", "queue", queue, "job_id", taskID, "error", err)
		writeJobsJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to retry job"})
		return
	}

	writeJobsJSON(w, http.StatusOK, map[string]string{
		"status":  "queued",
		"queue":   queue,
		"task_id": taskID,
	})
}

func writeJobsJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("failed to encode jobs inspection JSON", "error", err)
	}
}

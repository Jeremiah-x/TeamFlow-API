package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

// OptionalField tracks whether a JSON field was omitted, explicitly null, or set to a value.
type OptionalField[T any] struct {
	Set   bool
	Valid bool
	Value T
}

func (o *OptionalField[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Valid = false
		var zero T
		o.Value = zero
		return nil
	}

	var val T
	if err := json.Unmarshal(trimmed, &val); err != nil {
		return err
	}

	o.Valid = true
	o.Value = val
	return nil
}

func (o OptionalField[T]) toServiceOptional() service.Optional[T] {
	return service.Optional[T]{
		Set:   o.Set,
		Valid: o.Valid,
		Value: o.Value,
	}
}

type CreateTaskRequest struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Priority    string     `json:"priority"`
	AssigneeID  *string    `json:"assignee_id"`
	DueDate     *time.Time `json:"due_date"`
}

type UpdateTaskRequest struct {
	Title       OptionalField[string]    `json:"title"`
	Description OptionalField[string]    `json:"description"`
	Status      OptionalField[string]    `json:"status"`
	Priority    OptionalField[string]    `json:"priority"`
	AssigneeID  OptionalField[string]    `json:"assignee_id"`
	DueDate     OptionalField[time.Time] `json:"due_date"`
}

type UpdateTaskStatusRequest struct {
	Status OptionalField[string] `json:"status"`
}

type UpdateTaskPriorityRequest struct {
	Priority OptionalField[string] `json:"priority"`
}

type UpdateTaskAssigneeRequest struct {
	AssigneeID OptionalField[string] `json:"assignee_id"`
}

type TaskResponse struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	ProjectID      string     `json:"project_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Status         string     `json:"status"`
	Priority       string     `json:"priority"`
	AssigneeID     *string    `json:"assignee_id"`
	DueDate        *time.Time `json:"due_date"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type PaginationResponse struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

type TaskProjectSummaryResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OrganizationTaskResponse struct {
	ID             string                     `json:"id"`
	OrganizationID string                     `json:"organization_id"`
	ProjectID      string                     `json:"project_id"`
	Project        TaskProjectSummaryResponse `json:"project"`
	Title          string                     `json:"title"`
	Description    string                     `json:"description"`
	Status         string                     `json:"status"`
	Priority       string                     `json:"priority"`
	AssigneeID     *string                    `json:"assignee_id"`
	DueDate        *time.Time                 `json:"due_date"`
	CreatedAt      time.Time                  `json:"created_at"`
	UpdatedAt      time.Time                  `json:"updated_at"`
}

type ListTasksResponse struct {
	Data       []TaskResponse     `json:"data"`
	Pagination PaginationResponse `json:"pagination"`
}

type ListOrganizationTasksResponse struct {
	Data       []OrganizationTaskResponse `json:"data"`
	Pagination PaginationResponse         `json:"pagination"`
}

type TaskErrorResponse struct {
	Error string `json:"error"`
}

type TaskService interface {
	CreateTask(ctx context.Context, input service.CreateTaskInput) (*repository.Task, error)
	GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
	ListTasks(ctx context.Context, input service.ListTasksInput) (*service.TaskListResult, error)
	ListOrganizationTasks(ctx context.Context, input service.ListTasksInput) (*service.OrganizationTaskListResult, error)
	UpdateTask(ctx context.Context, organizationID, projectID, taskID string, input service.UpdateTaskInput) (*repository.Task, error)
	UpdateTaskStatus(ctx context.Context, organizationID, projectID, taskID, status string) (*repository.Task, error)
	UpdateTaskPriority(ctx context.Context, organizationID, projectID, taskID, priority string) (*repository.Task, error)
	UpdateTaskAssignee(ctx context.Context, organizationID, projectID, taskID string, assigneeID service.Optional[string]) (*repository.Task, error)
	DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error
}

type TaskHandler struct {
	taskService TaskService
}

func NewTaskHandler(taskService TaskService) *TaskHandler {
	return &TaskHandler{
		taskService: taskService,
	}
}

func decodeSingleJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		writeTaskError(w, http.StatusBadRequest, "invalid request body")
		return false
	}

	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeTaskError(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return false
	}

	return true
}

func (h *TaskHandler) CreateTask(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	var req CreateTaskRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	task, err := h.taskService.CreateTask(r.Context(), service.CreateTaskInput{
		OrganizationID: organizationID,
		ProjectID:      projectID,
		Title:          req.Title,
		Description:    req.Description,
		Status:         req.Status,
		Priority:       req.Priority,
		AssigneeID:     req.AssigneeID,
		DueDate:        req.DueDate,
	})
	if err != nil {
		handleTaskServiceError(w, err, "create task")
		return
	}

	writeTaskJSON(w, http.StatusCreated, toTaskResponse(task))
}

func (h *TaskHandler) GetTaskByID(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	task, err := h.taskService.GetTaskByID(r.Context(), organizationID, projectID, taskID)
	if err != nil {
		handleTaskServiceError(w, err, "retrieve task")
		return
	}

	writeTaskJSON(w, http.StatusOK, toTaskResponse(task))
}

func parseTaskListQuery(w http.ResponseWriter, r *http.Request, organizationID, projectID string) (service.ListTasksInput, bool) {
	q := r.URL.Query()
	var limitPtr *int
	if q.Has("limit") {
		val, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeTaskError(w, http.StatusBadRequest, "invalid limit query parameter")
			return service.ListTasksInput{}, false
		}
		limitPtr = &val
	}

	var offsetPtr *int
	if q.Has("offset") {
		val, err := strconv.Atoi(q.Get("offset"))
		if err != nil {
			writeTaskError(w, http.StatusBadRequest, "invalid offset query parameter")
			return service.ListTasksInput{}, false
		}
		offsetPtr = &val
	}

	var dueBefore *time.Time
	if raw := strings.TrimSpace(q.Get("due_before")); raw != "" {
		parsed, err := parseDueDateQueryParam(raw)
		if err != nil {
			writeTaskError(w, http.StatusBadRequest, "invalid due_before query parameter")
			return service.ListTasksInput{}, false
		}
		dueBefore = &parsed
	}

	var dueAfter *time.Time
	if raw := strings.TrimSpace(q.Get("due_after")); raw != "" {
		parsed, err := parseDueDateQueryParam(raw)
		if err != nil {
			writeTaskError(w, http.StatusBadRequest, "invalid due_after query parameter")
			return service.ListTasksInput{}, false
		}
		dueAfter = &parsed
	}

	return service.ListTasksInput{
		OrganizationID: organizationID,
		ProjectID:      projectID,
		Status:         q.Get("status"),
		Priority:       q.Get("priority"),
		AssigneeID:     q.Get("assignee_id"),
		Search:         q.Get("search"),
		DueBefore:      dueBefore,
		DueAfter:       dueAfter,
		Limit:          limitPtr,
		Offset:         offsetPtr,
	}, true
}

func parseDueDateQueryParam(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, raw); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("expected RFC3339 timestamp or YYYY-MM-DD date")
}

func (h *TaskHandler) ListTasks(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")

	input, ok := parseTaskListQuery(w, r, organizationID, projectID)
	if !ok {
		return
	}

	result, err := h.taskService.ListTasks(r.Context(), input)
	if err != nil {
		handleTaskServiceError(w, err, "retrieve tasks")
		return
	}

	items := make([]TaskResponse, 0, len(result.Tasks))
	for i := range result.Tasks {
		items = append(items, toTaskResponse(&result.Tasks[i]))
	}

	writeTaskJSON(w, http.StatusOK, ListTasksResponse{
		Data: items,
		Pagination: PaginationResponse{
			Limit:  result.Limit,
			Offset: result.Offset,
			Total:  result.Total,
		},
	})
}

func (h *TaskHandler) ListOrganizationTasks(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := r.URL.Query().Get("project_id")

	input, ok := parseTaskListQuery(w, r, organizationID, projectID)
	if !ok {
		return
	}

	result, err := h.taskService.ListOrganizationTasks(r.Context(), input)
	if err != nil {
		handleTaskServiceError(w, err, "retrieve organization tasks")
		return
	}

	items := make([]OrganizationTaskResponse, 0, len(result.Tasks))
	for i := range result.Tasks {
		items = append(items, toOrganizationTaskResponse(&result.Tasks[i]))
	}

	writeTaskJSON(w, http.StatusOK, ListOrganizationTasksResponse{
		Data: items,
		Pagination: PaginationResponse{
			Limit:  result.Limit,
			Offset: result.Offset,
			Total:  result.Total,
		},
	})
}

func (h *TaskHandler) UpdateTask(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	var req UpdateTaskRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	task, err := h.taskService.UpdateTask(r.Context(), organizationID, projectID, taskID, service.UpdateTaskInput{
		Title:       req.Title.toServiceOptional(),
		Description: req.Description.toServiceOptional(),
		Status:      req.Status.toServiceOptional(),
		Priority:    req.Priority.toServiceOptional(),
		AssigneeID:  req.AssigneeID.toServiceOptional(),
		DueDate:     req.DueDate.toServiceOptional(),
	})
	if err != nil {
		handleTaskServiceError(w, err, "update task")
		return
	}

	writeTaskJSON(w, http.StatusOK, toTaskResponse(task))
}

func (h *TaskHandler) UpdateTaskStatus(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	var req UpdateTaskStatusRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if !req.Status.Set || !req.Status.Valid {
		writeTaskError(w, http.StatusBadRequest, "invalid task status")
		return
	}

	task, err := h.taskService.UpdateTaskStatus(r.Context(), organizationID, projectID, taskID, req.Status.Value)
	if err != nil {
		handleTaskServiceError(w, err, "update task status")
		return
	}

	writeTaskJSON(w, http.StatusOK, toTaskResponse(task))
}

func (h *TaskHandler) UpdateTaskPriority(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	var req UpdateTaskPriorityRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	if !req.Priority.Set || !req.Priority.Valid {
		writeTaskError(w, http.StatusBadRequest, "invalid task priority")
		return
	}

	task, err := h.taskService.UpdateTaskPriority(r.Context(), organizationID, projectID, taskID, req.Priority.Value)
	if err != nil {
		handleTaskServiceError(w, err, "update task priority")
		return
	}

	writeTaskJSON(w, http.StatusOK, toTaskResponse(task))
}

func (h *TaskHandler) UpdateTaskAssignee(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	var req UpdateTaskAssigneeRequest
	if !decodeSingleJSONBody(w, r, &req) {
		return
	}

	task, err := h.taskService.UpdateTaskAssignee(
		r.Context(),
		organizationID,
		projectID,
		taskID,
		req.AssigneeID.toServiceOptional(),
	)
	if err != nil {
		handleTaskServiceError(w, err, "update task assignee")
		return
	}

	writeTaskJSON(w, http.StatusOK, toTaskResponse(task))
}

func (h *TaskHandler) DeleteTask(w http.ResponseWriter, r *http.Request) {
	organizationID := chi.URLParam(r, "organization_id")
	projectID := chi.URLParam(r, "project_id")
	taskID := chi.URLParam(r, "task_id")

	if err := h.taskService.DeleteTask(r.Context(), organizationID, projectID, taskID); err != nil {
		handleTaskServiceError(w, err, "delete task")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleTaskServiceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, service.ErrInvalidOrganizationID):
		writeTaskError(w, http.StatusBadRequest, "invalid organization ID")
	case errors.Is(err, service.ErrInvalidProjectID):
		writeTaskError(w, http.StatusBadRequest, "invalid project ID")
	case errors.Is(err, service.ErrInvalidTaskID):
		writeTaskError(w, http.StatusBadRequest, "invalid task ID")
	case errors.Is(err, service.ErrInvalidTaskTitle):
		writeTaskError(w, http.StatusBadRequest, "task title is required and must be at most 255 characters")
	case errors.Is(err, service.ErrInvalidTaskStatus):
		writeTaskError(w, http.StatusBadRequest, "invalid task status")
	case errors.Is(err, service.ErrInvalidTaskPriority):
		writeTaskError(w, http.StatusBadRequest, "invalid task priority")
	case errors.Is(err, service.ErrInvalidAssigneeID):
		writeTaskError(w, http.StatusBadRequest, "invalid assignee ID")
	case errors.Is(err, service.ErrAssigneeNotMember):
		writeTaskError(w, http.StatusBadRequest, "assignee is not a member of this organization")
	case errors.Is(err, service.ErrInvalidPagination):
		writeTaskError(w, http.StatusBadRequest, "invalid pagination parameters")
	case errors.Is(err, service.ErrInvalidDateFilter):
		writeTaskError(w, http.StatusBadRequest, "invalid due date filter")
	case errors.Is(err, service.ErrNoTaskFieldsToUpdate):
		writeTaskError(w, http.StatusBadRequest, "at least one field must be provided")
	case errors.Is(err, service.ErrProjectNotFound):
		writeTaskError(w, http.StatusNotFound, "project not found")
	case errors.Is(err, service.ErrTaskNotFound):
		writeTaskError(w, http.StatusNotFound, "task not found")
	default:
		slog.Error("failed to "+operation, "error", err)
		writeTaskError(w, http.StatusInternalServerError, "failed to "+operation)
	}
}

func toTaskResponse(task *repository.Task) TaskResponse {
	var assigneeID *string
	if task.AssigneeID.Valid {
		id := task.AssigneeID.String()
		assigneeID = &id
	}

	var dueDate *time.Time
	if task.DueDate.Valid {
		t := task.DueDate.Time
		dueDate = &t
	}

	return TaskResponse{
		ID:             task.ID.String(),
		OrganizationID: task.OrganizationID.String(),
		ProjectID:      task.ProjectID.String(),
		Title:          task.Title,
		Description:    task.Description,
		Status:         task.Status,
		Priority:       task.Priority,
		AssigneeID:     assigneeID,
		DueDate:        dueDate,
		CreatedAt:      task.CreatedAt.Time,
		UpdatedAt:      task.UpdatedAt.Time,
	}
}

func toOrganizationTaskResponse(task *repository.OrganizationTask) OrganizationTaskResponse {
	base := toTaskResponse(&task.Task)
	return OrganizationTaskResponse{
		ID:             base.ID,
		OrganizationID: base.OrganizationID,
		ProjectID:      base.ProjectID,
		Project: TaskProjectSummaryResponse{
			ID:   task.Project.ID.String(),
			Name: task.Project.Name,
		},
		Title:       base.Title,
		Description: base.Description,
		Status:      base.Status,
		Priority:    base.Priority,
		AssigneeID:  base.AssigneeID,
		DueDate:     base.DueDate,
		CreatedAt:   base.CreatedAt,
		UpdatedAt:   base.UpdatedAt,
	}
}

func writeTaskJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode task response", "error", err)
	}
}

func writeTaskError(w http.ResponseWriter, status int, message string) {
	writeTaskJSON(w, status, TaskErrorResponse{
		Error: message,
	})
}

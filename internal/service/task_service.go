package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	DefaultTaskStatus   = "todo"
	DefaultTaskPriority = "medium"
	DefaultTaskLimit    = 20
	MaxTaskLimit        = 100
)

var validTaskStatuses = []string{
	"todo",
	"in_progress",
	"in_review",
	"completed",
	"cancelled",
}

var validTaskPriorities = []string{
	"low",
	"medium",
	"high",
	"urgent",
}

var (
	ErrInvalidTaskID        = errors.New("invalid task ID")
	ErrTaskNotFound         = errors.New("task not found")
	ErrInvalidTaskTitle     = errors.New("invalid task title")
	ErrInvalidTaskStatus    = errors.New("invalid task status")
	ErrInvalidTaskPriority  = errors.New("invalid task priority")
	ErrInvalidAssigneeID    = errors.New("invalid assignee ID")
	ErrAssigneeNotMember    = errors.New("assignee is not a member of this organization")
	ErrInvalidPagination    = errors.New("invalid pagination parameters")
	ErrInvalidDateFilter    = errors.New("invalid due date filter")
	ErrNoTaskFieldsToUpdate = errors.New("at least one field must be provided")
)

// Optional represents a JSON field that distinguishes omitted, explicit null, and non-null values.
type Optional[T any] struct {
	Set   bool
	Valid bool
	Value T
}

type TaskRepository interface {
	CreateTask(ctx context.Context, task repository.Task) (*repository.Task, error)
	GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
	ListTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.Task, int, error)
	ListOrganizationTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.OrganizationTask, int, error)
	UpdateTask(ctx context.Context, organizationID, projectID, taskID string, params repository.TaskUpdateParams) (*repository.Task, error)
	DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error
}

type TaskProjectReader interface {
	GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error)
}

type TaskOrganizationReader interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type OutboxRecorder interface {
	EnqueueOutboxEvent(ctx context.Context, event repository.OutboxEvent) (*repository.OutboxEvent, error)
}

type TaskReminderSyncer interface {
	SyncForTask(ctx context.Context, task *repository.Task) error
	CancelForTask(ctx context.Context, organizationID, taskID string) error
}

type TaskService struct {
	taskRepo         TaskRepository
	projectRepo      TaskProjectReader
	orgRepo          TaskOrganizationReader
	txRunner         TxRunner
	activityRecorder ActivityRecorder
	outboxRecorder   OutboxRecorder
	reminderSyncer   TaskReminderSyncer
}

func NewTaskService(
	taskRepo TaskRepository,
	projectRepo TaskProjectReader,
	orgRepo TaskOrganizationReader,
) *TaskService {
	return &TaskService{
		taskRepo:    taskRepo,
		projectRepo: projectRepo,
		orgRepo:     orgRepo,
	}
}

func (s *TaskService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *TaskService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

func (s *TaskService) WithOutbox(txRunner TxRunner, recorder OutboxRecorder) *TaskService {
	if txRunner != nil {
		s.txRunner = txRunner
	}
	s.outboxRecorder = recorder
	return s
}

func (s *TaskService) WithReminders(txRunner TxRunner, syncer TaskReminderSyncer) *TaskService {
	if txRunner != nil {
		s.txRunner = txRunner
	}
	s.reminderSyncer = syncer
	return s
}

func (s *TaskService) enqueueTaskAssignedOutbox(ctx context.Context, orgID pgtype.UUID, task *repository.Task) error {
	if s.outboxRecorder == nil || task == nil || !task.AssigneeID.Valid {
		return nil
	}

	payload, err := json.Marshal(jobs.ProcessNotificationPayload{
		OrganizationID: orgID.String(),
		UserID:         task.AssigneeID.String(),
		Type:           "task.assigned",
		Title:          "Task assigned",
		Body:           fmt.Sprintf("You have been assigned to task %q", task.Title),
		EntityID:       task.ID.String(),
	})
	if err != nil {
		return fmt.Errorf("marshal task assigned outbox payload: %w", err)
	}

	if _, err := s.outboxRecorder.EnqueueOutboxEvent(ctx, repository.OutboxEvent{
		EventType:      jobs.TypeNotificationProcess,
		AggregateType:  "task",
		AggregateID:    task.ID,
		OrganizationID: orgID,
		Payload:        payload,
	}); err != nil {
		return fmt.Errorf("enqueue task assigned outbox event: %w", err)
	}

	return nil
}

type CreateTaskInput struct {
	OrganizationID string
	ProjectID      string
	Title          string
	Description    string
	Status         string
	Priority       string
	AssigneeID     *string
	DueDate        *time.Time
}

type ListTasksInput struct {
	OrganizationID string
	ProjectID      string
	Status         string
	Priority       string
	AssigneeID     string
	Search         string
	DueBefore      *time.Time
	DueAfter       *time.Time
	Limit          *int
	Offset         *int
}

type TaskListResult struct {
	Tasks  []repository.Task
	Limit  int
	Offset int
	Total  int
}

type OrganizationTaskListResult struct {
	Tasks  []repository.OrganizationTask
	Limit  int
	Offset int
	Total  int
}

type UpdateTaskInput struct {
	Title       Optional[string]
	Description Optional[string]
	Status      Optional[string]
	Priority    Optional[string]
	AssigneeID  Optional[string]
	DueDate     Optional[time.Time]
}

func parseUUIDString(raw string, sentinel error) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(strings.TrimSpace(raw)); err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: %v", sentinel, err)
	}
	return id, nil
}

func isValidTaskStatus(status string) bool {
	return slices.Contains(validTaskStatuses, status)
}

func isValidTaskPriority(priority string) bool {
	return slices.Contains(validTaskPriorities, priority)
}

func (s *TaskService) validateAssignee(ctx context.Context, organizationID, assigneeID string) (pgtype.UUID, error) {
	parsedAssigneeID, err := parseUUIDString(assigneeID, ErrInvalidAssigneeID)
	if err != nil {
		return pgtype.UUID{}, err
	}

	if _, err := s.orgRepo.GetMemberRole(ctx, parsedAssigneeID.String(), organizationID); err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return pgtype.UUID{}, ErrAssigneeNotMember
		}
		return pgtype.UUID{}, fmt.Errorf("verify task assignee membership: %w", err)
	}

	return parsedAssigneeID, nil
}

func (s *TaskService) verifyProjectExists(ctx context.Context, organizationID, projectID string) error {
	if _, err := s.projectRepo.GetProjectByID(ctx, organizationID, projectID); err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return ErrProjectNotFound
		}
		return fmt.Errorf("verify project existence: %w", err)
	}
	return nil
}

func (s *TaskService) CreateTask(ctx context.Context, input CreateTaskInput) (*repository.Task, error) {
	orgID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	projID, err := parseUUIDString(input.ProjectID, ErrInvalidProjectID)
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > 255 {
		return nil, ErrInvalidTaskTitle
	}

	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = DefaultTaskStatus
	} else if !isValidTaskStatus(status) {
		return nil, ErrInvalidTaskStatus
	}

	priority := strings.TrimSpace(input.Priority)
	if priority == "" {
		priority = DefaultTaskPriority
	} else if !isValidTaskPriority(priority) {
		return nil, ErrInvalidTaskPriority
	}

	if err := s.verifyProjectExists(ctx, orgID.String(), projID.String()); err != nil {
		return nil, err
	}

	var assigneeID pgtype.UUID
	if input.AssigneeID != nil {
		assigneeID, err = s.validateAssignee(ctx, orgID.String(), *input.AssigneeID)
		if err != nil {
			return nil, err
		}
	}

	var dueDate pgtype.Timestamptz
	if input.DueDate != nil {
		dueDate = pgtype.Timestamptz{
			Time:  *input.DueDate,
			Valid: true,
		}
	}

	task := repository.Task{
		OrganizationID: orgID,
		ProjectID:      projID,
		Title:          title,
		Description:    input.Description,
		Status:         status,
		Priority:       priority,
		AssigneeID:     assigneeID,
		DueDate:        dueDate,
	}

	var createdTask *repository.Task
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		createdTask, err = s.taskRepo.CreateTask(txCtx, task)
		if err != nil {
			if constraint, ok := database.ForeignKeyViolation(err); ok {
				switch constraint {
				case "tasks_project_organization_fk":
					return ErrProjectNotFound
				case "tasks_assignee_organization_fk":
					return ErrAssigneeNotMember
				}
			}
			return fmt.Errorf("create task: %w", err)
		}

		meta := map[string]any{
			"project_id": projID.String(),
			"title":      createdTask.Title,
			"status":     createdTask.Status,
			"priority":   createdTask.Priority,
		}
		if createdTask.AssigneeID.Valid {
			meta["assignee_id"] = createdTask.AssigneeID.String()
		}

		if err := recordActivity(
			txCtx,
			s.activityRecorder,
			orgID,
			"",
			"task",
			createdTask.ID,
			"task.created",
			meta,
		); err != nil {
			return err
		}

		if err := s.enqueueTaskAssignedOutbox(txCtx, orgID, createdTask); err != nil {
			return err
		}
		if s.reminderSyncer != nil {
			return s.reminderSyncer.SyncForTask(txCtx, createdTask)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return createdTask, nil
}

func (s *TaskService) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
	orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return nil, err
	}

	tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
	if err != nil {
		return nil, err
	}

	task, err := s.taskRepo.GetTaskByID(ctx, orgID.String(), projID.String(), tID.String())
	if err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, fmt.Errorf("get task: %w", err)
	}

	return task, nil
}

func validateTaskListInput(input ListTasksInput, requireProjectID bool) (repository.TaskListFilter, error) {
	orgID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
	if err != nil {
		return repository.TaskListFilter{}, err
	}

	var projIDStr string
	trimmedProjID := strings.TrimSpace(input.ProjectID)
	if requireProjectID || trimmedProjID != "" {
		projID, err := parseUUIDString(trimmedProjID, ErrInvalidProjectID)
		if err != nil {
			return repository.TaskListFilter{}, err
		}
		projIDStr = projID.String()
	}

	status := strings.TrimSpace(input.Status)
	if status != "" && !isValidTaskStatus(status) {
		return repository.TaskListFilter{}, ErrInvalidTaskStatus
	}

	priority := strings.TrimSpace(input.Priority)
	if priority != "" && !isValidTaskPriority(priority) {
		return repository.TaskListFilter{}, ErrInvalidTaskPriority
	}

	assigneeIDStr := strings.TrimSpace(input.AssigneeID)
	if assigneeIDStr != "" {
		parsedAssignee, err := parseUUIDString(assigneeIDStr, ErrInvalidAssigneeID)
		if err != nil {
			return repository.TaskListFilter{}, err
		}
		assigneeIDStr = parsedAssignee.String()
	}

	if input.DueBefore != nil && input.DueAfter != nil && input.DueAfter.After(*input.DueBefore) {
		return repository.TaskListFilter{}, ErrInvalidDateFilter
	}

	limit, offset, err := parsePagination(input.Limit, input.Offset, DefaultTaskLimit, MaxTaskLimit)
	if err != nil {
		return repository.TaskListFilter{}, err
	}

	return repository.TaskListFilter{
		OrganizationID: orgID.String(),
		ProjectID:      projIDStr,
		Status:         status,
		Priority:       priority,
		AssigneeID:     assigneeIDStr,
		Search:         strings.TrimSpace(input.Search),
		DueBefore:      input.DueBefore,
		DueAfter:       input.DueAfter,
		Limit:          limit,
		Offset:         offset,
	}, nil
}

func (s *TaskService) ListTasks(ctx context.Context, input ListTasksInput) (*TaskListResult, error) {
	filter, err := validateTaskListInput(input, true)
	if err != nil {
		return nil, err
	}

	if err := s.verifyProjectExists(ctx, filter.OrganizationID, filter.ProjectID); err != nil {
		return nil, err
	}

	tasks, total, err := s.taskRepo.ListTasks(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}

	return &TaskListResult{
		Tasks:  tasks,
		Limit:  filter.Limit,
		Offset: filter.Offset,
		Total:  total,
	}, nil
}

// ListOrganizationTasks returns paginated, filtered tasks across all projects in an organization.
func (s *TaskService) ListOrganizationTasks(ctx context.Context, input ListTasksInput) (*OrganizationTaskListResult, error) {
	filter, err := validateTaskListInput(input, false)
	if err != nil {
		return nil, err
	}

	tasks, total, err := s.taskRepo.ListOrganizationTasks(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list organization tasks: %w", err)
	}

	return &OrganizationTaskListResult{
		Tasks:  tasks,
		Limit:  filter.Limit,
		Offset: filter.Offset,
		Total:  total,
	}, nil
}

func (s *TaskService) UpdateTask(
	ctx context.Context,
	organizationID, projectID, taskID string,
	input UpdateTaskInput,
) (*repository.Task, error) {
	orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return nil, err
	}

	tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
	if err != nil {
		return nil, err
	}

	if !input.Title.Set &&
		!input.Description.Set &&
		!input.Status.Set &&
		!input.Priority.Set &&
		!input.AssigneeID.Set &&
		!input.DueDate.Set {
		return nil, ErrNoTaskFieldsToUpdate
	}

	var params repository.TaskUpdateParams

	if input.Title.Set {
		if !input.Title.Valid {
			return nil, ErrInvalidTaskTitle
		}
		title := strings.TrimSpace(input.Title.Value)
		if title == "" || utf8.RuneCountInString(title) > 255 {
			return nil, ErrInvalidTaskTitle
		}
		params.TitleSet = true
		params.Title = title
	}

	if input.Description.Set {
		params.DescriptionSet = true
		if input.Description.Valid {
			params.Description = pgtype.Text{String: input.Description.Value, Valid: true}
		}
	}

	if input.Status.Set {
		if !input.Status.Valid {
			return nil, ErrInvalidTaskStatus
		}
		status := strings.TrimSpace(input.Status.Value)
		if !isValidTaskStatus(status) {
			return nil, ErrInvalidTaskStatus
		}
		params.StatusSet = true
		params.Status = status
	}

	if input.Priority.Set {
		if !input.Priority.Valid {
			return nil, ErrInvalidTaskPriority
		}
		priority := strings.TrimSpace(input.Priority.Value)
		if !isValidTaskPriority(priority) {
			return nil, ErrInvalidTaskPriority
		}
		params.PrioritySet = true
		params.Priority = priority
	}

	if input.AssigneeID.Set {
		params.AssigneeIDSet = true
		if input.AssigneeID.Valid {
			assigneeUUID, err := s.validateAssignee(ctx, orgID.String(), input.AssigneeID.Value)
			if err != nil {
				return nil, err
			}
			params.AssigneeID = assigneeUUID
		}
	}

	if input.DueDate.Set {
		params.DueDateSet = true
		if input.DueDate.Valid {
			params.DueDate = pgtype.Timestamptz{Time: input.DueDate.Value, Valid: true}
		}
	}

	var updated *repository.Task
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		updated, err = s.taskRepo.UpdateTask(txCtx, orgID.String(), projID.String(), tID.String(), params)
		if err != nil {
			if errors.Is(err, repository.ErrTaskNotFound) {
				return ErrTaskNotFound
			}
			if constraint, ok := database.ForeignKeyViolation(err); ok && constraint == "tasks_assignee_organization_fk" {
				return ErrAssigneeNotMember
			}
			return fmt.Errorf("update task: %w", err)
		}

		if err := s.recordTaskUpdateActivities(txCtx, orgID, projID, updated, params); err != nil {
			return err
		}
		if params.AssigneeIDSet && updated.AssigneeID.Valid {
			if err := s.enqueueTaskAssignedOutbox(txCtx, orgID, updated); err != nil {
				return err
			}
		}
		if s.reminderSyncer != nil && (params.DueDateSet || params.StatusSet || params.AssigneeIDSet) {
			return s.reminderSyncer.SyncForTask(txCtx, updated)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return updated, nil
}

func (s *TaskService) recordTaskUpdateActivities(
	ctx context.Context,
	orgID, projID pgtype.UUID,
	updated *repository.Task,
	params repository.TaskUpdateParams,
) error {
	if s.activityRecorder == nil {
		return nil
	}

	recordedSpecific := false
	if params.StatusSet {
		recordedSpecific = true
		action := "task.status_changed"
		if params.Status == "completed" {
			action = "task.completed"
		}
		if err := recordActivity(ctx, s.activityRecorder, orgID, "", "task", updated.ID, action, map[string]any{
			"project_id": projID.String(),
			"status":     updated.Status,
		}); err != nil {
			return err
		}
	}

	if params.PrioritySet {
		recordedSpecific = true
		if err := recordActivity(ctx, s.activityRecorder, orgID, "", "task", updated.ID, "task.priority_changed", map[string]any{
			"project_id": projID.String(),
			"priority":   updated.Priority,
		}); err != nil {
			return err
		}
	}

	if params.AssigneeIDSet {
		recordedSpecific = true
		meta := map[string]any{"project_id": projID.String()}
		if updated.AssigneeID.Valid {
			meta["assignee_id"] = updated.AssigneeID.String()
		} else {
			meta["assignee_id"] = nil
		}
		if err := recordActivity(ctx, s.activityRecorder, orgID, "", "task", updated.ID, "task.assigned", meta); err != nil {
			return err
		}
	}

	if !recordedSpecific || params.TitleSet || params.DescriptionSet || params.DueDateSet {
		return recordActivity(ctx, s.activityRecorder, orgID, "", "task", updated.ID, "task.updated", map[string]any{
			"project_id": projID.String(),
			"title":      updated.Title,
		})
	}

	return nil
}

func (s *TaskService) UpdateTaskStatus(
	ctx context.Context,
	organizationID, projectID, taskID, status string,
) (*repository.Task, error) {
	return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
		Status: Optional[string]{Set: true, Valid: true, Value: status},
	})
}

func (s *TaskService) UpdateTaskPriority(
	ctx context.Context,
	organizationID, projectID, taskID, priority string,
) (*repository.Task, error) {
	return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
		Priority: Optional[string]{Set: true, Valid: true, Value: priority},
	})
}

func (s *TaskService) UpdateTaskAssignee(
	ctx context.Context,
	organizationID, projectID, taskID string,
	assigneeID Optional[string],
) (*repository.Task, error) {
	if !assigneeID.Set {
		return nil, ErrInvalidAssigneeID
	}

	return s.UpdateTask(ctx, organizationID, projectID, taskID, UpdateTaskInput{
		AssigneeID: assigneeID,
	})
}

func (s *TaskService) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
	orgID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return err
	}

	projID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return err
	}

	tID, err := parseUUIDString(taskID, ErrInvalidTaskID)
	if err != nil {
		return err
	}

	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if s.reminderSyncer != nil {
			if err := s.reminderSyncer.CancelForTask(txCtx, orgID.String(), tID.String()); err != nil {
				return err
			}
		}

		if err := s.taskRepo.DeleteTask(txCtx, orgID.String(), projID.String(), tID.String()); err != nil {
			if errors.Is(err, repository.ErrTaskNotFound) {
				return ErrTaskNotFound
			}
			return fmt.Errorf("delete task: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, orgID, "", "task", tID, "task.deleted", map[string]any{
			"project_id": projID.String(),
		})
	})
}

package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeTaskRepository struct {
	Task        *repository.Task
	Tasks       []repository.Task
	OrgTasks    []repository.OrganizationTask
	Total       int
	Err         error
	CreateCalls int
	GetCalls    int
	ListCalls   int
	ListOrgCall int
	UpdateCalls int
	DeleteCalls int

	CreatedTask    repository.Task
	ReceivedFilter repository.TaskListFilter
	ReceivedOrgID  string
	ReceivedProjID string
	ReceivedTaskID string
	ReceivedUpdate repository.TaskUpdateParams
}

func (f *FakeTaskRepository) CreateTask(ctx context.Context, task repository.Task) (*repository.Task, error) {
	f.CreateCalls++
	f.CreatedTask = task
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Task != nil {
		return f.Task, nil
	}
	return &task, nil
}

func (f *FakeTaskRepository) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
	f.GetCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedProjID = projectID
	f.ReceivedTaskID = taskID
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Task, nil
}

func (f *FakeTaskRepository) ListTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.Task, int, error) {
	f.ListCalls++
	f.ReceivedFilter = filter
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.Tasks, f.Total, nil
}

func (f *FakeTaskRepository) ListOrganizationTasks(ctx context.Context, filter repository.TaskListFilter) ([]repository.OrganizationTask, int, error) {
	f.ListOrgCall++
	f.ReceivedFilter = filter
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.OrgTasks, f.Total, nil
}

func (f *FakeTaskRepository) UpdateTask(ctx context.Context, organizationID, projectID, taskID string, params repository.TaskUpdateParams) (*repository.Task, error) {
	f.UpdateCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedProjID = projectID
	f.ReceivedTaskID = taskID
	f.ReceivedUpdate = params
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Task, nil
}

func (f *FakeTaskRepository) DeleteTask(ctx context.Context, organizationID, projectID, taskID string) error {
	f.DeleteCalls++
	f.ReceivedOrgID = organizationID
	f.ReceivedProjID = projectID
	f.ReceivedTaskID = taskID
	return f.Err
}

type FakeTaskProjectReader struct {
	Project *repository.Project
	Err     error
	Calls   int
}

func (f *FakeTaskProjectReader) GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error) {
	f.Calls++
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Project, nil
}

type FakeTaskOrgReader struct {
	Role  string
	Err   error
	Calls int
}

func (f *FakeTaskOrgReader) GetMemberRole(ctx context.Context, userID, organizationID string) (string, error) {
	f.Calls++
	if f.Err != nil {
		return "", f.Err
	}
	return f.Role, nil
}

const (
	taskTestOrgID  = "550e8400-e29b-41d4-a716-446655440000"
	taskTestProjID = "660e8400-e29b-41d4-a716-446655440000"
	taskTestID     = "770e8400-e29b-41d4-a716-446655440000"
	taskTestUserID = "880e8400-e29b-41d4-a716-446655440000"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func TestTaskService_CreateTask(t *testing.T) {
	ctx := context.Background()
	due := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

	t.Run("applies default status and priority and trims title", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{}
		projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
		orgReader := &FakeTaskOrgReader{Role: "member"}

		srv := service.NewTaskService(taskRepo, projReader, orgReader)
		created, err := srv.CreateTask(ctx, service.CreateTaskInput{
			OrganizationID: taskTestOrgID,
			ProjectID:      taskTestProjID,
			Title:          "  Implement auth  ",
			Description:    "JWT middleware",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if created.Status != "todo" || created.Priority != "medium" {
			t.Errorf("expected defaults todo/medium, got %s/%s", created.Status, created.Priority)
		}
		if created.Title != "Implement auth" {
			t.Errorf("expected trimmed title, got %q", created.Title)
		}
		if taskRepo.CreateCalls != 1 || projReader.Calls != 1 || orgReader.Calls != 0 {
			t.Errorf("unexpected call counts: repo=%d proj=%d org=%d", taskRepo.CreateCalls, projReader.Calls, orgReader.Calls)
		}
	})

	t.Run("creates task with valid assignee and due date", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{}
		projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
		orgReader := &FakeTaskOrgReader{Role: "admin"}

		srv := service.NewTaskService(taskRepo, projReader, orgReader)
		created, err := srv.CreateTask(ctx, service.CreateTaskInput{
			OrganizationID: taskTestOrgID,
			ProjectID:      taskTestProjID,
			Title:          "Assigned task",
			Status:         "in_progress",
			Priority:       "urgent",
			AssigneeID:     strPtr(taskTestUserID),
			DueDate:        &due,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !created.AssigneeID.Valid || created.AssigneeID.String() != taskTestUserID {
			t.Errorf("expected assignee %s, got %+v", taskTestUserID, created.AssigneeID)
		}
		if !created.DueDate.Valid || !created.DueDate.Time.Equal(due) {
			t.Errorf("expected due date %v, got %+v", due, created.DueDate)
		}
		if orgReader.Calls != 1 {
			t.Errorf("expected org membership check once, got %d", orgReader.Calls)
		}
	})

	cases := []struct {
		name        string
		input       service.CreateTaskInput
		projErr     error
		orgErr      error
		repoErr     error
		expectedErr error
		expectRepo  bool
	}{
		{
			name: "invalid organization UUID",
			input: service.CreateTaskInput{
				OrganizationID: "bad-uuid",
				ProjectID:      taskTestProjID,
				Title:          "Task",
			},
			expectedErr: service.ErrInvalidOrganizationID,
		},
		{
			name: "invalid project UUID",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      "bad-uuid",
				Title:          "Task",
			},
			expectedErr: service.ErrInvalidProjectID,
		},
		{
			name: "empty title",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "   ",
			},
			expectedErr: service.ErrInvalidTaskTitle,
		},
		{
			name: "title exceeds 255 characters",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          strings.Repeat("a", 256),
			},
			expectedErr: service.ErrInvalidTaskTitle,
		},
		{
			name: "invalid status",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
				Status:         "archived",
			},
			expectedErr: service.ErrInvalidTaskStatus,
		},
		{
			name: "invalid priority",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
				Priority:       "critical",
			},
			expectedErr: service.ErrInvalidTaskPriority,
		},
		{
			name: "project not found in organization",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
			},
			projErr:     repository.ErrProjectNotFound,
			expectedErr: service.ErrProjectNotFound,
		},
		{
			name: "invalid assignee UUID",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
				AssigneeID:     strPtr("bad-user-id"),
			},
			expectedErr: service.ErrInvalidAssigneeID,
		},
		{
			name: "assignee not a member of organization",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
				AssigneeID:     strPtr(taskTestUserID),
			},
			orgErr:      repository.ErrMembershipNotFound,
			expectedErr: service.ErrAssigneeNotMember,
		},
		{
			name: "translates FK violation on assignee from race condition",
			input: service.CreateTaskInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Title:          "Task",
				AssigneeID:     strPtr(taskTestUserID),
			},
			repoErr:     &pgconn.PgError{Code: "23503", ConstraintName: "tasks_assignee_organization_fk"},
			expectedErr: service.ErrAssigneeNotMember,
			expectRepo:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			taskRepo := &FakeTaskRepository{Err: tc.repoErr}
			projReader := &FakeTaskProjectReader{Project: &repository.Project{}, Err: tc.projErr}
			orgReader := &FakeTaskOrgReader{Role: "member", Err: tc.orgErr}

			srv := service.NewTaskService(taskRepo, projReader, orgReader)
			_, err := srv.CreateTask(ctx, tc.input)

			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("expected %v, got %v", tc.expectedErr, err)
			}
			if !tc.expectRepo && taskRepo.CreateCalls != 0 {
				t.Errorf("expected repo not to be called, got %d", taskRepo.CreateCalls)
			}
		})
	}
}

func TestTaskService_GetTaskByID(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		expected := &repository.Task{Title: "Found"}
		taskRepo := &FakeTaskRepository{Task: expected}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})

		got, err := srv.GetTaskByID(ctx, " "+taskTestOrgID+" ", taskTestProjID, taskTestID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != expected {
			t.Errorf("expected %v, got %v", expected, got)
		}
		if taskRepo.ReceivedOrgID != taskTestOrgID || taskRepo.ReceivedProjID != taskTestProjID || taskRepo.ReceivedTaskID != taskTestID {
			t.Errorf("unexpected IDs forwarded: org=%s proj=%s task=%s", taskRepo.ReceivedOrgID, taskRepo.ReceivedProjID, taskRepo.ReceivedTaskID)
		}
	})

	t.Run("validation and not found errors", func(t *testing.T) {
		cases := []struct {
			name    string
			orgID   string
			projID  string
			taskID  string
			repoErr error
			wantErr error
		}{
			{"invalid org", "bad", taskTestProjID, taskTestID, nil, service.ErrInvalidOrganizationID},
			{"invalid proj", taskTestOrgID, "bad", taskTestID, nil, service.ErrInvalidProjectID},
			{"invalid task", taskTestOrgID, taskTestProjID, "bad", nil, service.ErrInvalidTaskID},
			{"not found", taskTestOrgID, taskTestProjID, taskTestID, repository.ErrTaskNotFound, service.ErrTaskNotFound},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				taskRepo := &FakeTaskRepository{Err: tc.repoErr}
				srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
				_, err := srv.GetTaskByID(ctx, tc.orgID, tc.projID, tc.taskID)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got %v", tc.wantErr, err)
				}
			})
		}
	})
}

func TestTaskService_ListTasks(t *testing.T) {
	ctx := context.Background()

	t.Run("applies pagination defaults and passes filters", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{
			Tasks: []repository.Task{{Title: "One"}},
			Total: 1,
		}
		projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
		srv := service.NewTaskService(taskRepo, projReader, &FakeTaskOrgReader{})

		res, err := srv.ListTasks(ctx, service.ListTasksInput{
			OrganizationID: taskTestOrgID,
			ProjectID:      taskTestProjID,
			Status:         "in_progress",
			Priority:       "high",
			AssigneeID:     taskTestUserID,
			Search:         "  auth ",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Limit != service.DefaultTaskLimit || res.Offset != 0 || res.Total != 1 {
			t.Errorf("unexpected pagination result: %+v", res)
		}
		if taskRepo.ReceivedFilter.Search != "auth" || taskRepo.ReceivedFilter.Status != "in_progress" {
			t.Errorf("unexpected filter forwarded: %+v", taskRepo.ReceivedFilter)
		}
	})

	cases := []struct {
		name    string
		input   service.ListTasksInput
		projErr error
		wantErr error
	}{
		{
			name: "invalid status filter",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Status:         "bogus",
			},
			wantErr: service.ErrInvalidTaskStatus,
		},
		{
			name: "invalid priority filter",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Priority:       "bogus",
			},
			wantErr: service.ErrInvalidTaskPriority,
		},
		{
			name: "invalid assignee filter",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				AssigneeID:     "not-a-uuid",
			},
			wantErr: service.ErrInvalidAssigneeID,
		},
		{
			name: "limit zero",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Limit:          intPtr(0),
			},
			wantErr: service.ErrInvalidPagination,
		},
		{
			name: "limit exceeds max",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Limit:          intPtr(101),
			},
			wantErr: service.ErrInvalidPagination,
		},
		{
			name: "negative offset",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
				Offset:         intPtr(-1),
			},
			wantErr: service.ErrInvalidPagination,
		},
		{
			name: "missing project",
			input: service.ListTasksInput{
				OrganizationID: taskTestOrgID,
				ProjectID:      taskTestProjID,
			},
			projErr: repository.ErrProjectNotFound,
			wantErr: service.ErrProjectNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			taskRepo := &FakeTaskRepository{}
			projReader := &FakeTaskProjectReader{Project: &repository.Project{}, Err: tc.projErr}
			srv := service.NewTaskService(taskRepo, projReader, &FakeTaskOrgReader{})

			_, err := srv.ListTasks(ctx, tc.input)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
			if taskRepo.ListCalls != 0 {
				t.Errorf("expected ListTasks repo not to be called")
			}
		})
	}
}

func TestTaskService_UpdateAndPatch(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects empty update input", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
		_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{})
		if !errors.Is(err, service.ErrNoTaskFieldsToUpdate) {
			t.Fatalf("expected ErrNoTaskFieldsToUpdate, got %v", err)
		}
	})

	t.Run("rejects explicit null title, status, or priority", func(t *testing.T) {
		srv := service.NewTaskService(&FakeTaskRepository{}, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})

		_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
			Title: service.Optional[string]{Set: true, Valid: false},
		})
		if !errors.Is(err, service.ErrInvalidTaskTitle) {
			t.Fatalf("expected ErrInvalidTaskTitle, got %v", err)
		}

		_, err = srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
			Status: service.Optional[string]{Set: true, Valid: false},
		})
		if !errors.Is(err, service.ErrInvalidTaskStatus) {
			t.Fatalf("expected ErrInvalidTaskStatus, got %v", err)
		}

		_, err = srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
			Priority: service.Optional[string]{Set: true, Valid: false},
		})
		if !errors.Is(err, service.ErrInvalidTaskPriority) {
			t.Fatalf("expected ErrInvalidTaskPriority, got %v", err)
		}
	})

	t.Run("allows clearing assignee and due date with explicit null", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{Task: &repository.Task{Title: "Keep"}}
		orgReader := &FakeTaskOrgReader{}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, orgReader)

		_, err := srv.UpdateTask(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.UpdateTaskInput{
			AssigneeID: service.Optional[string]{Set: true, Valid: false},
			DueDate:    service.Optional[time.Time]{Set: true, Valid: false},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !taskRepo.ReceivedUpdate.AssigneeIDSet || taskRepo.ReceivedUpdate.AssigneeID.Valid {
			t.Errorf("expected AssigneeIDSet=true and Valid=false")
		}
		if !taskRepo.ReceivedUpdate.DueDateSet || taskRepo.ReceivedUpdate.DueDate.Valid {
			t.Errorf("expected DueDateSet=true and Valid=false")
		}
		if orgReader.Calls != 0 {
			t.Errorf("expected no org membership check when clearing assignee")
		}
	})

	t.Run("dedicated status, priority, and assignee updates reuse validation", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{Task: &repository.Task{Status: "completed"}}
		orgReader := &FakeTaskOrgReader{Role: "member"}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, orgReader)

		if _, err := srv.UpdateTaskStatus(ctx, taskTestOrgID, taskTestProjID, taskTestID, "completed"); err != nil {
			t.Fatalf("UpdateTaskStatus failed: %v", err)
		}
		if !taskRepo.ReceivedUpdate.StatusSet || taskRepo.ReceivedUpdate.Status != "completed" {
			t.Errorf("unexpected status update params: %+v", taskRepo.ReceivedUpdate)
		}

		if _, err := srv.UpdateTaskPriority(ctx, taskTestOrgID, taskTestProjID, taskTestID, "urgent"); err != nil {
			t.Fatalf("UpdateTaskPriority failed: %v", err)
		}
		if !taskRepo.ReceivedUpdate.PrioritySet || taskRepo.ReceivedUpdate.Priority != "urgent" {
			t.Errorf("unexpected priority update params: %+v", taskRepo.ReceivedUpdate)
		}

		if _, err := srv.UpdateTaskAssignee(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.Optional[string]{
			Set: true, Valid: true, Value: taskTestUserID,
		}); err != nil {
			t.Fatalf("UpdateTaskAssignee failed: %v", err)
		}
		if orgReader.Calls != 1 {
			t.Errorf("expected membership check on assignee patch")
		}

		if _, err := srv.UpdateTaskAssignee(ctx, taskTestOrgID, taskTestProjID, taskTestID, service.Optional[string]{Set: false}); !errors.Is(err, service.ErrInvalidAssigneeID) {
			t.Fatalf("expected ErrInvalidAssigneeID when assignee_id omitted, got %v", err)
		}
	})
}

func TestTaskService_DeleteTask(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
		if err := srv.DeleteTask(ctx, taskTestOrgID, taskTestProjID, taskTestID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if taskRepo.DeleteCalls != 1 {
			t.Errorf("expected 1 delete call, got %d", taskRepo.DeleteCalls)
		}
	})

	t.Run("translates ErrTaskNotFound", func(t *testing.T) {
		taskRepo := &FakeTaskRepository{Err: repository.ErrTaskNotFound}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
		if err := srv.DeleteTask(ctx, taskTestOrgID, taskTestProjID, taskTestID); !errors.Is(err, service.ErrTaskNotFound) {
			t.Fatalf("expected ErrTaskNotFound, got %v", err)
		}
	})
}

func TestTaskService_ListOrganizationTasks(t *testing.T) {
	ctx := context.Background()

	t.Run("applies defaults and forwards optional filters without requiring project_id", func(t *testing.T) {
		dueBefore := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		dueAfter := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

		taskRepo := &FakeTaskRepository{
			OrgTasks: []repository.OrganizationTask{
				{
					Task:    repository.Task{Title: "Org-wide task"},
					Project: repository.TaskProjectSummary{Name: "Website"},
				},
			},
			Total: 1,
		}
		srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})

		res, err := srv.ListOrganizationTasks(ctx, service.ListTasksInput{
			OrganizationID: taskTestOrgID,
			ProjectID:      taskTestProjID,
			Status:         "in_progress",
			Priority:       "high",
			AssigneeID:     taskTestUserID,
			Search:         "  wide  ",
			DueBefore:      &dueBefore,
			DueAfter:       &dueAfter,
		})
		if err != nil {
			t.Fatalf("ListOrganizationTasks failed: %v", err)
		}
		if res.Limit != service.DefaultTaskLimit || res.Offset != 0 || res.Total != 1 || len(res.Tasks) != 1 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if taskRepo.ListOrgCall != 1 || taskRepo.ReceivedFilter.ProjectID != taskTestProjID || taskRepo.ReceivedFilter.Search != "wide" {
			t.Errorf("unexpected repo call/filter: calls=%d filter=%+v", taskRepo.ListOrgCall, taskRepo.ReceivedFilter)
		}
	})

	t.Run("validates invalid filters, date ranges, and pagination", func(t *testing.T) {
		dueEarly := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		dueLate := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

		cases := []struct {
			name    string
			input   service.ListTasksInput
			wantErr error
		}{
			{"invalid org ID", service.ListTasksInput{OrganizationID: "bad"}, service.ErrInvalidOrganizationID},
			{"invalid optional project ID", service.ListTasksInput{OrganizationID: taskTestOrgID, ProjectID: "bad"}, service.ErrInvalidProjectID},
			{"invalid status", service.ListTasksInput{OrganizationID: taskTestOrgID, Status: "unknown"}, service.ErrInvalidTaskStatus},
			{"invalid priority", service.ListTasksInput{OrganizationID: taskTestOrgID, Priority: "unknown"}, service.ErrInvalidTaskPriority},
			{"invalid assignee", service.ListTasksInput{OrganizationID: taskTestOrgID, AssigneeID: "bad"}, service.ErrInvalidAssigneeID},
			{"due_after after due_before", service.ListTasksInput{OrganizationID: taskTestOrgID, DueAfter: &dueLate, DueBefore: &dueEarly}, service.ErrInvalidDateFilter},
			{"limit out of range", service.ListTasksInput{OrganizationID: taskTestOrgID, Limit: intPtr(101)}, service.ErrInvalidPagination},
			{"negative offset", service.ListTasksInput{OrganizationID: taskTestOrgID, Offset: intPtr(-1)}, service.ErrInvalidPagination},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				taskRepo := &FakeTaskRepository{}
				srv := service.NewTaskService(taskRepo, &FakeTaskProjectReader{}, &FakeTaskOrgReader{})
				_, err := srv.ListOrganizationTasks(ctx, tc.input)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got %v", tc.wantErr, err)
				}
				if taskRepo.ListOrgCall != 0 {
					t.Errorf("expected repo not to be called on invalid input")
				}
			})
		}
	})
}

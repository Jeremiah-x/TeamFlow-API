package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeActivityRepository struct {
	Recorded       []repository.OrganizationActivity
	RecordErr      error
	Activities     []repository.OrganizationActivity
	Total          int
	Err            error
	ReceivedFilter repository.ActivityListFilter
	ReceivedOrgID  string
	ReceivedProjID string
	ReceivedTaskID string
	ReceivedLimit  int
	ReceivedOffset int
}

func (f *FakeActivityRepository) RecordActivity(ctx context.Context, activity repository.OrganizationActivity) (*repository.OrganizationActivity, error) {
	if f.RecordErr != nil {
		return nil, f.RecordErr
	}
	f.Recorded = append(f.Recorded, activity)
	return &activity, nil
}

func (f *FakeActivityRepository) ListOrganizationActivities(ctx context.Context, filter repository.ActivityListFilter) ([]repository.OrganizationActivity, int, error) {
	f.ReceivedFilter = filter
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.Activities, f.Total, nil
}

func (f *FakeActivityRepository) ListProjectActivities(ctx context.Context, organizationID, projectID string, limit, offset int) ([]repository.OrganizationActivity, int, error) {
	f.ReceivedOrgID = organizationID
	f.ReceivedProjID = projectID
	f.ReceivedLimit = limit
	f.ReceivedOffset = offset
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.Activities, f.Total, nil
}

func (f *FakeActivityRepository) ListTaskActivities(ctx context.Context, organizationID, taskID string, limit, offset int) ([]repository.OrganizationActivity, int, error) {
	f.ReceivedOrgID = organizationID
	f.ReceivedTaskID = taskID
	f.ReceivedLimit = limit
	f.ReceivedOffset = offset
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.Activities, f.Total, nil
}

type FakeTxRunner struct {
	Calls int
}

func (f *FakeTxRunner) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	f.Calls++
	return fn(ctx)
}

func TestActivityService_Listing(t *testing.T) {
	ctx := context.Background()
	const (
		orgID  = "11111111-1111-1111-1111-111111111111"
		projID = "22222222-2222-2222-2222-222222222222"
		taskID = "33333333-3333-3333-3333-333333333333"
		userID = "44444444-4444-4444-4444-444444444444"
	)

	t.Run("ListOrganizationActivities applies defaults and validates actor UUID", func(t *testing.T) {
		repo := &FakeActivityRepository{
			Activities: []repository.OrganizationActivity{{Action: "project.created"}},
			Total:      1,
		}
		srv := service.NewActivityService(repo, &FakeTaskProjectReader{}, &FakeCommentTaskReader{})

		res, err := srv.ListOrganizationActivities(ctx, service.ListActivitiesInput{
			OrganizationID: orgID,
			EntityType:     "project",
			ActorID:        userID,
			Action:         "project.created",
		})
		if err != nil || res.Limit != service.DefaultActivityLimit || res.Total != 1 {
			t.Fatalf("unexpected result: err=%v res=%+v", err, res)
		}
		if repo.ReceivedFilter.EntityType != "project" || repo.ReceivedFilter.ActorID != userID {
			t.Errorf("unexpected filter: %+v", repo.ReceivedFilter)
		}

		if _, err := srv.ListOrganizationActivities(ctx, service.ListActivitiesInput{
			OrganizationID: orgID,
			ActorID:        "bad-uuid",
		}); !errors.Is(err, service.ErrInvalidUserID) {
			t.Fatalf("expected ErrInvalidUserID, got %v", err)
		}
	})

	t.Run("ListProjectActivities and ListTaskActivities verify resource scope", func(t *testing.T) {
		repo := &FakeActivityRepository{
			Activities: []repository.OrganizationActivity{{Action: "task.created"}},
			Total:      1,
		}
		projReader := &FakeTaskProjectReader{Project: &repository.Project{}}
		taskReader := &FakeCommentTaskReader{Task: &repository.Task{}}
		srv := service.NewActivityService(repo, projReader, taskReader)

		res, err := srv.ListProjectActivities(ctx, orgID, projID, intPtr(10), intPtr(0))
		if err != nil || res.Total != 1 || repo.ReceivedProjID != projID {
			t.Fatalf("ListProjectActivities failed: err=%v res=%+v", err, res)
		}

		res, err = srv.ListTaskActivities(ctx, orgID, projID, taskID, intPtr(5), intPtr(0))
		if err != nil || res.Total != 1 || repo.ReceivedTaskID != taskID {
			t.Fatalf("ListTaskActivities failed: err=%v res=%+v", err, res)
		}

		projReader.Err = repository.ErrProjectNotFound
		if _, err := srv.ListProjectActivities(ctx, orgID, projID, nil, nil); !errors.Is(err, service.ErrProjectNotFound) {
			t.Fatalf("expected ErrProjectNotFound, got %v", err)
		}

		taskReader.Err = repository.ErrTaskNotFound
		if _, err := srv.ListTaskActivities(ctx, orgID, projID, taskID, nil, nil); !errors.Is(err, service.ErrTaskNotFound) {
			t.Fatalf("expected ErrTaskNotFound, got %v", err)
		}
	})
}

func TestServices_RecordActivityInTransaction(t *testing.T) {
	const (
		actorID = "44444444-4444-4444-4444-444444444444"
		orgID   = "11111111-1111-1111-1111-111111111111"
		projID  = "22222222-2222-2222-2222-222222222222"
		taskID  = "33333333-3333-3333-3333-333333333333"
	)

	ctx := auth.ContextWithUserID(context.Background(), actorID)

	t.Run("ProjectService records activity in transaction", func(t *testing.T) {
		txRunner := &FakeTxRunner{}
		actRepo := &FakeActivityRepository{}
		projRepo := &FakeProjectRepository{
			Project: &repository.Project{
				ID:             uuidVal(0x22),
				OrganizationID: uuidVal(0x11),
				Name:           "Alpha",
			},
		}
		srv := service.NewProjectService(projRepo).WithActivity(txRunner, actRepo)

		if _, err := srv.CreateProject(ctx, orgID, "Alpha", "desc"); err != nil {
			t.Fatal(err)
		}
		if txRunner.Calls != 1 || len(actRepo.Recorded) != 1 {
			t.Fatalf("expected 1 tx call and 1 activity, got tx=%d act=%d", txRunner.Calls, len(actRepo.Recorded))
		}
		if actRepo.Recorded[0].Action != "project.created" || actRepo.Recorded[0].ActorID.String() != actorID {
			t.Errorf("unexpected activity: %+v", actRepo.Recorded[0])
		}
	})

	t.Run("TaskService records task.completed and task.assigned", func(t *testing.T) {
		txRunner := &FakeTxRunner{}
		actRepo := &FakeActivityRepository{}
		taskRepo := &FakeTaskRepository{
			Task: &repository.Task{
				ID:             uuidVal(0x33),
				OrganizationID: uuidVal(0x11),
				ProjectID:      uuidVal(0x22),
				Title:          "Finish API",
				Status:         "completed",
				Priority:       "urgent",
				AssigneeID:     pgtype.UUID{Bytes: [16]byte{0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44, 0x44}, Valid: true},
			},
		}
		srv := service.NewTaskService(
			taskRepo,
			&FakeTaskProjectReader{Project: &repository.Project{}},
			&FakeTaskOrgReader{Role: "member"},
		).WithActivity(txRunner, actRepo)

		if _, err := srv.UpdateTaskStatus(ctx, orgID, projID, taskID, "completed"); err != nil {
			t.Fatal(err)
		}
		if len(actRepo.Recorded) != 1 || actRepo.Recorded[0].Action != "task.completed" {
			t.Fatalf("expected task.completed activity, got %+v", actRepo.Recorded)
		}

		if _, err := srv.UpdateTaskAssignee(ctx, orgID, projID, taskID, service.Optional[string]{Set: true, Valid: true, Value: actorID}); err != nil {
			t.Fatal(err)
		}
		if len(actRepo.Recorded) != 2 || actRepo.Recorded[1].Action != "task.assigned" {
			t.Fatalf("expected task.assigned activity, got %+v", actRepo.Recorded)
		}
	})

	t.Run("Activity failure propagates error to abort transaction", func(t *testing.T) {
		txRunner := &FakeTxRunner{}
		errActivity := errors.New("audit log disk full")
		actRepo := &FakeActivityRepository{RecordErr: errActivity}
		commentRepo := &FakeCommentRepository{
			Comment: &repository.TaskComment{
				ID: uuidVal(0x66),
			},
		}
		srv := service.NewCommentService(
			commentRepo,
			&FakeCommentTaskReader{Task: &repository.Task{}},
			&FakeTaskOrgReader{},
		).WithActivity(txRunner, actRepo)

		_, err := srv.CreateComment(ctx, actorID, orgID, projID, taskID, "Hello")
		if !errors.Is(err, errActivity) {
			t.Fatalf("expected activity error to abort operation, got %v", err)
		}
		if txRunner.Calls != 1 {
			t.Errorf("expected transaction wrapper to run")
		}
	})
}

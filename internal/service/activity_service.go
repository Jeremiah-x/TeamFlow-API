package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	DefaultActivityLimit = 20
	MaxActivityLimit     = 100
)

type TxRunner interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type ActivityRecorder interface {
	RecordActivity(ctx context.Context, activity repository.OrganizationActivity) (*repository.OrganizationActivity, error)
}

type ActivityRepository interface {
	ActivityRecorder
	ListOrganizationActivities(ctx context.Context, filter repository.ActivityListFilter) ([]repository.OrganizationActivity, int, error)
	ListProjectActivities(ctx context.Context, organizationID, projectID string, limit, offset int) ([]repository.OrganizationActivity, int, error)
	ListTaskActivities(ctx context.Context, organizationID, taskID string, limit, offset int) ([]repository.OrganizationActivity, int, error)
}

type ActivityProjectReader interface {
	GetProjectByID(ctx context.Context, organizationID, projectID string) (*repository.Project, error)
}

type ActivityTaskReader interface {
	GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
}

type ListActivitiesInput struct {
	OrganizationID string
	EntityType     string
	ActorID        string
	Action         string
	Limit          *int
	Offset         *int
}

type ActivityListResult struct {
	Activities []repository.OrganizationActivity
	Limit      int
	Offset     int
	Total      int
}

type ActivityService struct {
	activityRepo ActivityRepository
	projectRepo  ActivityProjectReader
	taskRepo     ActivityTaskReader
}

func NewActivityService(
	activityRepo ActivityRepository,
	projectRepo ActivityProjectReader,
	taskRepo ActivityTaskReader,
) *ActivityService {
	return &ActivityService{
		activityRepo: activityRepo,
		projectRepo:  projectRepo,
		taskRepo:     taskRepo,
	}
}

func parsePagination(limitPtr, offsetPtr *int, defaultLimit, maxLimit int) (int, int, error) {
	limit := defaultLimit
	if limitPtr != nil {
		if *limitPtr <= 0 || *limitPtr > maxLimit {
			return 0, 0, ErrInvalidPagination
		}
		limit = *limitPtr
	}

	offset := 0
	if offsetPtr != nil {
		if *offsetPtr < 0 {
			return 0, 0, ErrInvalidPagination
		}
		offset = *offsetPtr
	}

	return limit, offset, nil
}

func (s *ActivityService) ListOrganizationActivities(
	ctx context.Context,
	input ListActivitiesInput,
) (*ActivityListResult, error) {
	orgUUID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	actorIDStr := strings.TrimSpace(input.ActorID)
	if actorIDStr != "" {
		actorUUID, err := parseUUIDString(actorIDStr, ErrInvalidUserID)
		if err != nil {
			return nil, err
		}
		actorIDStr = actorUUID.String()
	}

	limit, offset, err := parsePagination(input.Limit, input.Offset, DefaultActivityLimit, MaxActivityLimit)
	if err != nil {
		return nil, err
	}

	activities, total, err := s.activityRepo.ListOrganizationActivities(ctx, repository.ActivityListFilter{
		OrganizationID: orgUUID.String(),
		EntityType:     strings.TrimSpace(input.EntityType),
		ActorID:        actorIDStr,
		Action:         strings.TrimSpace(input.Action),
		Limit:          limit,
		Offset:         offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list organization activities: %w", err)
	}

	return &ActivityListResult{
		Activities: activities,
		Limit:      limit,
		Offset:     offset,
		Total:      total,
	}, nil
}

func (s *ActivityService) ListProjectActivities(
	ctx context.Context,
	organizationID, projectID string,
	limitPtr, offsetPtr *int,
) (*ActivityListResult, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	projUUID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return nil, err
	}

	limit, offset, err := parsePagination(limitPtr, offsetPtr, DefaultActivityLimit, MaxActivityLimit)
	if err != nil {
		return nil, err
	}

	if _, err := s.projectRepo.GetProjectByID(ctx, orgUUID.String(), projUUID.String()); err != nil {
		if errors.Is(err, repository.ErrProjectNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, fmt.Errorf("verify project for activity list: %w", err)
	}

	activities, total, err := s.activityRepo.ListProjectActivities(ctx, orgUUID.String(), projUUID.String(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list project activities: %w", err)
	}

	return &ActivityListResult{
		Activities: activities,
		Limit:      limit,
		Offset:     offset,
		Total:      total,
	}, nil
}

func (s *ActivityService) ListTaskActivities(
	ctx context.Context,
	organizationID, projectID, taskID string,
	limitPtr, offsetPtr *int,
) (*ActivityListResult, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	projUUID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return nil, err
	}

	taskUUID, err := parseUUIDString(taskID, ErrInvalidTaskID)
	if err != nil {
		return nil, err
	}

	limit, offset, err := parsePagination(limitPtr, offsetPtr, DefaultActivityLimit, MaxActivityLimit)
	if err != nil {
		return nil, err
	}

	if _, err := s.taskRepo.GetTaskByID(ctx, orgUUID.String(), projUUID.String(), taskUUID.String()); err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, fmt.Errorf("verify task for activity list: %w", err)
	}

	activities, total, err := s.activityRepo.ListTaskActivities(ctx, orgUUID.String(), taskUUID.String(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list task activities: %w", err)
	}

	return &ActivityListResult{
		Activities: activities,
		Limit:      limit,
		Offset:     offset,
		Total:      total,
	}, nil
}

func runInTx(ctx context.Context, txRunner TxRunner, fn func(ctx context.Context) error) error {
	if txRunner != nil {
		return txRunner.RunInTx(ctx, fn)
	}
	return fn(ctx)
}

func recordActivity(
	ctx context.Context,
	recorder ActivityRecorder,
	organizationID pgtype.UUID,
	actorIDStr string,
	entityType string,
	entityID pgtype.UUID,
	action string,
	metadata map[string]any,
) error {
	if recorder == nil {
		return nil
	}

	if strings.TrimSpace(actorIDStr) == "" {
		if ctxActor, ok := auth.GetUserID(ctx); ok {
			actorIDStr = ctxActor
		}
	}

	var actorUUID pgtype.UUID
	if strings.TrimSpace(actorIDStr) != "" {
		parsed, err := parseUUIDString(actorIDStr, ErrInvalidUserID)
		if err != nil {
			return err
		}
		actorUUID = parsed
	}

	var metaBytes []byte
	if len(metadata) > 0 {
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return fmt.Errorf("marshal activity metadata: %w", err)
		}
		metaBytes = encoded
	} else {
		metaBytes = []byte("{}")
	}

	if _, err := recorder.RecordActivity(ctx, repository.OrganizationActivity{
		OrganizationID: organizationID,
		ActorID:        actorUUID,
		EntityType:     entityType,
		EntityID:       entityID,
		Action:         action,
		Metadata:       metaBytes,
	}); err != nil {
		return fmt.Errorf("record %s activity: %w", action, err)
	}

	return nil
}

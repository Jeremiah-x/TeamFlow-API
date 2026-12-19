package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	DefaultCommentLimit = 20
	MaxCommentLimit     = 100
)

var (
	ErrInvalidCommentID      = errors.New("invalid comment ID")
	ErrInvalidCommentContent = errors.New("comment content is required")
	ErrCommentNotFound       = errors.New("comment not found")
)

type CommentRepository interface {
	CreateComment(ctx context.Context, comment repository.TaskComment) (*repository.TaskComment, error)
	GetCommentByID(ctx context.Context, organizationID, taskID, commentID string) (*repository.TaskComment, error)
	ListComments(ctx context.Context, organizationID, taskID string, limit, offset int) ([]repository.TaskComment, int, error)
	UpdateComment(ctx context.Context, organizationID, taskID, commentID, content string) (*repository.TaskComment, error)
	DeleteComment(ctx context.Context, organizationID, taskID, commentID string) error
}

type CommentTaskReader interface {
	GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error)
}

type CommentOrgReader interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type CommentListResult struct {
	Comments []repository.TaskComment
	Limit    int
	Offset   int
	Total    int
}

type CommentService struct {
	commentRepo      CommentRepository
	taskReader       CommentTaskReader
	orgReader        CommentOrgReader
	txRunner         TxRunner
	activityRecorder ActivityRecorder
}

func NewCommentService(
	commentRepo CommentRepository,
	taskReader CommentTaskReader,
	orgReader CommentOrgReader,
) *CommentService {
	return &CommentService{
		commentRepo: commentRepo,
		taskReader:  taskReader,
		orgReader:   orgReader,
	}
}

func (s *CommentService) WithActivity(txRunner TxRunner, recorder ActivityRecorder) *CommentService {
	s.txRunner = txRunner
	s.activityRecorder = recorder
	return s
}

func (s *CommentService) verifyTaskScope(ctx context.Context, organizationID, projectID, taskID string) error {
	if _, err := s.taskReader.GetTaskByID(ctx, organizationID, projectID, taskID); err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return ErrTaskNotFound
		}
		return fmt.Errorf("verify task scope: %w", err)
	}
	return nil
}

func (s *CommentService) authorizeAuthorOrAdmin(
	ctx context.Context,
	actorUserID, organizationID string,
	comment *repository.TaskComment,
) error {
	if comment.UserID.String() == actorUserID {
		return nil
	}

	role, err := s.orgReader.GetMemberRole(ctx, actorUserID, organizationID)
	if err != nil {
		if errors.Is(err, repository.ErrMembershipNotFound) {
			return ErrMembershipNotFound
		}
		return fmt.Errorf("check organization role: %w", err)
	}
	if role != "admin" {
		return ErrInsufficientPermissions
	}

	return nil
}

func (s *CommentService) CreateComment(
	ctx context.Context,
	actorUserID, organizationID, projectID, taskID, content string,
) (*repository.TaskComment, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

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

	content = strings.TrimSpace(content)
	if content == "" {
		return nil, ErrInvalidCommentContent
	}

	if err := s.verifyTaskScope(ctx, orgUUID.String(), projUUID.String(), taskUUID.String()); err != nil {
		return nil, err
	}

	var created *repository.TaskComment
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		created, err = s.commentRepo.CreateComment(txCtx, repository.TaskComment{
			OrganizationID: orgUUID,
			TaskID:         taskUUID,
			UserID:         actorUUID,
			Content:        content,
		})
		if err != nil {
			return fmt.Errorf("create comment: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "comment", created.ID, "comment.added", map[string]any{
			"project_id": projUUID.String(),
			"task_id":    taskUUID.String(),
		})
	})
	if err != nil {
		return nil, err
	}

	return created, nil
}

func (s *CommentService) ListComments(
	ctx context.Context,
	organizationID, projectID, taskID string,
	limitPtr, offsetPtr *int,
) (*CommentListResult, error) {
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

	limit := DefaultCommentLimit
	if limitPtr != nil {
		if *limitPtr <= 0 || *limitPtr > MaxCommentLimit {
			return nil, ErrInvalidPagination
		}
		limit = *limitPtr
	}

	offset := 0
	if offsetPtr != nil {
		if *offsetPtr < 0 {
			return nil, ErrInvalidPagination
		}
		offset = *offsetPtr
	}

	if err := s.verifyTaskScope(ctx, orgUUID.String(), projUUID.String(), taskUUID.String()); err != nil {
		return nil, err
	}

	comments, total, err := s.commentRepo.ListComments(ctx, orgUUID.String(), taskUUID.String(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}

	return &CommentListResult{
		Comments: comments,
		Limit:    limit,
		Offset:   offset,
		Total:    total,
	}, nil
}

func (s *CommentService) UpdateComment(
	ctx context.Context,
	actorUserID, organizationID, projectID, taskID, commentID, content string,
) (*repository.TaskComment, error) {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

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

	commentUUID, err := parseUUIDString(commentID, ErrInvalidCommentID)
	if err != nil {
		return nil, err
	}

	content = strings.TrimSpace(content)
	if content == "" {
		return nil, ErrInvalidCommentContent
	}

	if err := s.verifyTaskScope(ctx, orgUUID.String(), projUUID.String(), taskUUID.String()); err != nil {
		return nil, err
	}

	existing, err := s.commentRepo.GetCommentByID(ctx, orgUUID.String(), taskUUID.String(), commentUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrCommentNotFound) {
			return nil, ErrCommentNotFound
		}
		return nil, fmt.Errorf("fetch comment for update: %w", err)
	}

	if err := s.authorizeAuthorOrAdmin(ctx, actorUUID.String(), orgUUID.String(), existing); err != nil {
		return nil, err
	}

	var updated *repository.TaskComment
	err = runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		var err error
		updated, err = s.commentRepo.UpdateComment(txCtx, orgUUID.String(), taskUUID.String(), commentUUID.String(), content)
		if err != nil {
			if errors.Is(err, repository.ErrCommentNotFound) {
				return ErrCommentNotFound
			}
			return fmt.Errorf("update comment: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "comment", updated.ID, "comment.updated", map[string]any{
			"project_id": projUUID.String(),
			"task_id":    taskUUID.String(),
		})
	})
	if err != nil {
		return nil, err
	}

	return updated, nil
}

func (s *CommentService) DeleteComment(
	ctx context.Context,
	actorUserID, organizationID, projectID, taskID, commentID string,
) error {
	actorUUID, err := parseUUIDString(actorUserID, ErrInvalidUserID)
	if err != nil {
		return err
	}

	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return err
	}

	projUUID, err := parseUUIDString(projectID, ErrInvalidProjectID)
	if err != nil {
		return err
	}

	taskUUID, err := parseUUIDString(taskID, ErrInvalidTaskID)
	if err != nil {
		return err
	}

	commentUUID, err := parseUUIDString(commentID, ErrInvalidCommentID)
	if err != nil {
		return err
	}

	if err := s.verifyTaskScope(ctx, orgUUID.String(), projUUID.String(), taskUUID.String()); err != nil {
		return err
	}

	existing, err := s.commentRepo.GetCommentByID(ctx, orgUUID.String(), taskUUID.String(), commentUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrCommentNotFound) {
			return ErrCommentNotFound
		}
		return fmt.Errorf("fetch comment for delete: %w", err)
	}

	if err := s.authorizeAuthorOrAdmin(ctx, actorUUID.String(), orgUUID.String(), existing); err != nil {
		return err
	}

	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if err := s.commentRepo.DeleteComment(txCtx, orgUUID.String(), taskUUID.String(), commentUUID.String()); err != nil {
			if errors.Is(err, repository.ErrCommentNotFound) {
				return ErrCommentNotFound
			}
			return fmt.Errorf("delete comment: %w", err)
		}

		return recordActivity(txCtx, s.activityRecorder, orgUUID, actorUUID.String(), "comment", commentUUID, "comment.deleted", map[string]any{
			"project_id": projUUID.String(),
			"task_id":    taskUUID.String(),
		})
	})
}

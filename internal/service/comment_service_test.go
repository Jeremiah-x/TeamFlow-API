package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type FakeCommentRepository struct {
	Comment        *repository.TaskComment
	Comments       []repository.TaskComment
	Total          int
	Err            error
	CreateCalls    int
	GetCalls       int
	ListCalls      int
	UpdateCalls    int
	DeleteCalls    int
	CreatedComment repository.TaskComment
	UpdatedContent string
}

func (f *FakeCommentRepository) CreateComment(ctx context.Context, comment repository.TaskComment) (*repository.TaskComment, error) {
	f.CreateCalls++
	f.CreatedComment = comment
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Comment != nil {
		return f.Comment, nil
	}
	return &comment, nil
}

func (f *FakeCommentRepository) GetCommentByID(ctx context.Context, organizationID, taskID, commentID string) (*repository.TaskComment, error) {
	f.GetCalls++
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Comment, nil
}

func (f *FakeCommentRepository) ListComments(ctx context.Context, organizationID, taskID string, limit, offset int) ([]repository.TaskComment, int, error) {
	f.ListCalls++
	if f.Err != nil {
		return nil, 0, f.Err
	}
	return f.Comments, f.Total, nil
}

func (f *FakeCommentRepository) UpdateComment(ctx context.Context, organizationID, taskID, commentID, content string) (*repository.TaskComment, error) {
	f.UpdateCalls++
	f.UpdatedContent = content
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Comment != nil {
		c := *f.Comment
		c.Content = content
		return &c, nil
	}
	return &repository.TaskComment{Content: content}, nil
}

func (f *FakeCommentRepository) DeleteComment(ctx context.Context, organizationID, taskID, commentID string) error {
	f.DeleteCalls++
	return f.Err
}

type FakeCommentTaskReader struct {
	Task *repository.Task
	Err  error
}

func (f *FakeCommentTaskReader) GetTaskByID(ctx context.Context, organizationID, projectID, taskID string) (*repository.Task, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Task, nil
}

func uuidVal(b byte) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b}, Valid: true}
}

func TestCommentService(t *testing.T) {
	ctx := context.Background()
	const (
		authorID  = "11111111-1111-1111-1111-111111111111"
		otherID   = "22222222-2222-2222-2222-222222222222"
		orgID     = "33333333-3333-3333-3333-333333333333"
		projID    = "44444444-4444-4444-4444-444444444444"
		taskID    = "55555555-5555-5555-5555-555555555555"
		commentID = "66666666-6666-6666-6666-666666666666"
	)

	t.Run("CreateComment validates content and task scope", func(t *testing.T) {
		repo := &FakeCommentRepository{}
		taskReader := &FakeCommentTaskReader{Task: &repository.Task{}}
		srv := service.NewCommentService(repo, taskReader, &FakeTaskOrgReader{})

		c, err := srv.CreateComment(ctx, authorID, orgID, projID, taskID, "  Ready for review  ")
		if err != nil || c.Content != "Ready for review" || repo.CreateCalls != 1 {
			t.Fatalf("CreateComment failed: err=%v c=%+v", err, c)
		}

		if _, err := srv.CreateComment(ctx, authorID, orgID, projID, taskID, "   "); !errors.Is(err, service.ErrInvalidCommentContent) {
			t.Fatalf("expected ErrInvalidCommentContent, got %v", err)
		}

		taskReader.Err = repository.ErrTaskNotFound
		if _, err := srv.CreateComment(ctx, authorID, orgID, projID, taskID, "Hello"); !errors.Is(err, service.ErrTaskNotFound) {
			t.Fatalf("expected ErrTaskNotFound, got %v", err)
		}
	})

	t.Run("ListComments applies pagination defaults and rejects invalid limits", func(t *testing.T) {
		repo := &FakeCommentRepository{
			Comments: []repository.TaskComment{{Content: "One"}},
			Total:    1,
		}
		taskReader := &FakeCommentTaskReader{Task: &repository.Task{}}
		srv := service.NewCommentService(repo, taskReader, &FakeTaskOrgReader{})

		res, err := srv.ListComments(ctx, orgID, projID, taskID, nil, nil)
		if err != nil || res.Limit != service.DefaultCommentLimit || res.Offset != 0 || res.Total != 1 {
			t.Fatalf("ListComments failed: err=%v res=%+v", err, res)
		}

		if _, err := srv.ListComments(ctx, orgID, projID, taskID, intPtr(101), nil); !errors.Is(err, service.ErrInvalidPagination) {
			t.Fatalf("expected ErrInvalidPagination, got %v", err)
		}
	})

	t.Run("UpdateComment and DeleteComment enforce author or admin authorization", func(t *testing.T) {
		comment := &repository.TaskComment{
			ID:      uuidVal(0x66),
			UserID:  uuidVal(0x11), // authorID
			Content: "Original",
		}
		repo := &FakeCommentRepository{Comment: comment}
		taskReader := &FakeCommentTaskReader{Task: &repository.Task{}}
		orgReader := &FakeTaskOrgReader{Role: "member"}
		srv := service.NewCommentService(repo, taskReader, orgReader)

		// Another member cannot edit or delete author's comment.
		if _, err := srv.UpdateComment(ctx, otherID, orgID, projID, taskID, commentID, "Hijack"); !errors.Is(err, service.ErrInsufficientPermissions) {
			t.Fatalf("expected ErrInsufficientPermissions for non-author member edit, got %v", err)
		}
		if err := srv.DeleteComment(ctx, otherID, orgID, projID, taskID, commentID); !errors.Is(err, service.ErrInsufficientPermissions) {
			t.Fatalf("expected ErrInsufficientPermissions for non-author member delete, got %v", err)
		}
		if repo.UpdateCalls != 0 || repo.DeleteCalls != 0 {
			t.Fatal("expected repo update/delete not to be called on unauthorized actor")
		}

		// Author can edit and delete their own comment.
		updated, err := srv.UpdateComment(ctx, authorID, orgID, projID, taskID, commentID, "Edited")
		if err != nil || updated.Content != "Edited" || repo.UpdateCalls != 1 {
			t.Fatalf("expected author update to succeed, got err=%v", err)
		}
		if err := srv.DeleteComment(ctx, authorID, orgID, projID, taskID, commentID); err != nil || repo.DeleteCalls != 1 {
			t.Fatalf("expected author delete to succeed, got err=%v", err)
		}

		// Admin can edit and delete any user's comment.
		orgReader.Role = "admin"
		if _, err := srv.UpdateComment(ctx, otherID, orgID, projID, taskID, commentID, "Moderated"); err != nil || repo.UpdateCalls != 2 {
			t.Fatalf("expected admin update to succeed, got err=%v", err)
		}
		if err := srv.DeleteComment(ctx, otherID, orgID, projID, taskID, commentID); err != nil || repo.DeleteCalls != 2 {
			t.Fatalf("expected admin delete to succeed, got err=%v", err)
		}
	})
}

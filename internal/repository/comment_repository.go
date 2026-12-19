package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

var ErrCommentNotFound = errors.New("comment not found")

type CommentRepository struct {
	pool *pgxpool.Pool
}

func NewCommentRepository(pool *pgxpool.Pool) *CommentRepository {
	return &CommentRepository{
		pool: pool,
	}
}

func scanComment(row pgx.Row) (*TaskComment, error) {
	var c TaskComment
	err := row.Scan(
		&c.ID,
		&c.OrganizationID,
		&c.TaskID,
		&c.UserID,
		&c.AuthorName,
		&c.Content,
		&c.CreatedAt,
		&c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CreateComment inserts a comment on a task scoped to an organization.
func (r *CommentRepository) CreateComment(ctx context.Context, comment TaskComment) (*TaskComment, error) {
	const query = `
		WITH inserted AS (
			INSERT INTO task_comments (organization_id, task_id, user_id, content)
			VALUES ($1, $2, $3, $4)
			RETURNING id, organization_id, task_id, user_id, content, created_at, updated_at
		)
		SELECT
			i.id,
			i.organization_id,
			i.task_id,
			i.user_id,
			u.full_name,
			i.content,
			i.created_at,
			i.updated_at
		FROM inserted i
		INNER JOIN users u ON u.id = i.user_id
	`

	created, err := scanComment(database.Conn(ctx, r.pool).QueryRow(
		ctx,
		query,
		comment.OrganizationID,
		comment.TaskID,
		comment.UserID,
		comment.Content,
	))
	if err != nil {
		return nil, fmt.Errorf("create comment: %w", err)
	}

	return created, nil
}

// GetCommentByID retrieves a single comment scoped by organization and task ID.
func (r *CommentRepository) GetCommentByID(
	ctx context.Context,
	organizationID, taskID, commentID string,
) (*TaskComment, error) {
	const query = `
		SELECT
			c.id,
			c.organization_id,
			c.task_id,
			c.user_id,
			u.full_name,
			c.content,
			c.created_at,
			c.updated_at
		FROM task_comments c
		INNER JOIN users u ON u.id = c.user_id
		WHERE c.organization_id = $1
		  AND c.task_id = $2
		  AND c.id = $3
	`

	comment, err := scanComment(database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID, taskID, commentID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCommentNotFound
		}
		return nil, fmt.Errorf("get comment by id: %w", err)
	}

	return comment, nil
}

// ListComments returns paginated comments for a task in chronological order.
func (r *CommentRepository) ListComments(
	ctx context.Context,
	organizationID, taskID string,
	limit, offset int,
) ([]TaskComment, int, error) {
	const countQuery = `
		SELECT COUNT(*)
		FROM task_comments
		WHERE organization_id = $1
		  AND task_id = $2
	`

	var total int
	if err := database.Conn(ctx, r.pool).QueryRow(ctx, countQuery, organizationID, taskID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count task comments: %w", err)
	}

	if total == 0 {
		return make([]TaskComment, 0), 0, nil
	}

	const listQuery = `
		SELECT
			c.id,
			c.organization_id,
			c.task_id,
			c.user_id,
			u.full_name,
			c.content,
			c.created_at,
			c.updated_at
		FROM task_comments c
		INNER JOIN users u ON u.id = c.user_id
		WHERE c.organization_id = $1
		  AND c.task_id = $2
		ORDER BY c.created_at ASC, c.id ASC
		LIMIT $3 OFFSET $4
	`

	rows, err := database.Conn(ctx, r.pool).Query(ctx, listQuery, organizationID, taskID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list task comments: %w", err)
	}
	defer rows.Close()

	comments := make([]TaskComment, 0)
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan task comment: %w", err)
		}
		comments = append(comments, *c)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate task comments: %w", err)
	}

	return comments, total, nil
}

// UpdateComment updates a comment's content scoped by organization and task ID.
func (r *CommentRepository) UpdateComment(
	ctx context.Context,
	organizationID, taskID, commentID, content string,
) (*TaskComment, error) {
	const query = `
		WITH updated AS (
			UPDATE task_comments
			SET content = $4
			WHERE organization_id = $1
			  AND task_id = $2
			  AND id = $3
			RETURNING id, organization_id, task_id, user_id, content, created_at, updated_at
		)
		SELECT
			up.id,
			up.organization_id,
			up.task_id,
			up.user_id,
			u.full_name,
			up.content,
			up.created_at,
			up.updated_at
		FROM updated up
		INNER JOIN users u ON u.id = up.user_id
	`

	updated, err := scanComment(database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID, taskID, commentID, content))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCommentNotFound
		}
		return nil, fmt.Errorf("update task comment: %w", err)
	}

	return updated, nil
}

// DeleteComment removes a comment scoped by organization and task ID.
func (r *CommentRepository) DeleteComment(
	ctx context.Context,
	organizationID, taskID, commentID string,
) error {
	const query = `
		DELETE FROM task_comments
		WHERE organization_id = $1
		  AND task_id = $2
		  AND id = $3
	`

	result, err := database.Conn(ctx, r.pool).Exec(ctx, query, organizationID, taskID, commentID)
	if err != nil {
		return fmt.Errorf("delete task comment: %w", err)
	}

	if result.RowsAffected() == 0 {
		return ErrCommentNotFound
	}

	return nil
}

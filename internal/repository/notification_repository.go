package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

var ErrNotificationNotFound = errors.New("notification not found")

type NotificationRepository struct {
	pool *pgxpool.Pool
}

func NewNotificationRepository(pool *pgxpool.Pool) *NotificationRepository {
	return &NotificationRepository{pool: pool}
}

func scanNotification(row pgx.Row) (*Notification, error) {
	var n Notification
	err := row.Scan(
		&n.ID,
		&n.OrganizationID,
		&n.UserID,
		&n.SourceEventID,
		&n.Type,
		&n.Title,
		&n.Body,
		&n.Data,
		&n.ReadAt,
		&n.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// CreateNotification inserts a notification idempotently keyed on (source_event_id, user_id) when source_event_id is set.
func (r *NotificationRepository) CreateNotification(ctx context.Context, notif Notification) (*Notification, error) {
	data := notif.Data
	if len(data) == 0 {
		data = []byte("{}")
	}

	const insertQuery = `
		INSERT INTO notifications (
			organization_id,
			user_id,
			source_event_id,
			type,
			title,
			body,
			data
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		ON CONFLICT (source_event_id, user_id) WHERE source_event_id IS NOT NULL DO NOTHING
		RETURNING
			id, organization_id, user_id, source_event_id,
			type, title, body, data, read_at, created_at
	`

	db := database.Conn(ctx, r.pool)
	created, err := scanNotification(db.QueryRow(
		ctx,
		insertQuery,
		notif.OrganizationID,
		notif.UserID,
		notif.SourceEventID,
		notif.Type,
		notif.Title,
		notif.Body,
		string(data),
	))
	if err == nil {
		return created, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("create notification: %w", err)
	}

	// ON CONFLICT DO NOTHING returns no rows when the duplicate already exists; return the existing record cleanly.
	const existingQuery = `
		SELECT
			id, organization_id, user_id, source_event_id,
			type, title, body, data, read_at, created_at
		FROM notifications
		WHERE source_event_id = $1 AND user_id = $2
	`
	existing, err := scanNotification(db.QueryRow(ctx, existingQuery, notif.SourceEventID, notif.UserID))
	if err != nil {
		return nil, fmt.Errorf("load existing notification after conflict: %w", err)
	}
	return existing, nil
}

// ListUserNotifications returns paginated notifications belonging solely to the specified user in the organization.
func (r *NotificationRepository) ListUserNotifications(
	ctx context.Context,
	filter NotificationListFilter,
) ([]Notification, int, error) {
	whereClause := "organization_id = $1 AND user_id = $2"
	if filter.UnreadOnly {
		whereClause += " AND read_at IS NULL"
	}

	db := database.Conn(ctx, r.pool)

	countQuery := "SELECT COUNT(*) FROM notifications WHERE " + whereClause
	var total int
	if err := db.QueryRow(ctx, countQuery, filter.OrganizationID, filter.UserID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count notifications: %w", err)
	}

	listQuery := fmt.Sprintf(`
		SELECT
			id, organization_id, user_id, source_event_id,
			type, title, body, data, read_at, created_at
		FROM notifications
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $3 OFFSET $4
	`, whereClause)

	rows, err := db.Query(ctx, listQuery, filter.OrganizationID, filter.UserID, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	items := make([]Notification, 0)
	for rows.Next() {
		item, err := scanNotification(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan notification: %w", err)
		}
		items = append(items, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate notifications: %w", err)
	}

	return items, total, nil
}

// MarkNotificationRead marks a user's notification as read inside their organization.
func (r *NotificationRepository) MarkNotificationRead(
	ctx context.Context,
	organizationID, userID, notificationID string,
) (*Notification, error) {
	const query = `
		UPDATE notifications
		SET read_at = COALESCE(read_at, NOW())
		WHERE id = $1
		  AND organization_id = $2
		  AND user_id = $3
		RETURNING
			id, organization_id, user_id, source_event_id,
			type, title, body, data, read_at, created_at
	`

	db := database.Conn(ctx, r.pool)
	updated, err := scanNotification(db.QueryRow(ctx, query, notificationID, organizationID, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotificationNotFound
		}
		return nil, fmt.Errorf("mark notification read: %w", err)
	}

	return updated, nil
}

package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

type ActivityListFilter struct {
	OrganizationID string
	EntityType     string
	ActorID        string
	Action         string
	Limit          int
	Offset         int
}

type ActivityRepository struct {
	pool *pgxpool.Pool
}

func NewActivityRepository(pool *pgxpool.Pool) *ActivityRepository {
	return &ActivityRepository{
		pool: pool,
	}
}

func scanActivity(row pgx.Row) (*OrganizationActivity, error) {
	var a OrganizationActivity
	err := row.Scan(
		&a.ID,
		&a.OrganizationID,
		&a.ActorID,
		&a.ActorName,
		&a.EntityType,
		&a.EntityID,
		&a.Action,
		&a.Metadata,
		&a.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// RecordActivity inserts an audit log activity entry using the active transaction in ctx if present.
func (r *ActivityRepository) RecordActivity(
	ctx context.Context,
	activity OrganizationActivity,
) (*OrganizationActivity, error) {
	metadata := activity.Metadata
	if len(metadata) == 0 {
		metadata = []byte("{}")
	}

	const query = `
		WITH inserted AS (
			INSERT INTO organization_activities (
				organization_id,
				actor_id,
				entity_type,
				entity_id,
				action,
				metadata
			)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb)
			RETURNING id, organization_id, actor_id, entity_type, entity_id, action, metadata, created_at
		)
		SELECT
			i.id,
			i.organization_id,
			i.actor_id,
			COALESCE(u.full_name, ''),
			i.entity_type,
			i.entity_id,
			i.action,
			i.metadata,
			i.created_at
		FROM inserted i
		LEFT JOIN users u ON u.id = i.actor_id
	`

	created, err := scanActivity(database.Conn(ctx, r.pool).QueryRow(
		ctx,
		query,
		activity.OrganizationID,
		activity.ActorID,
		activity.EntityType,
		activity.EntityID,
		activity.Action,
		string(metadata),
	))
	if err != nil {
		return nil, fmt.Errorf("record activity: %w", err)
	}

	return created, nil
}

func (r *ActivityRepository) queryActivities(
	ctx context.Context,
	conditions []string,
	args []any,
	limit, offset int,
) ([]OrganizationActivity, int, error) {
	whereClause := strings.Join(conditions, " AND ")

	countQuery := "SELECT COUNT(*) FROM organization_activities a WHERE " + whereClause

	var total int
	if err := database.Conn(ctx, r.pool).QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count organization activities: %w", err)
	}

	if total == 0 {
		return make([]OrganizationActivity, 0), 0, nil
	}

	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	listArgs := append(args, limit, offset)

	listQuery := fmt.Sprintf(`
		SELECT
			a.id,
			a.organization_id,
			a.actor_id,
			COALESCE(u.full_name, ''),
			a.entity_type,
			a.entity_id,
			a.action,
			a.metadata,
			a.created_at
		FROM organization_activities a
		LEFT JOIN users u ON u.id = a.actor_id
		WHERE %s
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, limitPos, offsetPos)

	rows, err := database.Conn(ctx, r.pool).Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list organization activities: %w", err)
	}
	defer rows.Close()

	activities := make([]OrganizationActivity, 0)
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan organization activity: %w", err)
		}
		activities = append(activities, *a)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate organization activities: %w", err)
	}

	return activities, total, nil
}

// ListOrganizationActivities returns paginated organization activities with optional filters.
func (r *ActivityRepository) ListOrganizationActivities(
	ctx context.Context,
	filter ActivityListFilter,
) ([]OrganizationActivity, int, error) {
	conditions := []string{"a.organization_id = $1"}
	args := []any{filter.OrganizationID}

	if filter.EntityType != "" {
		args = append(args, filter.EntityType)
		conditions = append(conditions, fmt.Sprintf("a.entity_type = $%d", len(args)))
	}

	if filter.ActorID != "" {
		args = append(args, filter.ActorID)
		conditions = append(conditions, fmt.Sprintf("a.actor_id = $%d", len(args)))
	}

	if filter.Action != "" {
		args = append(args, filter.Action)
		conditions = append(conditions, fmt.Sprintf("a.action = $%d", len(args)))
	}

	return r.queryActivities(ctx, conditions, args, filter.Limit, filter.Offset)
}

// ListProjectActivities returns activities associated with a project and its tasks.
func (r *ActivityRepository) ListProjectActivities(
	ctx context.Context,
	organizationID, projectID string,
	limit, offset int,
) ([]OrganizationActivity, int, error) {
	conditions := []string{
		"a.organization_id = $1",
		"((a.entity_type = 'project' AND a.entity_id = $2::uuid) OR a.metadata->>'project_id' = $3)",
	}
	args := []any{organizationID, projectID, projectID}

	return r.queryActivities(ctx, conditions, args, limit, offset)
}

// ListTaskActivities returns activities associated with a task and its comments.
func (r *ActivityRepository) ListTaskActivities(
	ctx context.Context,
	organizationID, taskID string,
	limit, offset int,
) ([]OrganizationActivity, int, error) {
	conditions := []string{
		"a.organization_id = $1",
		"((a.entity_type = 'task' AND a.entity_id = $2::uuid) OR a.metadata->>'task_id' = $3)",
	}
	args := []any{organizationID, taskID, taskID}

	return r.queryActivities(ctx, conditions, args, limit, offset)
}

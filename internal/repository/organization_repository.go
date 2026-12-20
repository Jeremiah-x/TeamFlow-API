package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

type OrganizationRepository struct {
	pool *pgxpool.Pool
}

func NewOrganizationRepository(pool *pgxpool.Pool) *OrganizationRepository {
	return &OrganizationRepository{
		pool: pool,
	}
}

var (
	ErrInsufficientPermissions  = errors.New("user does not have the required permission")
	ErrMembershipNotFound       = errors.New("user membership not found")
	ErrNoOrganizationIDProvided = errors.New("Organization ID is required")
	ErrOrganizationNotFound     = errors.New("organization not found")
	ErrLastAdmin                = errors.New("cannot remove or demote the last organization administrator")
)

func (r *OrganizationRepository) GetMemberRole(ctx context.Context, userID, organizationID string) (string, error) {
	query := `
	SELECT role FROM organization_members WHERE user_id = $1 AND organization_id = $2
	`

	var role string

	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, userID, organizationID).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrMembershipNotFound
		}

		return "", fmt.Errorf("error getting member role: %w", err)
	}

	return role, nil
}

// CreateOrganizationWithAdmin creates an organization and adds the creator as admin in a single transaction.
func (r *OrganizationRepository) CreateOrganizationWithAdmin(
	ctx context.Context,
	org Organization,
	creatorUserID string,
) (*Organization, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin create organization tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const createOrgQuery = `
		INSERT INTO organizations (organization_name, slug)
		VALUES ($1, $2)
		RETURNING id, organization_name, slug, created_at, updated_at
	`

	var created Organization
	if err := tx.QueryRow(ctx, createOrgQuery, org.Name, org.Slug).Scan(
		&created.ID,
		&created.Name,
		&created.Slug,
		&created.CreatedAt,
		&created.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert organization: %w", err)
	}

	const addAdminQuery = `
		INSERT INTO organization_members (organization_id, user_id, role)
		VALUES ($1, $2, 'admin')
	`

	if _, err := tx.Exec(ctx, addAdminQuery, created.ID, creatorUserID); err != nil {
		return nil, fmt.Errorf("insert organization admin member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit create organization tx: %w", err)
	}

	return &created, nil
}

// ListUserOrganizations returns all organizations the specified user belongs to.
func (r *OrganizationRepository) ListUserOrganizations(ctx context.Context, userID string) ([]Organization, error) {
	const query = `
		SELECT o.id, o.organization_name, o.slug, o.created_at, o.updated_at
		FROM organizations o
		INNER JOIN organization_members m ON m.organization_id = o.id
		WHERE m.user_id = $1
		ORDER BY o.created_at DESC, o.id DESC
	`

	rows, err := database.Conn(ctx, r.pool).Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list user organizations: %w", err)
	}
	defer rows.Close()

	orgs := make([]Organization, 0)
	for rows.Next() {
		var org Organization
		if err := rows.Scan(&org.ID, &org.Name, &org.Slug, &org.CreatedAt, &org.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan organization: %w", err)
		}
		orgs = append(orgs, org)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizations: %w", err)
	}

	return orgs, nil
}

// GetOrganizationByID retrieves an organization by ID.
func (r *OrganizationRepository) GetOrganizationByID(ctx context.Context, organizationID string) (*Organization, error) {
	const query = `
		SELECT id, organization_name, slug, created_at, updated_at
		FROM organizations
		WHERE id = $1
	`

	var org Organization
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID).Scan(
		&org.ID,
		&org.Name,
		&org.Slug,
		&org.CreatedAt,
		&org.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrganizationNotFound
		}
		return nil, fmt.Errorf("get organization by id: %w", err)
	}

	return &org, nil
}

// UpdateOrganization updates an organization's name and optionally its slug.
func (r *OrganizationRepository) UpdateOrganization(
	ctx context.Context,
	organizationID, name string,
	slugSet bool,
	slug string,
) (*Organization, error) {
	const query = `
		UPDATE organizations
		SET organization_name = $1,
		    slug = CASE WHEN $2::boolean THEN $3 ELSE slug END
		WHERE id = $4
		RETURNING id, organization_name, slug, created_at, updated_at
	`

	var org Organization
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, name, slugSet, slug, organizationID).Scan(
		&org.ID,
		&org.Name,
		&org.Slug,
		&org.CreatedAt,
		&org.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrganizationNotFound
		}
		return nil, fmt.Errorf("update organization: %w", err)
	}

	return &org, nil
}

// DeleteOrganization deletes an organization by ID.
func (r *OrganizationRepository) DeleteOrganization(ctx context.Context, organizationID string) error {
	const query = `DELETE FROM organizations WHERE id = $1`

	result, err := database.Conn(ctx, r.pool).Exec(ctx, query, organizationID)
	if err != nil {
		return fmt.Errorf("delete organization: %w", err)
	}

	if result.RowsAffected() == 0 {
		return ErrOrganizationNotFound
	}

	return nil
}

// ListMembers returns all members of the organization along with public user details.
func (r *OrganizationRepository) ListMembers(ctx context.Context, organizationID string) ([]OrganizationMember, error) {
	const query = `
		SELECT m.organization_id, m.user_id, u.email, u.full_name, m.role, m.joined_at
		FROM organization_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		ORDER BY m.joined_at ASC, m.user_id ASC
	`

	rows, err := database.Conn(ctx, r.pool).Query(ctx, query, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list organization members: %w", err)
	}
	defer rows.Close()

	members := make([]OrganizationMember, 0)
	for rows.Next() {
		var member OrganizationMember
		if err := rows.Scan(
			&member.OrganizationID,
			&member.UserID,
			&member.Email,
			&member.FullName,
			&member.Role,
			&member.JoinedAt,
		); err != nil {
			return nil, fmt.Errorf("scan organization member: %w", err)
		}
		members = append(members, member)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organization members: %w", err)
	}

	return members, nil
}

// GetMember retrieves a single organization member with public user details.
func (r *OrganizationRepository) GetMember(ctx context.Context, organizationID, userID string) (*OrganizationMember, error) {
	const query = `
		SELECT m.organization_id, m.user_id, u.email, u.full_name, m.role, m.joined_at
		FROM organization_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		  AND m.user_id = $2
	`

	var member OrganizationMember
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID, userID).Scan(
		&member.OrganizationID,
		&member.UserID,
		&member.Email,
		&member.FullName,
		&member.Role,
		&member.JoinedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrMembershipNotFound
		}
		return nil, fmt.Errorf("get organization member: %w", err)
	}

	return &member, nil
}

// UpdateMemberRole updates a member's role transactionally while enforcing last-admin protection.
func (r *OrganizationRepository) UpdateMemberRole(
	ctx context.Context,
	organizationID, userID, role string,
) (*OrganizationMember, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin update member role tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var lockedOrgID string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, organizationID).Scan(&lockedOrgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrganizationNotFound
		}
		return nil, fmt.Errorf("lock organization: %w", err)
	}

	var currentRole string
	if err := tx.QueryRow(
		ctx,
		`SELECT role FROM organization_members WHERE organization_id = $1 AND user_id = $2`,
		organizationID,
		userID,
	).Scan(&currentRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrMembershipNotFound
		}
		return nil, fmt.Errorf("get current member role: %w", err)
	}

	if currentRole == "admin" && role != "admin" {
		var adminCount int
		if err := tx.QueryRow(
			ctx,
			`SELECT COUNT(*) FROM organization_members WHERE organization_id = $1 AND role = 'admin'`,
			organizationID,
		).Scan(&adminCount); err != nil {
			return nil, fmt.Errorf("count organization admins: %w", err)
		}
		if adminCount <= 1 {
			return nil, ErrLastAdmin
		}
	}

	if _, err := tx.Exec(
		ctx,
		`UPDATE organization_members SET role = $1 WHERE organization_id = $2 AND user_id = $3`,
		role,
		organizationID,
		userID,
	); err != nil {
		return nil, fmt.Errorf("update member role: %w", err)
	}

	const getUpdatedQuery = `
		SELECT m.organization_id, m.user_id, u.email, u.full_name, m.role, m.joined_at
		FROM organization_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		  AND m.user_id = $2
	`
	var updated OrganizationMember
	if err := tx.QueryRow(ctx, getUpdatedQuery, organizationID, userID).Scan(
		&updated.OrganizationID,
		&updated.UserID,
		&updated.Email,
		&updated.FullName,
		&updated.Role,
		&updated.JoinedAt,
	); err != nil {
		return nil, fmt.Errorf("fetch updated member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit update member role tx: %w", err)
	}

	return &updated, nil
}

// GetDashboardMetrics computes project, task, and team metrics for an organization in a single query.
func (r *OrganizationRepository) GetDashboardMetrics(
	ctx context.Context,
	organizationID string,
) (*OrganizationDashboardMetrics, error) {
	const query = `
		WITH project_stats AS (
			SELECT COUNT(*)::int AS total_projects
			FROM projects
			WHERE organization_id = $1
		),
		task_stats AS (
			SELECT
				COUNT(*)::int AS total_tasks,
				COUNT(*) FILTER (
					WHERE due_date IS NOT NULL
					  AND (due_date AT TIME ZONE 'UTC')::date < (NOW() AT TIME ZONE 'UTC')::date
					  AND status NOT IN ('completed', 'cancelled')
				)::int AS overdue_tasks,
				COUNT(*) FILTER (
					WHERE due_date IS NOT NULL
					  AND (due_date AT TIME ZONE 'UTC')::date = (NOW() AT TIME ZONE 'UTC')::date
				)::int AS due_today_tasks,
				COUNT(*) FILTER (WHERE status = 'todo')::int AS status_todo,
				COUNT(*) FILTER (WHERE status = 'in_progress')::int AS status_in_progress,
				COUNT(*) FILTER (WHERE status = 'in_review')::int AS status_in_review,
				COUNT(*) FILTER (WHERE status = 'completed')::int AS status_completed,
				COUNT(*) FILTER (WHERE status = 'cancelled')::int AS status_cancelled,
				COUNT(*) FILTER (WHERE priority = 'low')::int AS priority_low,
				COUNT(*) FILTER (WHERE priority = 'medium')::int AS priority_medium,
				COUNT(*) FILTER (WHERE priority = 'high')::int AS priority_high,
				COUNT(*) FILTER (WHERE priority = 'urgent')::int AS priority_urgent
			FROM tasks
			WHERE organization_id = $1
		),
		team_stats AS (
			SELECT COUNT(*)::int AS total_members
			FROM organization_members
			WHERE organization_id = $1
		)
		SELECT
			p.total_projects,
			t.total_tasks,
			t.overdue_tasks,
			t.due_today_tasks,
			t.status_todo,
			t.status_in_progress,
			t.status_in_review,
			t.status_completed,
			t.status_cancelled,
			t.priority_low,
			t.priority_medium,
			t.priority_high,
			t.priority_urgent,
			m.total_members
		FROM project_stats p
		CROSS JOIN task_stats t
		CROSS JOIN team_stats m
	`

	var metrics OrganizationDashboardMetrics
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, organizationID).Scan(
		&metrics.Projects.Total,
		&metrics.Tasks.Total,
		&metrics.Tasks.Overdue,
		&metrics.Tasks.DueToday,
		&metrics.Tasks.ByStatus.Todo,
		&metrics.Tasks.ByStatus.InProgress,
		&metrics.Tasks.ByStatus.InReview,
		&metrics.Tasks.ByStatus.Completed,
		&metrics.Tasks.ByStatus.Cancelled,
		&metrics.Tasks.ByPriority.Low,
		&metrics.Tasks.ByPriority.Medium,
		&metrics.Tasks.ByPriority.High,
		&metrics.Tasks.ByPriority.Urgent,
		&metrics.Team.TotalMembers,
	)
	if err != nil {
		return nil, fmt.Errorf("get organization dashboard metrics: %w", err)
	}

	metrics.Projects.Active = metrics.Projects.Total

	return &metrics, nil
}

// RemoveMember removes a member from an organization transactionally while protecting the last admin.
func (r *OrganizationRepository) RemoveMember(ctx context.Context, organizationID, userID string) error {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remove member tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var lockedOrgID string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, organizationID).Scan(&lockedOrgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOrganizationNotFound
		}
		return fmt.Errorf("lock organization: %w", err)
	}

	var currentRole string
	if err := tx.QueryRow(
		ctx,
		`SELECT role FROM organization_members WHERE organization_id = $1 AND user_id = $2`,
		organizationID,
		userID,
	).Scan(&currentRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMembershipNotFound
		}
		return fmt.Errorf("get current member role: %w", err)
	}

	if currentRole == "admin" {
		var adminCount int
		if err := tx.QueryRow(
			ctx,
			`SELECT COUNT(*) FROM organization_members WHERE organization_id = $1 AND role = 'admin'`,
			organizationID,
		).Scan(&adminCount); err != nil {
			return fmt.Errorf("count organization admins: %w", err)
		}
		if adminCount <= 1 {
			return ErrLastAdmin
		}
	}

	if _, err := tx.Exec(
		ctx,
		`DELETE FROM organization_members WHERE organization_id = $1 AND user_id = $2`,
		organizationID,
		userID,
	); err != nil {
		return fmt.Errorf("delete organization member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remove member tx: %w", err)
	}

	return nil
}

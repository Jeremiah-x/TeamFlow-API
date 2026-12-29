package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

var (
	ErrPasswordResetTokenNotFound = errors.New("password reset token not found")
	ErrPasswordResetTokenExpired  = errors.New("password reset token has expired")
	ErrPasswordResetTokenUsed     = errors.New("password reset token has already been used")
)

type PasswordResetRepository struct {
	pool *pgxpool.Pool
}

func NewPasswordResetRepository(pool *pgxpool.Pool) *PasswordResetRepository {
	return &PasswordResetRepository{pool: pool}
}

// CreatePasswordResetToken invalidates prior unused reset tokens for userID and stores the new token hash.
func (r *PasswordResetRepository) CreatePasswordResetToken(
	ctx context.Context,
	userID, tokenHash string,
	expiresAt time.Time,
) (*PasswordResetToken, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin create password reset token tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const invalidateQuery = `
		UPDATE password_reset_tokens
		SET used_at = NOW()
		WHERE user_id = $1
		  AND used_at IS NULL
	`
	if _, err := tx.Exec(ctx, invalidateQuery, userID); err != nil {
		return nil, fmt.Errorf("invalidate prior password reset tokens: %w", err)
	}

	const insertQuery = `
		INSERT INTO password_reset_tokens (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id, user_id, token_hash, expires_at, used_at, created_at
	`
	var tok PasswordResetToken
	if err := tx.QueryRow(ctx, insertQuery, userID, tokenHash, expiresAt).Scan(
		&tok.ID,
		&tok.UserID,
		&tok.TokenHash,
		&tok.ExpiresAt,
		&tok.UsedAt,
		&tok.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert password reset token: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit create password reset token tx: %w", err)
	}

	return &tok, nil
}

// ConsumePasswordResetToken atomically locks, validates, and marks a password reset token as used, returning its user_id.
func (r *PasswordResetRepository) ConsumePasswordResetToken(ctx context.Context, tokenHash string) (string, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin consume password reset token tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const selectQuery = `
		SELECT id, user_id, expires_at, used_at
		FROM password_reset_tokens
		WHERE token_hash = $1
		FOR UPDATE
	`
	var (
		id        pgtype.UUID
		userID    pgtype.UUID
		expiresAt pgtype.Timestamptz
		usedAt    pgtype.Timestamptz
	)
	if err := tx.QueryRow(ctx, selectQuery, tokenHash).Scan(&id, &userID, &expiresAt, &usedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrPasswordResetTokenNotFound
		}
		return "", fmt.Errorf("select password reset token: %w", err)
	}

	if usedAt.Valid {
		return "", ErrPasswordResetTokenUsed
	}
	if !expiresAt.Valid || !expiresAt.Time.After(time.Now().UTC()) {
		return "", ErrPasswordResetTokenExpired
	}

	if _, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET used_at = NOW() WHERE id = $1`, id); err != nil {
		return "", fmt.Errorf("mark password reset token used: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit consume password reset token tx: %w", err)
	}

	return userID.String(), nil
}

// PurgeExpiredTokens deletes up to limit password reset tokens whose expiry or usage timestamp is older than olderThan.
func (r *PasswordResetRepository) PurgeExpiredTokens(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	if olderThan <= 0 {
		return 0, errors.New("olderThan must be positive")
	}
	if limit <= 0 {
		limit = 500
	}

	const query = `
		WITH stale AS (
			SELECT id
			FROM password_reset_tokens
			WHERE expires_at < NOW() - ($1 * INTERVAL '1 millisecond')
			   OR (used_at IS NOT NULL AND used_at < NOW() - ($1 * INTERVAL '1 millisecond'))
			ORDER BY expires_at ASC
			LIMIT $2
		)
		DELETE FROM password_reset_tokens prt
		USING stale s
		WHERE prt.id = s.id
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, olderThan.Milliseconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("purge expired password reset tokens: %w", err)
	}
	return tag.RowsAffected(), nil
}

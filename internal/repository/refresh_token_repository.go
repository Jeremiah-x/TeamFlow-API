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
	ErrRefreshTokenNotFound = errors.New("refresh token not found")
	ErrRefreshTokenRevoked  = errors.New("refresh token revoked")
	ErrRefreshTokenExpired  = errors.New("refresh token expired")
)

type RefreshTokenRepository struct {
	pool *pgxpool.Pool
}

func NewRefreshTokenRepository(pool *pgxpool.Pool) *RefreshTokenRepository {
	return &RefreshTokenRepository{
		pool: pool,
	}
}

func (r *RefreshTokenRepository) CreateRefreshToken(
	ctx context.Context,
	userID, tokenHash string,
	expiresAt time.Time,
) (*RefreshToken, error) {
	const query = `
		INSERT INTO refresh_tokens (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id, user_id, token_hash, expires_at, revoked_at, replaced_by, created_at
	`

	var rt RefreshToken
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, userID, tokenHash, expiresAt).Scan(
		&rt.ID,
		&rt.UserID,
		&rt.TokenHash,
		&rt.ExpiresAt,
		&rt.RevokedAt,
		&rt.ReplacedBy,
		&rt.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("create refresh token: %w", err)
	}

	return &rt, nil
}

// RotateRefreshToken atomically validates an active refresh token, revokes it, and issues a replacement.
// If an already-revoked token is reused, all active refresh tokens for that user are revoked.
func (r *RefreshTokenRepository) RotateRefreshToken(
	ctx context.Context,
	oldTokenHash, newTokenHash string,
	newExpiresAt time.Time,
) (string, error) {
	tx, err := database.Conn(ctx, r.pool).Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin rotate refresh token tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const selectQuery = `
		SELECT id, user_id, expires_at, revoked_at
		FROM refresh_tokens
		WHERE token_hash = $1
		FOR UPDATE
	`

	var (
		tokenID   pgtype.UUID
		userID    pgtype.UUID
		expiresAt pgtype.Timestamptz
		revokedAt pgtype.Timestamptz
	)
	err = tx.QueryRow(ctx, selectQuery, oldTokenHash).Scan(&tokenID, &userID, &expiresAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrRefreshTokenNotFound
		}
		return "", fmt.Errorf("select refresh token for rotation: %w", err)
	}

	if revokedAt.Valid {
		// Reuse of a revoked/rotated token: revoke all remaining active tokens for the user.
		if _, revErr := tx.Exec(
			ctx,
			`UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`,
			userID,
		); revErr != nil {
			return "", fmt.Errorf("revoke user tokens on reuse: %w", revErr)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return "", fmt.Errorf("commit reuse revocation: %w", commitErr)
		}
		return "", ErrRefreshTokenRevoked
	}

	if !expiresAt.Valid || !expiresAt.Time.After(time.Now()) {
		return "", ErrRefreshTokenExpired
	}

	const insertQuery = `
		INSERT INTO refresh_tokens (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id
	`
	var newTokenID pgtype.UUID
	if err := tx.QueryRow(ctx, insertQuery, userID, newTokenHash, newExpiresAt).Scan(&newTokenID); err != nil {
		return "", fmt.Errorf("insert rotated refresh token: %w", err)
	}

	const revokeOldQuery = `
		UPDATE refresh_tokens
		SET revoked_at = NOW(), replaced_by = $2
		WHERE id = $1
	`
	if _, err := tx.Exec(ctx, revokeOldQuery, tokenID, newTokenID); err != nil {
		return "", fmt.Errorf("revoke rotated refresh token: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit rotate refresh token tx: %w", err)
	}

	return userID.String(), nil
}

// RevokeRefreshToken revokes a single active refresh token by its hash.
func (r *RefreshTokenRepository) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	const query = `
		UPDATE refresh_tokens
		SET revoked_at = NOW()
		WHERE token_hash = $1
		  AND revoked_at IS NULL
	`

	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, tokenHash); err != nil {
		return fmt.Errorf("revoke refresh token: %w", err)
	}

	return nil
}

// RevokeAllUserRefreshTokens revokes all active refresh tokens owned by userID.
func (r *RefreshTokenRepository) RevokeAllUserRefreshTokens(ctx context.Context, userID string) error {
	const query = `
		UPDATE refresh_tokens
		SET revoked_at = NOW()
		WHERE user_id = $1
		  AND revoked_at IS NULL
	`

	if _, err := database.Conn(ctx, r.pool).Exec(ctx, query, userID); err != nil {
		return fmt.Errorf("revoke all user refresh tokens: %w", err)
	}

	return nil
}

// PurgeExpiredTokens deletes up to limit refresh tokens whose expiry or revocation timestamp is older than olderThan.
func (r *RefreshTokenRepository) PurgeExpiredTokens(ctx context.Context, olderThan time.Duration, limit int) (int64, error) {
	if olderThan <= 0 {
		return 0, errors.New("olderThan must be positive")
	}
	if limit <= 0 {
		limit = 500
	}

	const query = `
		WITH stale AS (
			SELECT id
			FROM refresh_tokens
			WHERE expires_at < NOW() - ($1 * INTERVAL '1 millisecond')
			   OR (revoked_at IS NOT NULL AND revoked_at < NOW() - ($1 * INTERVAL '1 millisecond'))
			ORDER BY expires_at ASC
			LIMIT $2
		)
		DELETE FROM refresh_tokens rt
		USING stale s
		WHERE rt.id = s.id
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, olderThan.Milliseconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("purge expired refresh tokens: %w", err)
	}
	return tag.RowsAffected(), nil
}

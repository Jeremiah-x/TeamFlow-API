package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

type UserRepository struct {
	pool *pgxpool.Pool
}

func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{
		pool: pool,
	}
}

func (r *UserRepository) CreateUser(ctx context.Context, user User) (*User, error) {
	query := `
	INSERT INTO users (email, password_hash, full_name) 
	VALUES ($1, $2, $3) 
	RETURNING id, created_at, updated_at
`
	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, user.Email, user.PasswordHash, user.FullName).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)

	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	return &user, nil
}

func (r *UserRepository) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	var user User

	query := `
	SELECT id, email, full_name, password_hash, created_at, updated_at FROM users WHERE email = $1
	`

	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, email).Scan(
		&user.ID,
		&user.Email,
		&user.FullName,
		&user.PasswordHash,
		&user.CreatedAt,
		&user.UpdatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("get user by email: %w", err)
	}

	return &user, nil
}

// GetUserByID retrieves a user by their UUID.
func (r *UserRepository) GetUserByID(ctx context.Context, userID string) (*User, error) {
	var user User

	query := `
	SELECT id, email, full_name, password_hash, created_at, updated_at FROM users WHERE id = $1
	`

	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, userID).Scan(
		&user.ID,
		&user.Email,
		&user.FullName,
		&user.PasswordHash,
		&user.CreatedAt,
		&user.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}

	return &user, nil
}

// UpdateUserProfile updates the user's mutable profile fields.
func (r *UserRepository) UpdateUserProfile(ctx context.Context, userID, fullName string) (*User, error) {
	var user User

	const query = `
		UPDATE users
		SET full_name = $1
		WHERE id = $2
		RETURNING id, email, full_name, password_hash, created_at, updated_at
	`

	err := database.Conn(ctx, r.pool).QueryRow(ctx, query, fullName, userID).Scan(
		&user.ID,
		&user.Email,
		&user.FullName,
		&user.PasswordHash,
		&user.CreatedAt,
		&user.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("update user profile: %w", err)
	}

	return &user, nil
}

// UpdateUserPassword updates the user's password hash.
func (r *UserRepository) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	const query = `
		UPDATE users
		SET password_hash = $1
		WHERE id = $2
	`

	tag, err := database.Conn(ctx, r.pool).Exec(ctx, query, passwordHash, userID)
	if err != nil {
		return fmt.Errorf("update user password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("update user password: user not found")
	}

	return nil
}

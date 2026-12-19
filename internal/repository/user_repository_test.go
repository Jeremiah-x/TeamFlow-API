package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
)

func TestCreateUser(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	config, err := pgxpool.ParseConfig(dbUrl)
	if err != nil {
		t.Fatalf("failed to parse database url: %v", err)
	}

	config.MaxConns = 10
	config.MinConns = 2
	config.MaxConnLifetime = time.Hour
	config.MaxConnIdleTime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("failed to create database pool: %v", err)
	}
	// defer pool.Close()
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		t.Fatalf("failed to connect to postgresql: %v", err)
	}

	userRepo := UserRepository{pool: pool}
	user := &User{
		Email:        fmt.Sprintf("test-%d@email.com", time.Now().UnixNano()),
		PasswordHash: "fake_password_hash",
		FullName:     "Testing",
	}

	user, err = userRepo.CreateUser(ctx, *user)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})

	if !user.ID.Valid {
		t.Fatalf("failed to return a valid uuid for created user")
	}
	if !user.CreatedAt.Valid {
		t.Fatalf("failed to return a valid created_at for created user")
	}
	if !user.UpdatedAt.Valid {
		t.Fatalf("failed to return a valid updated_at for created user")
	}

	_, err = userRepo.CreateUser(ctx, *user)

	if !database.IsUniqueViolation(err) {
		t.Fatalf("should fail when an email is used a second time")
	}

}

func TestGetUserByEmail(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)

	if err != nil {
		t.Fatalf("error creating pool: %v", err)
	}

	t.Cleanup(pool.Close)

	repo := NewUserRepository(pool)

	testEmail := fmt.Sprintf(
		"test-%d@email.com",
		time.Now().UnixNano(),
	)
	passwordHash := "fake_password_hash"
	fullName := "Get User Test 1"

	testUser := User{Email: testEmail, PasswordHash: passwordHash, FullName: fullName}

	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", testEmail); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})
	_, err = repo.CreateUser(ctx, testUser)

	if err != nil {
		t.Fatalf("error creating user: %v", err)
	}

	user, err := repo.GetUserByEmail(ctx, testEmail)

	if err != nil {
		t.Fatalf("error getting user by email: %v", err)
	}

	if user.Email != testEmail {
		t.Fatalf("expected %v, got %v", testEmail, user.Email)
	}

	if user.PasswordHash != passwordHash {
		t.Fatalf("expected %v, got %v", passwordHash, user.PasswordHash)
	}

	if user.FullName != fullName {
		t.Fatalf("expected %v, got %v", fullName, user.FullName)
	}

	if !user.ID.Valid {
		t.Fatalf("expected a valid uuid")
	}

	if !user.CreatedAt.Valid {
		t.Fatalf("expected a valid created_at")
	}

	if !user.UpdatedAt.Valid {
		t.Fatalf("expected a valid updated_at")
	}
}

func TestGetUserByEmail_NotFound(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)

	if err != nil {
		t.Fatalf("error creating pool: %v", err)
	}

	t.Cleanup(pool.Close)

	repo := NewUserRepository(pool)

	notFoundEmail := fmt.Sprintf(
		"notfound-%d@email.com",
		time.Now().UnixNano(),
	)

	user, err := repo.GetUserByEmail(ctx, notFoundEmail)

	if user != nil {
		t.Fatalf("expected nil to be returned, got %v", user)
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows, got: %v", err)
	}
}

func TestGetUserByID(t *testing.T) {
	ctx := context.Background()
	dbUrl := "postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"

	pool, err := database.NewPostgresPool(ctx, dbUrl)
	if err != nil {
		t.Fatalf("error creating pool: %v", err)
	}
	t.Cleanup(pool.Close)

	repo := NewUserRepository(pool)
	testEmail := fmt.Sprintf("test-by-id-%d@email.com", time.Now().UnixNano())
	created, err := repo.CreateUser(ctx, User{
		Email:        testEmail,
		PasswordHash: "fake_password_hash",
		FullName:     "By ID User",
	})
	if err != nil {
		t.Fatalf("error creating user: %v", err)
	}

	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", created.ID); err != nil {
			t.Errorf("failed to clean up test user: %v", err)
		}
	})

	got, err := repo.GetUserByID(ctx, created.ID.String())
	if err != nil {
		t.Fatalf("GetUserByID failed: %v", err)
	}
	if got.ID != created.ID || got.Email != testEmail || got.FullName != "By ID User" {
		t.Fatalf("unexpected user: %+v", got)
	}

	if _, err := repo.GetUserByID(ctx, "65a74f81-76f3-4ea6-97cb-1f3ccf960b8c"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows, got: %v", err)
	}
}

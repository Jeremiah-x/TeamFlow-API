package service

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type FakeUserRepository struct {
	Err          error
	CreatedUser  *repository.User
	CreateCalled int
}

func (r *FakeUserRepository) CreateUser(ctx context.Context, user repository.User) (*repository.User, error) {
	r.CreateCalled++
	if r.Err != nil {
		return nil, r.Err
	}
	user.ID = pgtype.UUID{Valid: true}

	r.CreatedUser = &user

	return &user, nil
}

func TestRegisterUser(t *testing.T) {
	ctx := context.Background()
	const (
		email    = "test12@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)
	var fkRepo FakeUserRepository
	userService := NewUserService(&fkRepo)
	user, err := userService.RegisterUser(ctx, email, password, fullName)

	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	if user == nil {
		t.Fatalf("user should not be nil")
	}

	if fkRepo.CreatedUser == nil {
		t.Fatalf("create user is nil")
	}

	if password == fkRepo.CreatedUser.PasswordHash {
		t.Fatalf("plain password sent to repository")
	}

	isValid, err := auth.VerifyPassword(password, fkRepo.CreatedUser.PasswordHash)
	if err != nil {
		t.Fatalf("failed to verify password hash: %v", err)
	}

	if !isValid {
		t.Fatalf("stored password hash does not match original password")
	}

	if fkRepo.CreatedUser.Email != email {
		t.Errorf("expected email %q, got %q", email, fkRepo.CreatedUser.Email)
	}

	if fkRepo.CreatedUser.FullName != fullName {
		t.Errorf("expected full name %q, got %q", fullName, fkRepo.CreatedUser.FullName)
	}

}

func TestRegisterUser_InvalidInput(t *testing.T) {
	ctx := context.Background()
	const (
		email    = "invalid-email"
		password = "12345678"
		fullName = "Testing 12"
	)

	var fkRepo FakeUserRepository
	userService := NewUserService(&fkRepo)

	_, err := userService.RegisterUser(ctx, email, password, fullName)

	if err == nil {
		t.Fatalf("user registration should fail with invalid input")
	}

	if fkRepo.CreatedUser != nil {
		t.Fatalf("created user should be nil")
	}

	if fkRepo.CreateCalled != 0 {
		t.Fatalf("repository should not have been called")
	}
}

func TestRegisterUser_RepositoryError(t *testing.T) {
	ctx := context.Background()
	const (
		email    = "test12@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)

	dbErr := errors.New("Database service unavailable")
	var fkRepo FakeUserRepository
	fkRepo.Err = dbErr

	userService := NewUserService(&fkRepo)
	user, err := userService.RegisterUser(ctx, email, password, fullName)

	if err == nil {
		t.Fatalf("user registration should fail when err is not nil")
	}

	if !errors.Is(err, dbErr) {
		t.Fatalf("expected original repository error to be preserved")
	}

	if fkRepo.CreateCalled != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.CreateCalled)
	}

	if user != nil {
		t.Fatalf("returned user should be nil")
	}
}

func TestRegisterUser_DuplicateEmail(t *testing.T) {
	ctx := context.Background()
	const (
		email    = "test12@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)
	dbErr := pgconn.PgError{Code: "23505"}

	var fkRepo FakeUserRepository
	fkRepo.Err = &dbErr

	userService := NewUserService(&fkRepo)
	user, err := userService.RegisterUser(ctx, email, password, fullName)

	if err == nil {
		t.Fatal("expected registration to fail")
	}

	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("error should be %v", ErrEmailAlreadyExists)
	}

	if user != nil {
		t.Fatalf("returned user should be nil")
	}

}

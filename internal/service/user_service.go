package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	// "github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type UserRepository interface {
	CreateUser(ctx context.Context, user repository.User) (*repository.User, error)
	GetUserByEmail(ctx context.Context, email string) (*repository.User, error)
}

type UserService struct {
	repo UserRepository
}

func NewUserService(repo UserRepository) *UserService {
	return &UserService{
		repo: repo,
	}
}

var ErrEmailAlreadyExists = errors.New("email already exists")
var ErrInvalidCredentials = errors.New("invalid email or password")

func (s *UserService) RegisterUser(
	ctx context.Context,
	email,
	password,
	fullName string,
) (*repository.User, error) {
	err := validateRegistrationInput(email, password, fullName)
	if err != nil {
		return nil, fmt.Errorf("input validation error: %w", err)
	}

	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("error hashing password: %w", err)
	}

	user := &repository.User{
		Email:        email,
		PasswordHash: passwordHash,
		FullName:     fullName,
	}

	user, err = s.repo.CreateUser(ctx, *user)

	if err != nil {
		if database.IsUniqueViolation(err) {
			return nil, fmt.Errorf("%w: %v", ErrEmailAlreadyExists, err)
		}
		return nil, fmt.Errorf("failed creating user: %w", err)
	}

	return user, nil

}

func (s *UserService) LoginUser(
	ctx context.Context,
	email,
	password string,
) (*repository.User, error) {
	err := validateLoginInput(email, password)
	if err != nil {
		return nil, fmt.Errorf("input validation error: %w", err)
	}

	user, err := s.repo.GetUserByEmail(ctx, email)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidCredentials
		}

		return nil, fmt.Errorf("failed to retrieve user: %w", err)
	}

	isPasswordValid, err := auth.VerifyPassword(password, user.PasswordHash)

	if err != nil {
		return nil, fmt.Errorf("failed to verify password: %w", err)
	}

	if !isPasswordValid {
		return nil, ErrInvalidCredentials
	}

	return user, nil

}

func validateLoginInput(email, password string) error {
	if strings.TrimSpace(email) == "" || strings.TrimSpace(password) == "" {
		return fmt.Errorf("empty input provided: all fields are required")
	}

	addr, err := mail.ParseAddress(email)
	if err != nil {
		return fmt.Errorf("invalid email address: %w", err)
	}

	if addr.Address != email {
		return fmt.Errorf("invalid email address format")
	}

	return nil
}

func validateRegistrationInput(email, password, fullName string) error {
	if strings.TrimSpace(email) == "" || strings.TrimSpace(password) == "" || strings.TrimSpace(fullName) == "" {
		return fmt.Errorf("empty input provided: all fields are required")
	}

	addr, err := mail.ParseAddress(email)
	if err != nil {
		return fmt.Errorf("invalid email address: %w", err)
	}

	if addr.Address != email {
		return fmt.Errorf("invalid email address format")
	}

	if utf8.RuneCountInString(password) < 8 {
		return fmt.Errorf("password should be at least 8 characters")
	}

	return nil
}

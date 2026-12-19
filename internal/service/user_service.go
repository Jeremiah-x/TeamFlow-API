package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	AccessTokenExpiresInSeconds = 900
	DefaultRefreshTokenTTL      = 7 * 24 * time.Hour
)

type UserRepository interface {
	CreateUser(ctx context.Context, user repository.User) (*repository.User, error)
	GetUserByEmail(ctx context.Context, email string) (*repository.User, error)
	GetUserByID(ctx context.Context, userID string) (*repository.User, error)
	UpdateUserProfile(ctx context.Context, userID, fullName string) (*repository.User, error)
	UpdateUserPassword(ctx context.Context, userID, passwordHash string) error
}

type RefreshTokenRepository interface {
	CreateRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) (*repository.RefreshToken, error)
	RotateRefreshToken(ctx context.Context, oldTokenHash, newTokenHash string, newExpiresAt time.Time) (string, error)
	RevokeRefreshToken(ctx context.Context, tokenHash string) error
	RevokeAllUserRefreshTokens(ctx context.Context, userID string) error
}

type AuthTokens struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresIn    int
}

type UserService struct {
	repo        UserRepository
	refreshRepo RefreshTokenRepository
	txRunner    TxRunner
	jwtSecret   string
}

func NewUserService(repo UserRepository) *UserService {
	return &UserService{
		repo: repo,
	}
}

func (s *UserService) WithAuth(
	refreshRepo RefreshTokenRepository,
	txRunner TxRunner,
	jwtSecret string,
) *UserService {
	s.refreshRepo = refreshRepo
	s.txRunner = txRunner
	s.jwtSecret = jwtSecret
	return s
}

var (
	ErrEmailAlreadyExists  = errors.New("email already exists")
	ErrInvalidCredentials  = errors.New("invalid email or password")
	ErrInvalidInput        = errors.New("invalid input")
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
	ErrRefreshTokenExpired = errors.New("refresh token has expired")
	ErrRefreshTokenRevoked = errors.New("refresh token has been revoked")
)

func (s *UserService) RegisterUser(
	ctx context.Context,
	email,
	password,
	fullName string,
) (*repository.User, error) {
	err := validateRegistrationInput(email, password, fullName)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("error hashing password: %w", err)
	}

	user := &repository.User{
		Email:        strings.TrimSpace(email),
		PasswordHash: passwordHash,
		FullName:     strings.TrimSpace(fullName),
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
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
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

func (s *UserService) LoginWithTokens(
	ctx context.Context,
	email, password string,
) (*AuthTokens, error) {
	user, err := s.LoginUser(ctx, email, password)
	if err != nil {
		return nil, err
	}

	if s.jwtSecret == "" || s.refreshRepo == nil {
		return nil, errors.New("authentication token dependencies are not configured")
	}

	accessToken, err := auth.GenerateAccessToken(user.ID.String(), s.jwtSecret)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	rawRefresh, refreshHash, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	expiresAt := time.Now().UTC().Add(DefaultRefreshTokenTTL)
	if _, err := s.refreshRepo.CreateRefreshToken(ctx, user.ID.String(), refreshHash, expiresAt); err != nil {
		return nil, fmt.Errorf("store refresh token: %w", err)
	}

	return &AuthTokens{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    AccessTokenExpiresInSeconds,
	}, nil
}

func (s *UserService) RefreshTokens(ctx context.Context, rawRefreshToken string) (*AuthTokens, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return nil, ErrInvalidRefreshToken
	}
	if s.jwtSecret == "" || s.refreshRepo == nil {
		return nil, errors.New("authentication token dependencies are not configured")
	}

	oldHash := hashInvitationToken(rawRefreshToken)
	newRaw, newHash, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	newExpiresAt := time.Now().UTC().Add(DefaultRefreshTokenTTL)
	userID, err := s.refreshRepo.RotateRefreshToken(ctx, oldHash, newHash, newExpiresAt)
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrRefreshTokenNotFound):
			return nil, ErrInvalidRefreshToken
		case errors.Is(err, repository.ErrRefreshTokenRevoked):
			return nil, ErrRefreshTokenRevoked
		case errors.Is(err, repository.ErrRefreshTokenExpired):
			return nil, ErrRefreshTokenExpired
		default:
			return nil, fmt.Errorf("rotate refresh token: %w", err)
		}
	}

	accessToken, err := auth.GenerateAccessToken(userID, s.jwtSecret)
	if err != nil {
		return nil, fmt.Errorf("generate rotated access token: %w", err)
	}

	return &AuthTokens{
		AccessToken:  accessToken,
		RefreshToken: newRaw,
		TokenType:    "Bearer",
		ExpiresIn:    AccessTokenExpiresInSeconds,
	}, nil
}

func (s *UserService) Logout(ctx context.Context, rawRefreshToken string) error {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return ErrInvalidRefreshToken
	}
	if s.refreshRepo == nil {
		return errors.New("refresh token repository is not configured")
	}

	tokenHash := hashInvitationToken(rawRefreshToken)
	if err := s.refreshRepo.RevokeRefreshToken(ctx, tokenHash); err != nil {
		return fmt.Errorf("logout revoke refresh token: %w", err)
	}

	return nil
}

func (s *UserService) GetProfile(ctx context.Context, userID string) (*repository.User, error) {
	parsedID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.GetUserByID(ctx, parsedID.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user profile: %w", err)
	}

	return user, nil
}

func (s *UserService) UpdateProfile(ctx context.Context, userID, fullName string) (*repository.User, error) {
	parsedID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	fullName = strings.TrimSpace(fullName)
	if fullName == "" || utf8.RuneCountInString(fullName) > 255 {
		return nil, fmt.Errorf("%w: full_name is required and must be at most 255 characters", ErrInvalidInput)
	}

	updated, err := s.repo.UpdateUserProfile(ctx, parsedID.String(), fullName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("update user profile: %w", err)
	}

	return updated, nil
}

func (s *UserService) ChangePassword(
	ctx context.Context,
	userID, currentPassword, newPassword string,
) error {
	parsedID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return err
	}

	if strings.TrimSpace(currentPassword) == "" {
		return fmt.Errorf("%w: current_password is required", ErrInvalidInput)
	}

	if strings.TrimSpace(newPassword) == "" || utf8.RuneCountInString(newPassword) < 8 {
		return fmt.Errorf("%w: new_password must be at least 8 characters", ErrInvalidInput)
	}

	user, err := s.repo.GetUserByID(ctx, parsedID.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return fmt.Errorf("load user for password change: %w", err)
	}

	ok, err := auth.VerifyPassword(currentPassword, user.PasswordHash)
	if err != nil {
		return fmt.Errorf("verify current password: %w", err)
	}
	if !ok {
		return ErrInvalidCredentials
	}

	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}

	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		if err := s.repo.UpdateUserPassword(txCtx, parsedID.String(), newHash); err != nil {
			return fmt.Errorf("update password: %w", err)
		}
		if s.refreshRepo != nil {
			if err := s.refreshRepo.RevokeAllUserRefreshTokens(txCtx, parsedID.String()); err != nil {
				return fmt.Errorf("revoke refresh tokens on password change: %w", err)
			}
		}
		return nil
	})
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

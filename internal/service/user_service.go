package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/database"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	AccessTokenExpiresInSeconds = 900
	DefaultRefreshTokenTTL      = 7 * 24 * time.Hour
	DefaultPasswordResetTTL     = 30 * time.Minute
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

type PasswordResetRepository interface {
	CreatePasswordResetToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) (*repository.PasswordResetToken, error)
	ConsumePasswordResetToken(ctx context.Context, tokenHash string) (string, error)
}

type AuthTokens struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresIn    int
}

type UserService struct {
	repo           UserRepository
	refreshRepo    RefreshTokenRepository
	resetRepo      PasswordResetRepository
	outboxRecorder OutboxRecorder
	txRunner       TxRunner
	jwtSecret      string
	appBaseURL     string
}

func NewUserService(repo UserRepository) *UserService {
	return &UserService{
		repo:       repo,
		appBaseURL: "http://localhost:3000",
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

// WithPasswordReset configures persistent reset token storage, transactional outbox delivery, and frontend URL base.
func (s *UserService) WithPasswordReset(
	resetRepo PasswordResetRepository,
	outboxRecorder OutboxRecorder,
	appBaseURL string,
) *UserService {
	s.resetRepo = resetRepo
	s.outboxRecorder = outboxRecorder
	if strings.TrimRight(strings.TrimSpace(appBaseURL), "/") != "" {
		s.appBaseURL = strings.TrimRight(strings.TrimSpace(appBaseURL), "/")
	}
	return s
}

var (
	ErrEmailAlreadyExists        = errors.New("email already exists")
	ErrInvalidCredentials        = errors.New("invalid email or password")
	ErrInvalidInput              = errors.New("invalid input")
	ErrInvalidRefreshToken       = errors.New("invalid refresh token")
	ErrRefreshTokenExpired       = errors.New("refresh token has expired")
	ErrRefreshTokenRevoked       = errors.New("refresh token has been revoked")
	ErrInvalidPasswordResetToken = errors.New("invalid password reset token")
	ErrPasswordResetTokenExpired = errors.New("password reset token has expired")
	ErrPasswordResetTokenUsed    = errors.New("password reset token has already been used")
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

// RequestPasswordReset initiates an asynchronous password-reset email via the transactional outbox.
// Unknown emails succeed silently so callers cannot enumerate registered accounts.
func (s *UserService) RequestPasswordReset(ctx context.Context, rawEmail string) error {
	trimmedEmail := strings.TrimSpace(rawEmail)
	if trimmedEmail == "" || len(trimmedEmail) > 255 {
		return fmt.Errorf("%w: valid email is required", ErrInvalidInput)
	}
	addr, err := mail.ParseAddress(trimmedEmail)
	if err != nil || addr.Address != trimmedEmail {
		return fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	}

	if s.resetRepo == nil {
		return errors.New("password reset repository is not configured")
	}

	user, err := s.repo.GetUserByEmail(ctx, trimmedEmail)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("load user for password reset: %w", err)
	}

	rawToken, tokenHash, err := generateSecureToken()
	if err != nil {
		return err
	}

	expiresAt := time.Now().UTC().Add(DefaultPasswordResetTTL)
	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		createdToken, err := s.resetRepo.CreatePasswordResetToken(txCtx, user.ID.String(), tokenHash, expiresAt)
		if err != nil {
			return fmt.Errorf("persist password reset token: %w", err)
		}

		if s.outboxRecorder == nil {
			return nil
		}

		resetURL := fmt.Sprintf("%s/reset-password?token=%s", s.appBaseURL, rawToken)
		htmlBody, textBody, err := email.RenderPasswordResetEmail(user.FullName, resetURL, expiresAt)
		if err != nil {
			return err
		}

		payload, err := json.Marshal(jobs.SendEmailPayload{
			To:      user.Email,
			Subject: "Reset your TeamFlow password",
			Body:    textBody,
			HTML:    htmlBody,
		})
		if err != nil {
			return fmt.Errorf("marshal password reset email payload: %w", err)
		}

		if _, err := s.outboxRecorder.EnqueueOutboxEvent(txCtx, repository.OutboxEvent{
			EventType:     jobs.TypeEmailSend,
			AggregateType: "password_reset",
			AggregateID:   createdToken.ID,
			Payload:       payload,
		}); err != nil {
			return fmt.Errorf("enqueue password reset email outbox event: %w", err)
		}

		return nil
	})
}

// ResetPassword validates a single-use reset token, updates the password hash, and revokes active refresh tokens.
func (s *UserService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return ErrInvalidPasswordResetToken
	}

	if strings.TrimSpace(newPassword) == "" || utf8.RuneCountInString(newPassword) < 8 {
		return fmt.Errorf("%w: new_password must be at least 8 characters", ErrInvalidInput)
	}

	if s.resetRepo == nil {
		return errors.New("password reset repository is not configured")
	}

	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}

	tokenHash := hashInvitationToken(rawToken)
	return runInTx(ctx, s.txRunner, func(txCtx context.Context) error {
		userID, err := s.resetRepo.ConsumePasswordResetToken(txCtx, tokenHash)
		if err != nil {
			switch {
			case errors.Is(err, repository.ErrPasswordResetTokenNotFound):
				return ErrInvalidPasswordResetToken
			case errors.Is(err, repository.ErrPasswordResetTokenExpired):
				return ErrPasswordResetTokenExpired
			case errors.Is(err, repository.ErrPasswordResetTokenUsed):
				return ErrPasswordResetTokenUsed
			default:
				return fmt.Errorf("consume password reset token: %w", err)
			}
		}

		if err := s.repo.UpdateUserPassword(txCtx, userID, newHash); err != nil {
			return fmt.Errorf("update password on reset: %w", err)
		}

		if s.refreshRepo != nil {
			if err := s.refreshRepo.RevokeAllUserRefreshTokens(txCtx, userID); err != nil {
				return fmt.Errorf("revoke refresh tokens on password reset: %w", err)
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

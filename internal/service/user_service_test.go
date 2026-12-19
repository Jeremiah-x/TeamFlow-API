package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

type FakeUserRepository struct {
	Err                  error
	CreatedUser          *repository.User
	CreateCalled         int
	GetUserByEmailCalled int
	GetUserByEmailErr    error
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

func (r *FakeUserRepository) GetUserByEmail(ctx context.Context, email string) (*repository.User, error) {
	r.GetUserByEmailCalled++
	if r.GetUserByEmailErr != nil {
		return nil, r.GetUserByEmailErr
	}

	if r.CreatedUser == nil || email != r.CreatedUser.Email {
		return nil, pgx.ErrNoRows
	}

	return r.CreatedUser, nil
}

func (r *FakeUserRepository) GetUserByID(ctx context.Context, userID string) (*repository.User, error) {
	if r.GetUserByEmailErr != nil {
		return nil, r.GetUserByEmailErr
	}
	if r.CreatedUser == nil {
		return nil, pgx.ErrNoRows
	}
	return r.CreatedUser, nil
}

func (r *FakeUserRepository) UpdateUserProfile(ctx context.Context, userID, fullName string) (*repository.User, error) {
	if r.Err != nil {
		return nil, r.Err
	}
	if r.CreatedUser == nil {
		return nil, pgx.ErrNoRows
	}
	u := *r.CreatedUser
	u.FullName = fullName
	r.CreatedUser = &u
	return &u, nil
}

func (r *FakeUserRepository) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	if r.Err != nil {
		return r.Err
	}
	if r.CreatedUser != nil {
		r.CreatedUser.PasswordHash = passwordHash
	}
	return nil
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

func TestLoginUser_Success(t *testing.T) {
	ctx := context.Background()
	var fkRepo FakeUserRepository
	const (
		email    = "test12@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)
	pwHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	fkRepo.CreatedUser = &repository.User{
		ID:           pgtype.UUID{Valid: true},
		Email:        email,
		PasswordHash: pwHash,
		FullName:     fullName,
		CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
		UpdatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	userService := NewUserService(&fkRepo)

	user, err := userService.LoginUser(ctx, email, password)

	if err != nil {
		t.Fatalf("failed to login user: %v", err)
	}

	if user.Email != fkRepo.CreatedUser.Email {
		t.Fatalf("expected %v, got %v", fkRepo.CreatedUser.Email, user.Email)
	}
	if user.ID != fkRepo.CreatedUser.ID {
		t.Fatalf("expected %v, got %v", fkRepo.CreatedUser.ID, user.ID)
	}

	if user.FullName != fkRepo.CreatedUser.FullName {
		t.Fatalf("expected %v, got %v", fkRepo.CreatedUser.FullName, user.FullName)
	}

	if fkRepo.GetUserByEmailCalled != 1 {
		t.Fatalf("expected repository to be called once, got %d", fkRepo.GetUserByEmailCalled)
	}

}

func TestLoginUser_NonExistentEmail(t *testing.T) {
	ctx := context.Background()

	const (
		email    = "test1234@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)

	var fkRepo FakeUserRepository

	fkRepo.CreatedUser = &repository.User{
		ID:           pgtype.UUID{Valid: true},
		Email:        "www1" + email,
		PasswordHash: password,
		FullName:     fullName,
		CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
		UpdatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	userService := NewUserService(&fkRepo)

	_, err := userService.LoginUser(ctx, email, password)

	// fmt.Println("user ", user)
	// fmt.Println("Error returned ", err)

	if err == nil {
		t.Fatalf("expected an error: invalid credentials")
	}

	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestLoginUser_IncorrectPassword(t *testing.T) {
	ctx := context.Background()

	const (
		email    = "test1234@example.com"
		password = "12345678"
		fullName = "Testing 12"
	)

	var fkRepo FakeUserRepository

	pwHash, err := auth.HashPassword(password + "er")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	fkRepo.CreatedUser = &repository.User{
		ID:           pgtype.UUID{Valid: true},
		Email:        email,
		PasswordHash: pwHash,
		FullName:     fullName,
		CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
		UpdatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	userService := NewUserService(&fkRepo)

	_, err = userService.LoginUser(ctx, email, password)

	if err == nil {
		t.Fatalf("expected error for incorrect password: %v", err)
	}

	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected error: %v", ErrInvalidCredentials)
	}
}

func TestLoginUser_RepositoryFailure(t *testing.T) {
	ctx := context.Background()
	const (
		email    = "test1234@example.com"
		password = "12345678"
	)
	var fkRepo FakeUserRepository

	dbErr := errors.New("database connection failed")
	fkRepo.GetUserByEmailErr = dbErr

	userService := NewUserService(&fkRepo)

	user, err := userService.LoginUser(ctx, email, password)

	if err == nil {
		t.Fatalf("expected error to occur")
	}

	if !errors.Is(err, dbErr) {
		t.Fatalf("expected original database error to be preserved %v, got %v", dbErr, err)
	}

	if user != nil {
		t.Fatalf("expected user to return nil, got %v", user)
	}

	if errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("database failure should not be treated as invalid credentials")
	}

}

func TestLoginUser_InvalidInput(t *testing.T) {
	ctx := context.Background()

	const (
		email    = ""
		password = "12345678"
	)

	var fkRepo FakeUserRepository

	userService := NewUserService(&fkRepo)

	_, err := userService.LoginUser(ctx, email, password)

	if err == nil {
		t.Fatalf("expected error for invalid email: %v", err)
	}

	if fkRepo.GetUserByEmailCalled != 0 {
		t.Fatalf("repository layer should not have been called")
	}
}

type FakeRefreshTokenRepository struct {
	StoredHash       string
	RotatedFromHash  string
	RotatedToHash    string
	RevokedHash      string
	RevokeAllUserID  string
	RotateReturnUID  string
	Err              error
	CreateCalls      int
	RotateCalls      int
	RevokeCalls      int
	RevokeAllCalls   int
}

func (f *FakeRefreshTokenRepository) CreateRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) (*repository.RefreshToken, error) {
	f.CreateCalls++
	f.StoredHash = tokenHash
	if f.Err != nil {
		return nil, f.Err
	}
	return &repository.RefreshToken{TokenHash: tokenHash}, nil
}

func (f *FakeRefreshTokenRepository) RotateRefreshToken(ctx context.Context, oldTokenHash, newTokenHash string, newExpiresAt time.Time) (string, error) {
	f.RotateCalls++
	f.RotatedFromHash = oldTokenHash
	f.RotatedToHash = newTokenHash
	if f.Err != nil {
		return "", f.Err
	}
	return f.RotateReturnUID, nil
}

func (f *FakeRefreshTokenRepository) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	f.RevokeCalls++
	f.RevokedHash = tokenHash
	return f.Err
}

func (f *FakeRefreshTokenRepository) RevokeAllUserRefreshTokens(ctx context.Context, userID string) error {
	f.RevokeAllCalls++
	f.RevokeAllUserID = userID
	return f.Err
}

type fakeUserTxRunner struct {
	Calls int
}

func (f *fakeUserTxRunner) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	f.Calls++
	return fn(ctx)
}

func TestUserService_AuthTokensAndProfile(t *testing.T) {
	ctx := context.Background()
	const (
		userID    = "11111111-1111-1111-1111-111111111111"
		email     = "auth@example.com"
		password  = "securePassword123"
		jwtSecret = "test-jwt-secret"
	)

	pwHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	user := &repository.User{
		ID:           pgtype.UUID{Bytes: [16]byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11}, Valid: true},
		Email:        email,
		PasswordHash: pwHash,
		FullName:     "Auth User",
	}

	t.Run("LoginWithTokens issues JWT and stores hashed refresh token", func(t *testing.T) {
		userRepo := &FakeUserRepository{CreatedUser: user}
		rtRepo := &FakeRefreshTokenRepository{}
		srv := NewUserService(userRepo).WithAuth(rtRepo, &fakeUserTxRunner{}, jwtSecret)

		tokens, err := srv.LoginWithTokens(ctx, email, password)
		if err != nil {
			t.Fatalf("LoginWithTokens failed: %v", err)
		}
		if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.TokenType != "Bearer" || tokens.ExpiresIn != 900 {
			t.Fatalf("unexpected tokens: %+v", tokens)
		}
		if rtRepo.StoredHash == "" || rtRepo.StoredHash == tokens.RefreshToken {
			t.Fatal("refresh token must be stored hashed, never raw")
		}
	})

	t.Run("RefreshTokens rotates token and handles reuse revocation", func(t *testing.T) {
		rtRepo := &FakeRefreshTokenRepository{RotateReturnUID: userID}
		srv := NewUserService(&FakeUserRepository{}).WithAuth(rtRepo, &fakeUserTxRunner{}, jwtSecret)

		tokens, err := srv.RefreshTokens(ctx, "raw-refresh-token")
		if err != nil {
			t.Fatalf("RefreshTokens failed: %v", err)
		}
		if tokens.AccessToken == "" || tokens.RefreshToken == "" || rtRepo.RotateCalls != 1 {
			t.Fatalf("unexpected refresh result: %+v", tokens)
		}

		rtRepo.Err = repository.ErrRefreshTokenRevoked
		if _, err := srv.RefreshTokens(ctx, "raw-refresh-token"); !errors.Is(err, ErrRefreshTokenRevoked) {
			t.Fatalf("expected ErrRefreshTokenRevoked, got %v", err)
		}
	})

	t.Run("Logout revokes refresh token hash", func(t *testing.T) {
		rtRepo := &FakeRefreshTokenRepository{}
		srv := NewUserService(&FakeUserRepository{}).WithAuth(rtRepo, &fakeUserTxRunner{}, jwtSecret)

		if err := srv.Logout(ctx, "raw-refresh-token"); err != nil {
			t.Fatalf("Logout failed: %v", err)
		}
		if rtRepo.RevokeCalls != 1 || rtRepo.RevokedHash == "raw-refresh-token" {
			t.Fatal("expected hashed refresh token revocation")
		}
	})

	t.Run("UpdateProfile and ChangePassword revoke refresh tokens", func(t *testing.T) {
		userCopy := *user
		userRepo := &FakeUserRepository{CreatedUser: &userCopy}
		rtRepo := &FakeRefreshTokenRepository{}
		txRunner := &fakeUserTxRunner{}
		srv := NewUserService(userRepo).WithAuth(rtRepo, txRunner, jwtSecret)

		updated, err := srv.UpdateProfile(ctx, userID, "  Updated Name ")
		if err != nil || updated.FullName != "Updated Name" {
			t.Fatalf("UpdateProfile failed: %v %+v", err, updated)
		}

		// Wrong current password rejected.
		if err := srv.ChangePassword(ctx, userID, "wrongPassword", "newPassword123"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("expected ErrInvalidCredentials, got %v", err)
		}

		// Valid password change updates hash and revokes all refresh tokens in tx.
		if err := srv.ChangePassword(ctx, userID, password, "newPassword123"); err != nil {
			t.Fatalf("ChangePassword failed: %v", err)
		}
		if rtRepo.RevokeAllCalls != 1 || rtRepo.RevokeAllUserID != userID || txRunner.Calls != 1 {
			t.Fatalf("expected transactional refresh token revocation, got calls=%d tx=%d", rtRepo.RevokeAllCalls, txRunner.Calls)
		}
		ok, err := auth.VerifyPassword("newPassword123", userRepo.CreatedUser.PasswordHash)
		if err != nil || !ok {
			t.Fatalf("expected new password hash to verify")
		}
	})
}

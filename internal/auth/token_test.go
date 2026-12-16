package auth_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
)

func TestGenerateAccessToken(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-jwt-secret"
	// now := time.Now()

	token, err := auth.GenerateAccessToken(userID, secret)

	if err != nil {
		t.Fatalf("failed to generate token: %v", err)
	}

	if token == "" {
		t.Fatalf("got an empty token: %v", token)
	}
	claims := &auth.Claims{}

	jwtToken, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {

			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))

	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			t.Fatalf("token expired")
		}
		t.Fatalf("failed to parse token: %v", err)
	}

	if !jwtToken.Valid {
		t.Fatalf("expected a valid token")
	}

	if claims.Subject != userID {
		t.Fatalf("expected subject %v, got %v", userID, claims.Subject)
	}

	if claims.Issuer != "teamflow-api" {
		t.Fatalf("expected issuer %v, got %v", "teamflow-api", claims.Issuer)
	}

	if claims.IssuedAt == nil || claims.ExpiresAt == nil {
		t.Fatal("expected issued-at and expiration claims to be set")
	}
	duration := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time)
	expectedDuration := 15 * time.Minute

	if duration != expectedDuration {
		t.Fatalf("expected expiration duration %v, got %v", expectedDuration, duration)
	}

}

func TestValidateAccessToken_WrongSecret(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"
	fkSecret := "my-fake-secret"

	token, err := auth.GenerateAccessToken(userID, secret)
	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	_, err = auth.ValidateAccessToken(token, fkSecret)

	if err == nil {
		t.Fatalf("expected an error to occur for invalid secret")
	}

	if !errors.Is(err, jwt.ErrTokenSignatureInvalid) {
		t.Fatalf("expected signature validation error, got: %v", err)
	}

}

func TestValidateAccessToken_Success(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"

	token, err := auth.GenerateAccessToken(userID, secret)
	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	claims, err := auth.ValidateAccessToken(token, secret)

	if err != nil {
		t.Fatalf("failed to validate token: %v", err)
	}

	if claims == nil {
		t.Fatal("expected claims, got nil")
	}

	if claims.Subject != userID {
		t.Fatalf("expected subject: %v, got %v", userID, claims.Subject)
	}

	if claims.Issuer != "teamflow-api" {
		t.Fatalf("expected teamflow-api issuer, got %v", claims.Issuer)
	}

	if claims.IssuedAt == nil || claims.ExpiresAt == nil {
		t.Fatal("expected issued-at and expiration claims to be set")
	}

	duration := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time)
	expectedDuration := 15 * time.Minute

	if duration != expectedDuration {
		t.Fatalf("expected expiration duration %v, got %v", expectedDuration, duration)
	}

	if claims.IssuedAt == nil || claims.ExpiresAt == nil {
		t.Fatal("expected issued-at and expiration claims to be set")
	}

	if !claims.ExpiresAt.Time.After(time.Now()) {
		t.Fatal("expected expiration time to be in the future")
	}

}

func TestValidateAccessToken_Expired(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"

	now := time.Now().Add(-30 * time.Minute)

	claims := auth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			Issuer:    "teamflow-api",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(secret))

	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	_, err = auth.ValidateAccessToken(tokenString, secret)

	if err == nil {
		t.Fatalf("expected an expiration error")
	}

	if !errors.Is(err, jwt.ErrTokenExpired) {
		t.Fatalf("expected jwt.ErrTokenExpired, got: %v", err)
	}
}

func TestValidateAccessToken_WrongIssuer(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"

	now := time.Now()

	claims := auth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			Issuer:    "malicious-api",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(secret))

	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	_, err = auth.ValidateAccessToken(tokenString, secret)

	if err == nil {
		t.Fatalf("expected an error")
	}

	if !errors.Is(err, jwt.ErrTokenInvalidIssuer) {
		t.Fatalf("expected invalid issuer error, got: %v", err)
	}
}

func TestValidateAccessToken_InvalidSignature(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"

	token, err := auth.GenerateAccessToken(userID, secret)
	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	parts := strings.Split(token, ".")

	if len(parts) != 3 {
		t.Fatalf("expected JWT to contain three sections, got %d", len(parts))
	}

	parts[2] = "signature-modified"

	token = strings.Join(parts, ".")

	_, err = auth.ValidateAccessToken(token, secret)

	if err == nil {
		t.Fatalf("expected an error")
	}

	if !errors.Is(err, jwt.ErrTokenSignatureInvalid) {
		t.Fatalf("expected invalid signature error, got: %v", err)
	}

}

func TestValidateAccessToken_Malformed(t *testing.T) {
	token := "this is not a valid jwt"
	secret := "my-real-secret"

	claims, err := auth.ValidateAccessToken(token, secret)

	if err == nil {
		t.Fatalf("expected an error for malformed token")
	}

	if claims != nil {
		t.Fatalf("expected nil, got claims")
	}

	if !errors.Is(err, jwt.ErrTokenMalformed) {
		t.Fatalf("expected jwt.ErrTokenMalformed, got %v", err)
	}
}

func TestValidateAccessToken_WrongAlg(t *testing.T) {
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	secret := "my-real-secret"

	now := time.Now()

	claims := auth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			Issuer:    "malicious-api",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS384, claims)
	tokenString, err := token.SignedString([]byte(secret))

	if err != nil {
		t.Fatalf("error generating token: %v", err)
	}

	_, err = auth.ValidateAccessToken(tokenString, secret)

	if err == nil {
		t.Fatalf("expected an error")
	}

}

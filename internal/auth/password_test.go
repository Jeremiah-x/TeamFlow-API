package auth

import (
	"testing"
)

func TestHashPassword(t *testing.T) {
	password := "password123"

	hash1, err := HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	hash2, err := HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	if hash1 == hash2 {
		t.Fatal("expected different hashes for the same password")
	}
}

func TestVerifyPassword(t *testing.T) {
	password := "password123"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	isVerified, verifyErr := VerifyPassword(password, hash)

	if verifyErr != nil {
		t.Fatalf("password verification failed: %v", verifyErr)
	}

	if isVerified != true {
		t.Fatalf("expected corrected password to be provided")
	}

	isVerified, verifyErr = VerifyPassword("wrongpassword", hash)
	if verifyErr != nil {
		t.Fatalf("Verification returned an error: %v", verifyErr)
	}
	if isVerified {
		t.Fatal("expected incorrect password to fail verification")
	}
}

func TestParamsParser(t *testing.T) {
	tests := []struct {
		name         string
		params       string
		expectsError bool
	}{
		{
			name:         "Valid Params",
			params:       "m=65536,t=1,p=2",
			expectsError: false,
		},
		{
			name:         "missing params",
			params:       "m=65536,t=1",
			expectsError: true,
		},
		{
			name:         "duplicate params",
			params:       "m=65536,t=1,p=2,m=100",
			expectsError: true,
		},
		{
			name:         "unsupported params",
			params:       "m=65536,t=1,p=2,x=100",
			expectsError: true,
		},
		{
			name:         "malformed params",
			params:       "m=65536,t=1,p",
			expectsError: true,
		},
		{
			name:         "empty params",
			params:       "",
			expectsError: true,
		},
		{
			name:         "invalid integer",
			params:       "m=abc,t=1,p=2",
			expectsError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseParams(tc.params)

			if (err == nil) && tc.expectsError {
				t.Fatalf("expected an error, got nil")
			}

			if !tc.expectsError && (err != nil) {
				t.Fatalf("unexpected error: %v", err)
			}

		})
	}
}

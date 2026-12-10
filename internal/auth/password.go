package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)

	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("failed to generate salt: %w", err)
	}

	const (
		time      uint32 = 1
		memory    uint32 = 64 * 1024
		threads   uint8  = 2
		keyLength uint32 = 32
	)

	hashedPassword := argon2.IDKey([]byte(password), salt, time, memory, threads, keyLength)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hashedPassword)

	params := fmt.Sprintf("m=%d,t=%d,p=%d", memory, time, threads)

	return fmt.Sprintf(
		"$argon2id$v=19$%s$%s$%s",
		params,
		b64Salt,
		b64Hash,
	), nil
}

func VerifyPassword(plainPassword, encodedHashedPassword string) (bool, error) {
	hashedPasswordParts := strings.Split(encodedHashedPassword, "$")
	if len(hashedPasswordParts) != 6 {
		return false, fmt.Errorf("invalid PHC format")
	}

	if hashedPasswordParts[0] != "" || hashedPasswordParts[1] != "argon2id" || hashedPasswordParts[2] != "v=19" {
		return false, fmt.Errorf("unsupported hash format")
	}

	salt, err := base64.RawStdEncoding.DecodeString(hashedPasswordParts[4])
	if err != nil {
		return false, fmt.Errorf("invalid base64 salt: %w", err)
	}

	hash, err := base64.RawStdEncoding.DecodeString(hashedPasswordParts[5])
	if err != nil {
		return false, fmt.Errorf("invalid base64 hash: %w", err)
	}

	paramsMap, err := parseParams(hashedPasswordParts[3])

	if err != nil {
		return false, fmt.Errorf("couldn't parse params: %w", err)
	}

	keyLength := uint32(len(hash))

	if paramsMap["m"] < 8 || paramsMap["m"] > 256*1024 {
		return false, fmt.Errorf("invalid memory parameter")
	}

	if paramsMap["t"] < 1 || paramsMap["t"] > 10 {
		return false, fmt.Errorf("invalid time parameter")
	}

	if paramsMap["p"] < 1 || paramsMap["p"] > 8 {
		return false, fmt.Errorf("invalid parallelism parameter")
	}

	if len(salt) != 16 {
		return false, fmt.Errorf("invalid salt length")
	}

	if len(hash) != 32 {
		return false, fmt.Errorf("invalid hash length")
	}

	hashPlainPassword := argon2.IDKey([]byte(plainPassword), salt, uint32(paramsMap["t"]), uint32(paramsMap["m"]), uint8(paramsMap["p"]), keyLength)

	isVerified := subtle.ConstantTimeCompare(hashPlainPassword, hash) == 1

	return isVerified, nil

}

func parseParams(input string) (map[string]int, error) {
	result := make(map[string]int)

	if strings.TrimSpace(input) == "" {
		return nil, fmt.Errorf("input string is empty")
	}

	for _, pair := range strings.Split(input, ",") {
		key, rawVal, found := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		rawVal = strings.TrimSpace(rawVal)

		if !found || key == "" {
			return nil, fmt.Errorf("malformed pair: %q: expected key=value", pair)
		}

		switch key {
		case "m", "t", "p":
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("duplicate key: %q", key)
			}

			val, err := strconv.Atoi(rawVal)

			if err != nil {
				return nil, fmt.Errorf("invalid integer for key %q (%q): %w", key, rawVal, err)
			}

			result[key] = val
		default:
			return nil, fmt.Errorf("unsupported parameter: %q", key)
		}

	}

	requiredParams := []string{"m", "t", "p"}

	for _, key := range requiredParams {
		if _, exists := result[key]; !exists {
			return nil, fmt.Errorf("missing required parameter: %q", key)
		}
	}

	return result, nil
}

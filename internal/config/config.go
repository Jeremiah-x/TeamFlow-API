package config

import (
	"errors"
	"os"
)

type Config struct {
	AppEnv      string
	Port        string
	DatabaseURL string
	JWTSecret   string
}

func Load() (Config, error) {
	port := os.Getenv("PORT")
	appEnv := os.Getenv("APP_ENV")
	databaseURL := os.Getenv("DATABASE_URL")
	jwtSecret := os.Getenv("JWT_SECRET")

	if port == "" {
		port = "8080"
	}

	if appEnv == "" {
		appEnv = "development"
	}
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}

	if jwtSecret == "" {
		if appEnv == "production" {
			return Config{}, errors.New("JWT_SECRET is required in production")
		}
		jwtSecret = "dev-jwt-secret-change-in-production"
	}

	return Config{
		Port:        port,
		AppEnv:      appEnv,
		DatabaseURL: databaseURL,
		JWTSecret:   jwtSecret,
	}, nil
}

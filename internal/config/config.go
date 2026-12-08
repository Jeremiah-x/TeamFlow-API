package config

import (
	"errors"
	"os"
)

type Config struct {
	AppEnv      string
	Port        string
	DatabaseURL string
}

func Load() (Config, error) {
	port := os.Getenv("PORT")
	appEnv := os.Getenv("APP_ENV")
	databaseURL := os.Getenv("DATABASE_URL")

	if port == "" {
		port = "8080"
	}

	if appEnv == "" {
		appEnv = "development"
	}
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}

	return Config{Port: port, AppEnv: appEnv, DatabaseURL: databaseURL}, nil
}

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	defaultMaxConcurrentRequests = 2
	maxAllowedConcurrentRequests = 64
)

type Config struct {
	Address               string
	OllamaURL             string
	MaxConcurrentRequests int
	DatabaseURL           string
}

func loadConfig() (Config, error) {
	config := Config{
		Address:               "127.0.0.1:8080",
		OllamaURL:             "http://127.0.0.1:11434",
		MaxConcurrentRequests: defaultMaxConcurrentRequests,
	}

	if value := os.Getenv("OLLAMA_URL"); value != "" {
		config.OllamaURL = value
	}

	if value, exists := os.LookupEnv("MAX_CONCURRENT_REQUESTS"); exists {
		capacity, err := strconv.Atoi(strings.TrimSpace(value))

		if err != nil {
			return Config{}, fmt.Errorf("invalid MAX_CONCURRENT_REQUESTS: %w", err)
		}

		if capacity < 1 || capacity > maxAllowedConcurrentRequests {
			return Config{}, fmt.Errorf("MAX_CONCURRENT_REQUESTS must be between 1 and %d", maxAllowedConcurrentRequests)
		}

		config.MaxConcurrentRequests = capacity
	}

	config.DatabaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))

	return config, nil
}

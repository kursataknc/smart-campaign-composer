// Package config loads process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// Config is the subset of settings needed by cmd/seed (migrations and seed).
type Config struct {
	DatabaseURL string
	SeedUsers   int
	SeedRNG     int64
	// SeedForce makes cmd/seed wipe and reload even when data exists.
	SeedForce bool
}

// Load reads configuration from environment variables.
// DATABASE_URL is required; SEED_USERS defaults to 5000, SEED_RNG to 42 and
// SEED_FORCE (set to 1) enables destructive reseeding.
func Load() (Config, error) {
	cfg := Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		SeedUsers:   5000,
		SeedRNG:     42,
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("config: DATABASE_URL is required")
	}
	if v := os.Getenv("SEED_USERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return Config{}, fmt.Errorf("config: SEED_USERS must be a positive integer, got %q", v)
		}
		cfg.SeedUsers = n
	}
	if v := os.Getenv("SEED_RNG"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("config: SEED_RNG must be an integer, got %q", v)
		}
		cfg.SeedRNG = n
	}
	cfg.SeedForce = os.Getenv("SEED_FORCE") == "1"
	return cfg, nil
}

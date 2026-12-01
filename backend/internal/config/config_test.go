package config

import "testing"

func TestLoad_defaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("SEED_USERS", "")
	t.Setenv("SEED_RNG", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseURL != "postgres://x" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.SeedUsers != 5000 {
		t.Errorf("SeedUsers = %d, want 5000", cfg.SeedUsers)
	}
	if cfg.SeedRNG != 42 {
		t.Errorf("SeedRNG = %d, want 42", cfg.SeedRNG)
	}
}

func TestLoad_missingDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when DATABASE_URL is unset")
	}
}

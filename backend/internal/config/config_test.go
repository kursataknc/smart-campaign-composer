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

func TestLoad_seedForce(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	cfg, err := Load()
	if err != nil || cfg.SeedForce {
		t.Fatalf("default: force=%v err=%v, want false,nil", cfg.SeedForce, err)
	}
	t.Setenv("SEED_FORCE", "1")
	cfg, err = Load()
	if err != nil || !cfg.SeedForce {
		t.Fatalf("SEED_FORCE=1: force=%v err=%v, want true,nil", cfg.SeedForce, err)
	}
}

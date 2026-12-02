package config

import (
	"strings"
	"testing"
)

func TestLoadServer_Defaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("SERVER_ADDR", "")
	c, err := LoadServer()
	if err != nil || c.Addr != ":8080" || c.DatabaseURL != "postgres://x" {
		t.Fatalf("%+v, %v", c, err)
	}
}

func TestLoadServer_MissingDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if _, err := LoadServer(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v, want one naming DATABASE_URL", err)
	}
}

func TestLoadServer_AddrOverride(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("SERVER_ADDR", "127.0.0.1:9999")
	if c, err := LoadServer(); err != nil || c.Addr != "127.0.0.1:9999" {
		t.Fatalf("%+v, %v", c, err)
	}
}

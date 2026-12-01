package testdb

import (
	"context"
	"testing"
)

func TestNew_connects(t *testing.T) {
	pool := New(t)
	if err := pool.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	var name string
	if err := pool.QueryRow(context.Background(), "select current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if len(name) < 3 || name[:2] != "t_" {
		t.Errorf("database name = %q, want t_ prefix", name)
	}
}

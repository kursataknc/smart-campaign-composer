// Package testdb provides throwaway real Postgres databases for tests.
// The database is never mocked (CLAUDE.md hard rule 3).
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/store"
	"smartcampaign/migrations"
)

// New returns a fresh database (see NewEmpty) with every embedded migration applied.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := NewEmpty(t)
	if err := store.Migrate(context.Background(), pool, migrations.FS); err != nil {
		t.Fatalf("testdb: migrate: %v", err)
	}
	return pool
}

// NewEmpty creates a fresh database t_<random> on the server named by
// TEST_DATABASE_URL and returns a pool connected to it. Cleanup closes the pool
// and drops the database. It skips only when TEST_DATABASE_URL is unset AND
// CI_ALLOW_SKIP=1; otherwise a missing URL fails the test loudly.
func NewEmpty(t *testing.T) *pgxpool.Pool {
	t.Helper()
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		if os.Getenv("CI_ALLOW_SKIP") == "1" {
			t.Skip("TEST_DATABASE_URL not set and CI_ALLOW_SKIP=1")
		}
		t.Fatal("TEST_DATABASE_URL is not set; run `make test-backend`")
	}

	// Parse before creating anything so a bad URL cannot leak a database.
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("testdb: parse TEST_DATABASE_URL: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := newPool(ctx, adminURL, 1)
	if err != nil {
		t.Fatalf("testdb: connect admin: %v", err)
	}

	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatal(err)
	}
	name := "t_" + hex.EncodeToString(rnd[:])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close()
		t.Fatalf("testdb: create database: %v", err)
	}

	u.Path = "/" + name
	pool, err := newPool(ctx, u.String(), maxTestConns)
	if err != nil {
		t.Fatalf("testdb: connect: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_, _ = admin.Exec(cctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		admin.Close()
	})
	return pool
}

// maxTestConns bounds each test database's pool. Packages run in parallel and
// every test owns a pool; the pgx default (one connection per CPU) let a full
// run reach the server's 100-connection limit ("too many clients already").
const maxTestConns = 4

func newPool(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = maxConns
	return pgxpool.NewWithConfig(ctx, cfg)
}

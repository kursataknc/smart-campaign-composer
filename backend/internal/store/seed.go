package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/seeddata"
)

// seedLockID is the pg_advisory_xact_lock key serializing concurrent seeders.
const seedLockID int64 = 727274002

// SeedAll replaces all data with ds in one transaction: it truncates every
// table (restarting identities, so reseeding is repeatable and never
// duplicates) and bulk-loads the dataset with CopyFrom. It destroys campaigns,
// messages and LLM calls too; use SeedIfEmpty for anything that runs on startup.
func SeedAll(ctx context.Context, pool *pgxpool.Pool, ds seeddata.Dataset) error {
	_, err := seed(ctx, pool, ds, false)
	return err
}

// SeedIfEmpty loads ds only when the users table is empty and reports whether
// it did. A populated database is left untouched, so `docker compose up` never
// wipes campaigns or messages. Concurrent callers are serialized by an advisory
// lock, so at most one of them seeds.
func SeedIfEmpty(ctx context.Context, pool *pgxpool.Pool, ds seeddata.Dataset) (bool, error) {
	return seed(ctx, pool, ds, true)
}

func seed(ctx context.Context, pool *pgxpool.Pool, ds seeddata.Dataset, onlyIfEmpty bool) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("seed: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if onlyIfEmpty {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", seedLockID); err != nil {
			return false, fmt.Errorf("seed: lock: %w", err)
		}
		var populated bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&populated); err != nil {
			return false, fmt.Errorf("seed: check users: %w", err)
		}
		if populated {
			return false, nil
		}
	}

	if _, err := tx.Exec(ctx, `TRUNCATE users, channel_consents, orders, cart_events,
		campaigns, campaign_contents, llm_calls, messages, message_attempts RESTART IDENTITY CASCADE`); err != nil {
		return false, fmt.Errorf("seed: truncate: %w", err)
	}

	users := make([][]any, len(ds.Users))
	for i, u := range ds.Users {
		users[i] = []any{u.ID, u.FirstName, u.LastName, u.Email, u.Phone, u.City, u.Language, u.CreatedAt}
	}
	consents := make([][]any, len(ds.Consents))
	for i, c := range ds.Consents {
		consents[i] = []any{c.UserID, c.Channel, c.Status, c.UpdatedAt}
	}
	orders := make([][]any, len(ds.Orders))
	for i, o := range ds.Orders {
		orders[i] = []any{o.UserID, o.Total, o.PlacedAt}
	}
	events := make([][]any, len(ds.CartEvents))
	for i, e := range ds.CartEvents {
		events[i] = []any{e.UserID, e.ProductID, e.Category, e.EventType, e.OccurredAt}
	}

	// Parent table first; children reference users(id).
	steps := []struct {
		table string
		cols  []string
		rows  [][]any
	}{
		{"users", []string{"id", "first_name", "last_name", "email", "phone", "city", "language", "created_at"}, users},
		{"channel_consents", []string{"user_id", "channel", "status", "updated_at"}, consents},
		{"orders", []string{"user_id", "total", "placed_at"}, orders},
		{"cart_events", []string{"user_id", "product_id", "category", "event_type", "occurred_at"}, events},
	}
	for _, s := range steps {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{s.table}, s.cols, pgx.CopyFromRows(s.rows)); err != nil {
			return false, fmt.Errorf("seed: copy %s: %w", s.table, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("seed: commit: %w", err)
	}
	return true, nil
}

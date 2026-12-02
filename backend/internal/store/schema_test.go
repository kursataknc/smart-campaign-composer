package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/testdb"
)

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func requireSQLState(t *testing.T, err error, want string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("want PgError %s, got %v", want, err)
	}
	if pgErr.Code != want {
		t.Fatalf("SQLSTATE = %s (%s), want %s", pgErr.Code, pgErr.Message, want)
	}
}

func insertUser(t *testing.T, pool *pgxpool.Pool, id int64, email string) {
	t.Helper()
	mustExec(t, pool, `INSERT INTO users(id, first_name, last_name, email, city, created_at)
		VALUES ($1, 'Ayşe', 'Yılmaz', $2, 'Istanbul', now())`, id, email)
}

func TestSchema_messagesUniquePerCampaignUserChannel(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	insertUser(t, pool, 1, "a@example.test")
	var campaignID string
	if err := pool.QueryRow(ctx, "INSERT INTO campaigns(brief) VALUES ('b') RETURNING id").Scan(&campaignID); err != nil {
		t.Fatal(err)
	}
	const ins = `INSERT INTO messages(campaign_id, user_id, channel, rendered_body, idempotency_key)
		VALUES ($1, 1, 'sms', 'hi', $2)`
	mustExec(t, pool, ins, campaignID, "k1")
	_, err := pool.Exec(ctx, ins, campaignID, "k2") // same campaign/user/channel, different key
	requireSQLState(t, err, "23505")
}

func TestSchema_consentPrimaryKey(t *testing.T) {
	pool := testdb.New(t)
	insertUser(t, pool, 1, "a@example.test")
	const ins = `INSERT INTO channel_consents(user_id, channel, status, updated_at) VALUES (1, 'sms', 'granted', now())`
	mustExec(t, pool, ins)
	_, err := pool.Exec(context.Background(), ins)
	requireSQLState(t, err, "23505")
}

func TestSchema_duplicateEmailRejected(t *testing.T) {
	pool := testdb.New(t)
	insertUser(t, pool, 1, "dup@example.test")
	_, err := pool.Exec(context.Background(), `INSERT INTO users(id, first_name, last_name, email, city, created_at)
		VALUES (2, 'B', 'C', 'dup@example.test', 'Ankara', now())`)
	requireSQLState(t, err, "23505")
}

func TestSchema_negativeOrderTotalRejected(t *testing.T) {
	pool := testdb.New(t)
	insertUser(t, pool, 1, "a@example.test")
	_, err := pool.Exec(context.Background(),
		`INSERT INTO orders(user_id, total, placed_at) VALUES (1, -0.01, now())`)
	requireSQLState(t, err, "23514")
}

func TestSchema_idempotencyKeyUnique(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	insertUser(t, pool, 1, "a@example.test")
	var c1, c2 string
	if err := pool.QueryRow(ctx, "INSERT INTO campaigns(brief) VALUES ('1') RETURNING id").Scan(&c1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "INSERT INTO campaigns(brief) VALUES ('2') RETURNING id").Scan(&c2); err != nil {
		t.Fatal(err)
	}
	const ins = `INSERT INTO messages(campaign_id, user_id, channel, rendered_body, idempotency_key)
		VALUES ($1, 1, 'sms', 'hi', 'same-key')`
	mustExec(t, pool, ins, c1)
	_, err := pool.Exec(ctx, ins, c2) // different campaign, same key
	requireSQLState(t, err, "23505")
}

func TestSchema_queuedPartialIndexExists(t *testing.T) {
	pool := testdb.New(t)
	var def string
	err := pool.QueryRow(context.Background(), `SELECT indexdef FROM pg_indexes
		WHERE tablename = 'messages' AND indexdef ILIKE '%next_attempt_at%' AND indexdef ILIKE '%WHERE%'`).Scan(&def)
	if err != nil {
		t.Fatalf("partial index on messages not found: %v", err)
	}
	if want := "queued"; !strings.Contains(def, want) {
		t.Errorf("index def %q should filter on %q", def, want)
	}
}

func TestMigration0002_llmCallsAuditColumns(t *testing.T) {
	pool := testdb.New(t)
	for _, col := range []string{"stop_reason", "cache_read_tokens", "cache_creation_tokens"} {
		var n int
		err := pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.columns WHERE table_name = 'llm_calls' AND column_name = $1`, col).Scan(&n)
		if err != nil || n != 1 {
			t.Errorf("llm_calls.%s present = %d (err %v)", col, n, err)
		}
	}
}

func TestSchema_sendingPartialIndexExists(t *testing.T) {
	pool := testdb.New(t)
	var def string
	err := pool.QueryRow(context.Background(), `SELECT indexdef FROM pg_indexes
		WHERE tablename = 'messages' AND indexname = 'messages_sending_idx'`).Scan(&def)
	if err != nil {
		t.Fatalf("messages_sending_idx not found: %v", err)
	}
	if !strings.Contains(def, "locked_until") || !strings.Contains(def, "sending") {
		t.Errorf("index def %q should cover locked_until where status is sending", def)
	}
}

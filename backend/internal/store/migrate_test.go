package store_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"smartcampaign/internal/store"
	"smartcampaign/internal/testdb"
)

func TestMigrate_appliesInOrder(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewEmpty(t)
	fsys := fstest.MapFS{
		"0002_b.sql": {Data: []byte("insert into t(n) values (2);")},
		"0001_a.sql": {Data: []byte("create table t(id serial primary key, n int); insert into t(n) values (1);")},
	}
	if err := store.Migrate(ctx, pool, fsys); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	rows, err := pool.Query(ctx, "select n from t order by id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("rows = %v, want [1 2]", got)
	}
}

func TestMigrate_idempotent(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewEmpty(t)
	// Not idempotent SQL: applying it twice would fail on the second run.
	fsys := fstest.MapFS{"0001_a.sql": {Data: []byte("create table t(id int);")}}
	if err := store.Migrate(ctx, pool, fsys); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := store.Migrate(ctx, pool, fsys); err != nil {
		t.Fatalf("second run must apply nothing: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, "select count(*) from schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("schema_migrations rows = %d, want 1", n)
	}
}

func TestMigrate_failureRollsBackAndNamesFile(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewEmpty(t)
	fsys := fstest.MapFS{
		"0001_a.sql": {Data: []byte("create table ok(id int);")},
		"0002_b.sql": {Data: []byte("create table half(id int); this is not sql;")},
	}
	err := store.Migrate(ctx, pool, fsys)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "0002") {
		t.Errorf("error %q does not name 0002", err)
	}
	var applied []string
	rows, _ := pool.Query(ctx, "select version from schema_migrations order by version")
	defer rows.Close()
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		applied = append(applied, v)
	}
	if len(applied) != 1 || applied[0] != "0001_a.sql" {
		t.Errorf("applied = %v, want [0001_a.sql]", applied)
	}
	var exists bool
	if err := pool.QueryRow(ctx, "select to_regclass('half') is not null").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("table from failed migration must be rolled back")
	}
}

func TestMigration0003_CampaignApprovalColumns(t *testing.T) {
	pool := testdb.New(t)
	for _, col := range []string{"shown_size", "shown_sms", "shown_email", "approved_sms", "approved_email", "skipped_over_limit"} {
		var nullable, def *string
		err := pool.QueryRow(context.Background(), `SELECT is_nullable, column_default FROM information_schema.columns
			WHERE table_name = 'campaigns' AND column_name = $1`, col).Scan(&nullable, &def)
		if err != nil {
			t.Fatalf("column campaigns.%s: %v", col, err)
		}
		if col == "skipped_over_limit" && (*nullable != "NO" || def == nil || *def != "0") {
			t.Errorf("skipped_over_limit must be NOT NULL DEFAULT 0, got nullable=%v default=%v", *nullable, def)
		}
	}
}

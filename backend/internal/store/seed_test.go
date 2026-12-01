package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/seeddata"
	"smartcampaign/internal/store"
	"smartcampaign/internal/testdb"
)

var seedNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func seedDataset() seeddata.Dataset {
	return seeddata.Generate(seeddata.Config{Users: 5000, Seed: 42, Now: seedNow})
}

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func assertCounts(t *testing.T, pool *pgxpool.Pool, ds seeddata.Dataset) {
	t.Helper()
	for table, want := range map[string]int{
		"users":            len(ds.Users),
		"channel_consents": len(ds.Consents),
		"orders":           len(ds.Orders),
		"cart_events":      len(ds.CartEvents),
	} {
		if got := count(t, pool, table); got != want {
			t.Errorf("%s rows = %d, want %d", table, got, want)
		}
	}
}

func TestSeedAll_loadsCounts(t *testing.T) {
	pool := testdb.New(t)
	ds := seedDataset()
	if err := store.SeedAll(context.Background(), pool, ds); err != nil {
		t.Fatalf("SeedAll: %v", err)
	}
	assertCounts(t, pool, ds)
}

func TestSeedAll_twiceSameCounts(t *testing.T) {
	pool := testdb.New(t)
	ds := seedDataset()
	for i := 0; i < 2; i++ {
		if err := store.SeedAll(context.Background(), pool, ds); err != nil {
			t.Fatalf("SeedAll run %d: %v", i+1, err)
		}
	}
	assertCounts(t, pool, ds)
}

func TestSeedAll_clearsCampaignData(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	ds := seedDataset()
	if err := store.SeedAll(ctx, pool, ds); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, "INSERT INTO campaigns(brief) VALUES ('old')")
	if err := store.SeedAll(ctx, pool, ds); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "campaigns"); n != 0 {
		t.Errorf("campaigns after reseed = %d, want 0", n)
	}
}

// The predicate below is a test query, not production segment code.
func TestSeedAll_sampleBriefAudienceInDB(t *testing.T) {
	pool := testdb.New(t)
	if err := store.SeedAll(context.Background(), pool, seedDataset()); err != nil {
		t.Fatal(err)
	}
	var n int
	err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM users u
		JOIN channel_consents cc ON cc.user_id = u.id AND cc.channel = 'sms' AND cc.status = 'granted'
		WHERE u.city = 'Istanbul'
		  AND EXISTS (SELECT 1 FROM cart_events e WHERE e.user_id = u.id
		              AND e.event_type = 'added' AND e.occurred_at >= $1::timestamptz - interval '30 days')
		  AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.user_id = u.id
		              AND o.placed_at >= $1::timestamptz - interval '30 days')`, seedNow).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n < 50 {
		t.Fatalf("sample brief audience in DB = %d, want >= 50", n)
	}
}

func TestSeedIfEmpty_seedsOnlyOnceAndKeepsCampaigns(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	ds := seedDataset()

	seeded, err := store.SeedIfEmpty(ctx, pool, ds)
	if err != nil || !seeded {
		t.Fatalf("first call: seeded=%v err=%v, want true,nil", seeded, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO campaigns(brief) VALUES ('keep me')`); err != nil {
		t.Fatal(err)
	}

	seeded, err = store.SeedIfEmpty(ctx, pool, ds)
	if err != nil || seeded {
		t.Fatalf("second call: seeded=%v err=%v, want false,nil", seeded, err)
	}
	if got := count(t, pool, "campaigns"); got != 1 {
		t.Errorf("campaigns = %d after second SeedIfEmpty, want 1 (must not truncate)", got)
	}
	assertCounts(t, pool, ds)
}

func TestSeedAll_stillReplacesEverything(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	ds := seedDataset()
	if err := store.SeedAll(ctx, pool, ds); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO campaigns(brief) VALUES ('wipe me')`); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedAll(ctx, pool, ds); err != nil {
		t.Fatal(err)
	}
	if got := count(t, pool, "campaigns"); got != 0 {
		t.Errorf("campaigns = %d after forced SeedAll, want 0", got)
	}
}

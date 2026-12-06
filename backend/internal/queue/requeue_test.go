package queue

import (
	"context"
	"testing"
	"time"

	"smartcampaign/internal/provider"
)

func requeue(t *testing.T, f *fixture, id string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n, err := RequeueFailed(ctx, tx, id, f.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestRequeueFailed_OnlyFailedRowsOfTheCampaign(t *testing.T) {
	f := newFixture(t)
	past := f.clk.Now().Add(-time.Hour)
	id := f.campaign(t, provider.ChannelSMS, 1, 4, past) // users 1..4
	other := f.campaign(t, provider.ChannelSMS, 10, 1, past)
	f.exec(t, `UPDATE messages SET status='failed', attempts=5, last_error='boom'`)
	f.exec(t, `UPDATE messages SET status='sent' WHERE user_id=2`)
	f.exec(t, `UPDATE messages SET status='skipped' WHERE user_id=3`)
	f.exec(t, `UPDATE messages SET status='queued' WHERE user_id=4`)
	key := f.scalar(t, `SELECT idempotency_key FROM messages WHERE user_id=1`)

	if n := requeue(t, f, id); n != 1 {
		t.Fatalf("requeued %d, want 1", n)
	}
	got := f.scalar(t, `SELECT status::text||'/'||attempts||'/'||attempt_base||'/'||last_error||'/'||(next_attempt_at=$1)::text FROM messages WHERE user_id=1`, f.clk.Now())
	if got != "queued/5/5/boom/true" {
		t.Errorf("requeued row = %s, want queued/5/5/boom/true", got)
	}
	if k := f.scalar(t, `SELECT idempotency_key FROM messages WHERE user_id=1`); k != key {
		t.Errorf("idempotency key changed: %s -> %s", key, k)
	}
	rest := f.scalar(t, `SELECT string_agg(status::text||':'||attempt_base, ',' ORDER BY user_id) FROM messages WHERE user_id > 1`)
	if rest != "sent:0,skipped:0,queued:0,failed:0" {
		t.Errorf("other rows = %s", rest)
	}
	if s := f.status(t, other); s != "approved" {
		t.Errorf("other campaign = %s", s)
	}
	if n := f.scalar(t, `SELECT count(*) FROM message_attempts`); n != "0" {
		t.Errorf("requeue wrote %s attempt rows", n)
	}
}

// The second transaction waits for the first one's row locks and then sees the
// rows are no longer failed.
func TestRequeueFailed_ConcurrentRequeuesEachRowOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.campaign(t, provider.ChannelSMS, 1, 3, f.clk.Now())
	f.exec(t, `UPDATE messages SET status='failed', attempts=2`)

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	first, err := RequeueFailed(ctx, tx, id, f.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan int, 1)
	go func() {
		tx2, err := f.pool.Begin(ctx)
		if err != nil {
			t.Error(err)
			second <- -1
			return
		}
		defer func() { _ = tx2.Rollback(ctx) }()
		n, err := RequeueFailed(ctx, tx2, id, f.clk.Now())
		if err == nil {
			err = tx2.Commit(ctx)
		}
		if err != nil {
			t.Error(err)
		}
		second <- n
	}()
	select {
	case n := <-second:
		t.Fatalf("second requeue returned %d while the first was uncommitted", n)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := <-second; first != 3 || n != 0 {
		t.Fatalf("requeued %d then %d, want 3 then 0", first, n)
	}
}

// attempts is the fence token of Record, so a requeue must not reset it: a
// worker that stalled since before the requeue would match a new claim.
func TestRecord_ClaimFromBeforeARequeueIsDropped(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	old := claimOne(t, f, 10*time.Second)
	f.clk.Advance(11 * time.Second)
	if _, failed, err := f.q.Reap(ctx, 1); err != nil || failed != 1 {
		t.Fatalf("reap failed=%d err=%v", failed, err)
	}
	requeue(t, f, id)
	fresh := claimOne(t, f, time.Minute)
	if fresh.Attempts != 2 || fresh.AttemptBase != 1 {
		t.Fatalf("fresh claim attempts=%d base=%d, want 2 and 1", fresh.Attempts, fresh.AttemptBase)
	}
	ok, err := f.q.Record(ctx, old, Result{Status: StatusFailed, Outcome: "permanent", Error: "late"})
	if err != nil || ok {
		t.Fatalf("stale record applied=%v err=%v", ok, err)
	}
}

// A resent message whose worker dies: the reaper counts the tries of the new
// round only, and still fails it when the round is used up.
func TestReap_ResentMessageWithExpiredLease(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	f.exec(t, `UPDATE messages SET status='failed', attempts=3`)
	requeue(t, f, id)
	for try := 1; try <= 3; try++ {
		claimOne(t, f, 10*time.Second)
		f.clk.Advance(11 * time.Second)
		requeued, failed, err := f.q.Reap(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		wantRequeued, wantFailed := 1, 0
		if try == 3 {
			wantRequeued, wantFailed = 0, 1
		}
		if requeued != wantRequeued || failed != wantFailed {
			t.Fatalf("try %d of the new round: %d requeued, %d failed", try, requeued, failed)
		}
	}
	if got := f.scalar(t, `SELECT status::text||'/'||attempts||'/'||attempt_base FROM messages`); got != "failed/6/3" {
		t.Errorf("row = %s, want failed/6/3", got)
	}
}

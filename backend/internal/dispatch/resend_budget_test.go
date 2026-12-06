package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

func TestDispatch_ResentMessageGetsAFreshBudget(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.campaign(t, provider.ChannelSMS, 1, 1)
	fake := provider.NewFake()
	for i := 0; i < 6; i++ {
		fake.Enqueue(&provider.Error{Kind: provider.KindTransient, Status: 500, Err: errors.New("boom")})
	}
	d := e.dispatcher(t, fake, func(c *Config) { c.Policy.MaxAttempts = 3 })

	round := func() (waits []time.Duration) {
		for try := 1; try <= 3; try++ {
			if worked, err := d.RunOnce(ctx, provider.ChannelSMS); err != nil || !worked {
				t.Fatalf("try %d: worked=%v err=%v", try, worked, err)
			}
			if e.scalar(t, `SELECT status FROM messages`) != "queued" {
				return waits
			}
			var next time.Time
			if err := e.pool.QueryRow(ctx, `SELECT next_attempt_at FROM messages`).Scan(&next); err != nil {
				t.Fatal(err)
			}
			// Postgres keeps microseconds, the fake clock nanoseconds.
			waits = append(waits, next.Sub(e.clk.Now()).Round(time.Millisecond))
			e.clk.Advance(next.Sub(e.clk.Now()))
		}
		return waits
	}

	first := round()
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/3" {
		t.Fatalf("first round: %s", got)
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queue.RequeueFailed(ctx, tx, id, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	second := round()
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/6" {
		t.Fatalf("second round: %s", got)
	}
	if got := e.scalar(t, `SELECT string_agg(attempt_no::text, ',' ORDER BY id) FROM message_attempts`); got != "1,2,3,4,5,6" {
		t.Errorf("attempt numbers = %s", got)
	}
	if len(first) != 2 || len(second) != 2 || first[0] != second[0] || first[1] != second[1] {
		t.Errorf("backoff must restart: first %v, second %v", first, second)
	}
}

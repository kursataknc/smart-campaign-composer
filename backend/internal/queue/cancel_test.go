package queue

import (
	"context"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/provider"
)

func (f *fixture) setStatus(t *testing.T, id, status string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `UPDATE campaigns SET status = $2::campaign_status WHERE id = $1::uuid`, id, status); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The gate lives in the claim statement itself: a cancelled campaign's rows are
// never leased, whether or not SkipCancelled has run yet.
func TestClaim_CancelledCampaignIsNotClaimed(t *testing.T) {
	f := newFixture(t)
	id := f.campaign(t, provider.ChannelSMS, 1, 3, f.clk.Now())
	f.setStatus(t, id, "cancelled")
	got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 10, time.Minute)
	if err != nil || len(got) != 0 {
		t.Fatalf("claimed %d rows of a cancelled campaign, %v", len(got), err)
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'queued' AND attempts = 0`, id); n != 3 {
		t.Errorf("untouched queued rows = %d, want 3", n)
	}
}

// A cancelled campaign must not starve the others: its rows are filtered out
// before the LIMIT, not after.
func TestClaim_CancelledRowsDoNotUseUpTheLimit(t *testing.T) {
	f := newFixture(t)
	dead := f.campaign(t, provider.ChannelSMS, 1, 5, f.clk.Now().Add(-time.Hour))
	f.setStatus(t, dead, "cancelled")
	live := f.campaign(t, provider.ChannelSMS, 100, 2, f.clk.Now())
	got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 2, time.Minute)
	if err != nil || len(got) != 2 {
		t.Fatalf("claimed %d, %v; want the live campaign's 2", len(got), err)
	}
	for _, c := range got {
		if c.CampaignID != live {
			t.Errorf("claimed a row of campaign %s, want %s", c.CampaignID, live)
		}
	}
}

// Deterministic interleaving of the race the gate exists for. The claim reads
// the campaign as approved, then blocks on the campaign row that a cancel holds;
// the cancel commits; the claim must lose: no row of the cancelled campaign is
// leased.
func TestClaim_LosesToACancelThatCommitsFirst(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.campaign(t, provider.ChannelSMS, 1, 4, f.clk.Now())

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM campaigns WHERE id = $1::uuid FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}

	type res struct {
		n   int
		err error
	}
	done := make(chan res, 1)
	go func() {
		got, err := f.q.Claim(ctx, provider.ChannelSMS, 4, time.Minute)
		done <- res{len(got), err}
	}()
	waitUntilBlocked(t, f, "WITH picked")

	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid AND status = 'approved'`, id, f.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || r.n != 0 {
		t.Fatalf("claim leased %d rows of a campaign cancelled meanwhile, %v", r.n, r.err)
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'queued'`, id); n != 4 {
		t.Errorf("queued rows = %d, want 4", n)
	}
	if st := f.count(t, `SELECT count(*) FROM campaigns WHERE id = $1::uuid AND status = 'cancelled'`, id); st != 1 {
		t.Error("the cancel must stand")
	}
}

// The other order: the claim holds the campaign row first, so a cancel that
// arrives after it finds the campaign sending.
func TestClaim_FirstClaimWinsAgainstALaterCancel(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.campaign(t, provider.ChannelSMS, 1, 2, f.clk.Now())
	if got, err := f.q.Claim(ctx, provider.ChannelSMS, 1, time.Minute); err != nil || len(got) != 1 {
		t.Fatalf("claim: %d, %v", len(got), err)
	}
	tag, err := f.pool.Exec(ctx, `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid AND status = 'approved'`, id, f.clk.Now())
	if err != nil || tag.RowsAffected() != 0 {
		t.Fatalf("conditional cancel affected %d rows after the first claim, %v", tag.RowsAffected(), err)
	}
}

// Many workers hit a campaign's first claim at once: every row is leased once
// and the campaign ends up sending. (A worker that loses the flip comes back on
// its next poll, so the loop retries.)
func TestClaim_ConcurrentFirstClaimsLeaseEachRowOnce(t *testing.T) {
	f := newFixture(t)
	id := f.campaign(t, provider.ChannelSMS, 1, 40, f.clk.Now())
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 1, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				for _, c := range got {
					seen[c.ID]++
				}
				done := len(seen) == 40
				mu.Unlock()
				if done && len(got) == 0 {
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(seen) != 40 {
		t.Fatalf("leased %d distinct rows, want 40", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("row %d leased %d times", id, n)
		}
	}
	if f.count(t, `SELECT count(*) FROM campaigns WHERE id = $1::uuid AND status = 'sending'`, id) != 1 {
		t.Error("campaign is not sending")
	}
}

func TestSkipCancelled_SkipsOnlyQueuedRowsOfCancelledCampaigns(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	dead := f.campaign(t, provider.ChannelSMS, 1, 3, f.clk.Now())
	live := f.campaign(t, provider.ChannelSMS, 10, 2, f.clk.Now())
	f.setStatus(t, dead, "cancelled")
	n, err := f.q.SkipCancelled(ctx)
	if err != nil || n != 3 {
		t.Fatalf("skipped %d, %v; want 3", n, err)
	}
	if got := f.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped' AND last_error = 'campaign cancelled'`, dead); got != 3 {
		t.Errorf("skipped rows with the reason = %d", got)
	}
	if got := f.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'queued'`, live); got != 2 {
		t.Errorf("a live campaign's queued rows = %d, want 2", got)
	}
	if again, err := f.q.SkipCancelled(ctx); err != nil || again != 0 {
		t.Errorf("second run skipped %d, %v; want 0", again, err)
	}
	if got := f.count(t, `SELECT count(*) FROM message_attempts`); got != 0 {
		t.Errorf("attempt rows = %d: nothing was sent", got)
	}
}

func TestSweep_ScheduledCampaignWithNoRowsWaitsForItsTime(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var id string
	at := f.clk.Now().Add(time.Hour)
	if err := f.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status, send_at) VALUES ('b', 'approved', $1) RETURNING id::text`, at).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if done, err := f.q.Sweep(ctx); err != nil || len(done) != 0 {
		t.Fatalf("swept %v before the send time, %v", done, err)
	}
	f.clk.Set(at.Add(-time.Microsecond))
	if done, _ := f.q.Sweep(ctx); len(done) != 0 {
		t.Fatalf("swept %v a microsecond early", done)
	}
	f.clk.Set(at)
	if done, _ := f.q.Sweep(ctx); len(done) != 1 || done[0] != id {
		t.Fatalf("swept %v at the send time, want [%s]", done, id)
	}
}

func TestSweep_ScheduledCampaignWithWaitingRowsStaysOpen(t *testing.T) {
	f := newFixture(t)
	at := f.clk.Now().Add(time.Hour)
	id := f.campaign(t, provider.ChannelSMS, 1, 2, at)
	f.pool.Exec(context.Background(), `UPDATE campaigns SET send_at = $2 WHERE id = $1::uuid`, id, at)
	f.clk.Set(at.Add(24 * time.Hour))
	if done, _ := f.q.Sweep(context.Background()); len(done) != 0 {
		t.Fatalf("swept %v with queued rows", done)
	}
}

// waitUntilBlocked returns once a backend whose query starts with prefix waits
// on a lock; the test then knows the claim is parked on the campaign row.
func waitUntilBlocked(t *testing.T, f *fixture, prefix string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND ltrim(query, E' \n\t') LIKE $1 || '%'`, prefix).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the claim never blocked on the campaign row")
}

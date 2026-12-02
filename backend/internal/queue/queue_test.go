package queue

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/testdb"
)

// realNow is the start of every fake clock: rows are inserted with explicit
// timestamps, so no test depends on the database's now().
func realNow() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

type fixture struct {
	pool *pgxpool.Pool
	clk  *clock.Fake
	q    *Queue
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	clk := clock.NewFake(realNow())
	return &fixture{pool: pool, clk: clk, q: New(pool, clk)}
}

// campaign inserts an approved campaign with n queued messages of ch, one user
// each (ids start..start+n-1), all due at due. Users are granted consent.
func (f *fixture) campaign(t *testing.T, ch provider.Channel, start, n int, due time.Time) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := f.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status) VALUES ('b', 'approved') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.addMessages(t, id, ch, start, n, due)
	return id
}

func (f *fixture) addMessages(t *testing.T, campaignID string, ch provider.Channel, start, n int, due time.Time) {
	t.Helper()
	ctx := context.Background()
	for i := start; i < start+n; i++ {
		phone := fmt.Sprintf("+9055%08d", i)
		if _, err := f.pool.Exec(ctx, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at)
			VALUES ($1, $2, 'T', $3, $4, 'Istanbul', $5) ON CONFLICT DO NOTHING`, i, fmt.Sprintf("U%d", i), fmt.Sprintf("u%d@example.test", i), phone, due); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO channel_consents (user_id, channel, status, updated_at) VALUES ($1, $2::channel, 'granted', $3) ON CONFLICT DO NOTHING`, i, string(ch), due); err != nil {
			t.Fatal(err)
		}
		var subj *string
		if ch == provider.ChannelEmail {
			s := "subject"
			subj = &s
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_subject, rendered_body, idempotency_key, next_attempt_at)
			VALUES ($1, $2, $3::channel, $4, 'body', $5, $6)`, campaignID, i, string(ch), subj, fmt.Sprintf("%s-%d-%s", campaignID, i, ch), due); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) scalar(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var s *string
	if err := f.pool.QueryRow(context.Background(), `SELECT (`+sql+`)::text`, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if s == nil {
		return "<null>"
	}
	return *s
}

func TestClaim_OnlyDueQueuedOfChannel(t *testing.T) {
	f := newFixture(t)
	now := f.clk.Now()
	id := f.campaign(t, provider.ChannelSMS, 1, 3, now)
	f.addMessages(t, id, provider.ChannelEmail, 1, 2, now)               // other channel
	f.addMessages(t, id, provider.ChannelSMS, 10, 2, now.Add(time.Hour)) // not due yet
	if _, err := f.pool.Exec(context.Background(), `UPDATE messages SET status='sent' WHERE user_id = 1 AND channel='sms'`); err != nil {
		t.Fatal(err)
	}
	got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("claimed %d, want 2 (users 2 and 3): %+v", len(got), got)
	}
	for _, c := range got {
		if c.Channel != provider.ChannelSMS || c.Attempts != 1 || c.Key == "" || c.Body != "body" || c.CampaignID != id {
			t.Errorf("claimed = %+v", c)
		}
		if c.To != fmt.Sprintf("+9055%08d", c.UserID) {
			t.Errorf("sms recipient = %q, want the phone", c.To)
		}
	}
	if n := f.scalar(t, `SELECT count(*) FROM messages WHERE status='queued'`); n != "4" {
		t.Errorf("queued after claim = %s, want 4 (1 sms not due... 2 + 2 email)", n)
	}
}

func TestClaim_EmailUsesAddressAndSubject(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelEmail, 1, 1, f.clk.Now())
	got, err := f.q.Claim(context.Background(), provider.ChannelEmail, 5, time.Minute)
	if err != nil || len(got) != 1 {
		t.Fatalf("claim = %v, %v", got, err)
	}
	if got[0].To != "u1@example.test" || got[0].Subject != "subject" {
		t.Errorf("email claim = %+v", got[0])
	}
}

func TestClaim_SetsLeaseAndAttempts(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	if _, err := f.q.Claim(context.Background(), provider.ChannelSMS, 1, 45*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(t, `SELECT status::text||'/'||attempts||'/'||(locked_until = $1)::text FROM messages`, f.clk.Now().Add(45*time.Second)); got != "sending/1/true" {
		t.Errorf("row after claim = %s, want sending/1/true", got)
	}
}

func TestClaim_FlipsCampaignToSending(t *testing.T) {
	f := newFixture(t)
	id := f.campaign(t, provider.ChannelSMS, 1, 2, f.clk.Now())
	if s := f.scalar(t, `SELECT status FROM campaigns WHERE id=$1`, id); s != "approved" {
		t.Fatalf("precondition: %s", s)
	}
	for i := 0; i < 2; i++ { // the second claim must not fail or flip back
		if _, err := f.q.Claim(context.Background(), provider.ChannelSMS, 1, time.Minute); err != nil {
			t.Fatal(err)
		}
		if s := f.scalar(t, `SELECT status FROM campaigns WHERE id=$1`, id); s != "sending" {
			t.Errorf("after claim %d campaign = %s, want sending", i+1, s)
		}
	}
}

func TestClaim_ConcurrentWorkersNeverShareARow(t *testing.T) {
	f := newFixture(t)
	const rows = 500
	f.campaign(t, provider.ChannelSMS, 1, rows, f.clk.Now())
	var (
		mu   sync.Mutex
		seen = map[int64]int{}
		wg   sync.WaitGroup
	)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 7, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if len(got) == 0 {
					return
				}
				mu.Lock()
				for _, c := range got {
					seen[c.ID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != rows {
		t.Fatalf("claimed %d distinct rows, want %d", len(seen), rows)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("row %d claimed %d times", id, n)
		}
	}
}

func claimOne(t *testing.T, f *fixture, lease time.Duration) Claimed {
	t.Helper()
	got, err := f.q.Claim(context.Background(), provider.ChannelSMS, 1, lease)
	if err != nil || len(got) != 1 {
		t.Fatalf("claim = %v, %v", got, err)
	}
	return got[0]
}

func TestRecord_StaleClaimIsDropped(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	ctx := context.Background()

	a := claimOne(t, f, 30*time.Second) // worker A stalls
	f.clk.Advance(31 * time.Second)
	if requeued, failed, err := f.q.Reap(ctx, 5); err != nil || requeued != 1 || failed != 0 {
		t.Fatalf("reap = %d, %d, %v", requeued, failed, err)
	}
	b := claimOne(t, f, 30*time.Second) // worker B owns it now
	if b.Attempts != 2 {
		t.Fatalf("second claim attempts = %d, want 2", b.Attempts)
	}
	if ok, err := f.q.Record(ctx, b, Result{Status: StatusSent, ProviderID: "from-b", Outcome: "sent"}); err != nil || !ok {
		t.Fatalf("B record = %v, %v", ok, err)
	}
	// A wakes up and reports its own (late) failure: it must be dropped.
	ok, err := f.q.Record(ctx, a, Result{Status: StatusFailed, Outcome: "permanent", Error: "late"})
	if err != nil || ok {
		t.Fatalf("stale record applied=%v err=%v, want dropped", ok, err)
	}
	if got := f.scalar(t, `SELECT status::text||'/'||provider_message_id FROM messages`); got != "sent/from-b" {
		t.Errorf("row = %s, want B's result to stand", got)
	}
	if n := f.scalar(t, `SELECT count(*) FROM message_attempts WHERE outcome = 'permanent'`); n != "0" {
		t.Errorf("stale result wrote %s attempt rows", n)
	}
}

func TestRecord_SentWritesAttemptAndSentAt(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	c := claimOne(t, f, time.Minute)
	ok, err := f.q.Record(context.Background(), c, Result{Status: StatusSent, ProviderID: "m-1", Outcome: "sent", HTTPStatus: 200, Latency: 12 * time.Millisecond})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := f.scalar(t, `SELECT status::text||'/'||provider_message_id||'/'||(sent_at = $1)::text||'/'||coalesce(locked_until::text,'null') FROM messages`, f.clk.Now()); got != "sent/m-1/true/null" {
		t.Errorf("message = %s", got)
	}
	if got := f.scalar(t, `SELECT attempt_no||'/'||outcome||'/'||http_status||'/'||latency_ms FROM message_attempts`); got != "1/sent/200/12" {
		t.Errorf("attempt = %s", got)
	}
}

func TestRecord_RetryRequeuesWithNextAt(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	ctx := context.Background()
	c := claimOne(t, f, time.Minute)
	next := f.clk.Now().Add(5 * time.Second)
	if ok, err := f.q.Record(ctx, c, Result{Status: StatusQueued, NextAt: next, Outcome: "rate_limited", HTTPStatus: 429, Error: "slow down"}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := f.scalar(t, `SELECT status::text||'/'||(next_attempt_at = $1)::text||'/'||last_error||'/'||coalesce(locked_until::text,'null') FROM messages`, next); got != "queued/true/slow down/null" {
		t.Errorf("row = %s", got)
	}
	if got, _ := f.q.Claim(ctx, provider.ChannelSMS, 5, time.Minute); len(got) != 0 {
		t.Fatalf("claimed %d before next_attempt_at", len(got))
	}
	f.clk.Advance(5 * time.Second)
	got, err := f.q.Claim(ctx, provider.ChannelSMS, 5, time.Minute)
	if err != nil || len(got) != 1 || got[0].Attempts != 2 {
		t.Fatalf("claim after wait = %+v, %v", got, err)
	}
}

func TestReap_RequeuesThenFailsAtMaxAttempts(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	ctx := context.Background()
	for round := 1; round <= 3; round++ {
		claimOne(t, f, 10*time.Second)
		f.clk.Advance(11 * time.Second)
		requeued, failed, err := f.q.Reap(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		wantRequeued, wantFailed := 1, 0
		if round == 3 {
			wantRequeued, wantFailed = 0, 1
		}
		if requeued != wantRequeued || failed != wantFailed {
			t.Fatalf("round %d reap = %d requeued, %d failed", round, requeued, failed)
		}
	}
	if got := f.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/3" {
		t.Errorf("row = %s, want failed/3", got)
	}
	if got := f.scalar(t, `SELECT left(last_error, 10) FROM messages`); got != "ambiguous:" {
		t.Errorf("last_error = %s, want it to start with ambiguous:", got)
	}
	if n := f.scalar(t, `SELECT count(*) FROM message_attempts WHERE outcome = 'lease_expired'`); n != "3" {
		t.Errorf("lease_expired attempts = %s, want 3", n)
	}
}

func TestReap_LeavesLiveLeasesAlone(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	claimOne(t, f, time.Minute)
	f.clk.Advance(30 * time.Second)
	if r, fl, err := f.q.Reap(context.Background(), 5); err != nil || r != 0 || fl != 0 {
		t.Fatalf("reap = %d, %d, %v", r, fl, err)
	}
}

func TestConsent_MissingRowIsNotGranted(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	ctx := context.Background()
	if ok, err := f.q.Consent(ctx, 1, provider.ChannelSMS); err != nil || !ok {
		t.Fatalf("granted = %v, %v", ok, err)
	}
	if ok, err := f.q.Consent(ctx, 1, provider.ChannelEmail); err != nil || ok {
		t.Fatalf("no row = %v, %v, want false", ok, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE channel_consents SET status='revoked'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.q.Consent(ctx, 1, provider.ChannelSMS); err != nil || ok {
		t.Fatalf("revoked = %v, %v, want false", ok, err)
	}
}

// A row locked by another transaction must be skipped, not waited for: this is
// what lets many workers (and processes) share one queue without blocking.
func TestClaim_SkipsRowsLockedByAnotherTransaction(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 3, f.clk.Now())
	tx, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(context.Background(), `SELECT id FROM messages WHERE user_id = 1 FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := f.q.Claim(ctx, provider.ChannelSMS, 5, time.Minute)
	if err != nil {
		t.Fatalf("claim blocked on a locked row: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("claimed %d, want the 2 unlocked rows", len(got))
	}
}

// Release hands a claimed-but-never-sent message back (shutdown while waiting
// for a rate-limit token): no attempt was made, so none is counted, and no
// attempt row is written.
func TestRelease_ReturnsTheMessageWithoutCountingAnAttempt(t *testing.T) {
	f := newFixture(t)
	f.campaign(t, provider.ChannelSMS, 1, 1, f.clk.Now())
	c := claimOne(t, f, time.Minute)
	ok, err := f.q.Release(context.Background(), c)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := f.scalar(t, `SELECT status::text||'/'||attempts||'/'||coalesce(locked_until::text,'null') FROM messages`); got != "queued/0/null" {
		t.Errorf("row = %s, want queued/0/null", got)
	}
	if n := f.scalar(t, `SELECT count(*) FROM message_attempts`); n != "0" {
		t.Errorf("release wrote %s attempt rows", n)
	}
	if again, _ := f.q.Release(context.Background(), c); again {
		t.Error("a second release of the same claim must be a no-op")
	}
}

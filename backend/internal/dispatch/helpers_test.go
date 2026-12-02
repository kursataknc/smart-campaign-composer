package dispatch

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
	"smartcampaign/internal/testdb"
)

type env struct {
	pool *pgxpool.Pool
	clk  *clock.Fake
	q    *queue.Queue
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	clk := clock.NewFake(time.Now().UTC().Truncate(time.Millisecond))
	return &env{pool: pool, clk: clk, q: queue.New(pool, clk)}
}

// campaign inserts an approved campaign with n queued messages of ch for users
// start..start+n-1 (consent granted), due now.
func (e *env) campaign(t *testing.T, ch provider.Channel, start, n int) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status) VALUES ('b', 'approved') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.addMessages(t, id, ch, start, n)
	return id
}

func (e *env) addMessages(t *testing.T, campaignID string, ch provider.Channel, start, n int) {
	t.Helper()
	ctx := context.Background()
	now := e.clk.Now()
	for i := start; i < start+n; i++ {
		if _, err := e.pool.Exec(ctx, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at)
			VALUES ($1, $2, 'T', $3, $4, 'Istanbul', $5) ON CONFLICT DO NOTHING`, i, fmt.Sprintf("U%d", i), fmt.Sprintf("u%d@example.test", i), fmt.Sprintf("+9055%08d", i), now); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO channel_consents (user_id, channel, status, updated_at) VALUES ($1, $2::channel, 'granted', $3) ON CONFLICT DO NOTHING`, i, string(ch), now); err != nil {
			t.Fatal(err)
		}
		var subj *string
		if ch == provider.ChannelEmail {
			s := "subject"
			subj = &s
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_subject, rendered_body, idempotency_key, next_attempt_at)
			VALUES ($1, $2, $3::channel, $4, 'body', $5, $6)`, campaignID, i, string(ch), subj, fmt.Sprintf("key-%s-%d-%s", campaignID, i, ch), now); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) scalar(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var s *string
	if err := e.pool.QueryRow(context.Background(), `SELECT (`+sql+`)::text`, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if s == nil {
		return "<null>"
	}
	return *s
}

// advanceSleep is a Sleeper that moves the fake clock instead of waiting.
func (e *env) advanceSleep(_ context.Context, d time.Duration) error {
	e.clk.Advance(d)
	return nil
}

func (e *env) config() Config {
	return Config{
		Workers: 4, RatePerSec: 100000,
		Lease: time.Minute, SendTimeout: 2 * time.Second, IdlePoll: 5 * time.Millisecond,
		Policy:    Policy{MaxAttempts: 5, BackoffBase: time.Second, BackoffMax: 30 * time.Second},
		ReapEvery: 10 * time.Millisecond, SweepEvery: 10 * time.Millisecond,
	}
}

func (e *env) dispatcher(t *testing.T, s provider.Sender, mod ...func(*Config)) *Dispatcher {
	t.Helper()
	cfg := e.config()
	for _, m := range mod {
		m(&cfg)
	}
	d, err := New(e.q, s, e.clk, cfg, func() float64 { return 0 }, e.advanceSleep)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// drain runs RunOnce for ch until the queue has nothing due.
func drain(t *testing.T, d *Dispatcher, ch provider.Channel) int {
	t.Helper()
	n := 0
	for {
		worked, err := d.RunOnce(context.Background(), ch)
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return n
		}
		n++
	}
}

// countingSender counts Send calls per idempotency key. provider.Fake.Accepted
// dedupes by key, so on its own it would hide a double claim.
type countingSender struct {
	inner provider.Sender
	mu    sync.Mutex
	calls map[string]int
}

func newCounting(inner provider.Sender) *countingSender {
	return &countingSender{inner: inner, calls: map[string]int{}}
}

func (c *countingSender) Send(ctx context.Context, m provider.Message) (provider.Result, error) {
	c.mu.Lock()
	c.calls[m.IdempotencyKey]++
	c.mu.Unlock()
	return c.inner.Send(ctx, m)
}

func (c *countingSender) total() (keys, calls int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, n := range c.calls {
		calls += n
	}
	return len(c.calls), calls
}

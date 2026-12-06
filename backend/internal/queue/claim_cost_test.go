package queue

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"

	"smartcampaign/internal/provider"
)

// TestClaimCost prices one single-row claim against a backlog, the statement
// every worker runs for every send. It measures; it asserts nothing, and runs
// only with CLAIM_COST=1 (`CLAIM_COST=1 go test ./internal/queue -run
// TestClaimCost -v`). It exists to put a number on the campaign gate inside
// claimSQL (ADR-0012): the figures are in the ADR.
func TestClaimCost(t *testing.T) {
	if os.Getenv("CLAIM_COST") != "1" {
		t.Skip("set CLAIM_COST=1 to measure")
	}
	const backlog, claims = 20000, 3000
	for _, status := range []string{"sending", "approved"} {
		f := newFixture(t)
		ctx := context.Background()
		var id string
		if err := f.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status) VALUES ('b', $1::campaign_status) RETURNING id::text`, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at)
			SELECT i, 'U', 'T', 'u' || i || '@example.test', '+9055' || lpad(i::text, 8, '0'), 'Istanbul', now() FROM generate_series(1, $1) i`, backlog); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key, next_attempt_at)
			SELECT $1::uuid, i, 'sms', 'body', $1 || '-' || i, $2 FROM generate_series(1, $3) i`, id, f.clk.Now(), backlog); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `ANALYZE messages`); err != nil {
			t.Fatal(err)
		}
		var d []time.Duration
		for i := 0; i < claims; i++ {
			start := time.Now()
			got, err := f.q.Claim(ctx, provider.ChannelSMS, 1, time.Minute)
			if err != nil || len(got) != 1 {
				t.Fatalf("claim %d: %v, %d rows", i, err, len(got))
			}
			d = append(d, time.Since(start))
		}
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		var sum time.Duration
		for _, x := range d {
			sum += x
		}
		t.Logf("campaign %-9s backlog %d: mean %v  p50 %v  p95 %v  p99 %v", status, backlog, sum/time.Duration(len(d)), d[len(d)/2], d[len(d)*95/100], d[len(d)*99/100])
	}
}

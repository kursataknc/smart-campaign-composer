package metrics

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/dispatch"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/testdb"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// seed: campaign A (sending): sms sent 2, sms queued due 1, sms queued later 1,
// email failed 1; campaign B (completed): every message skipped; campaign C
// (completed): no messages, skipped_over_limit 2; campaign D (draft).
func seed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO campaigns (id, brief, status) VALUES
		('00000000-0000-4000-8000-00000000000a', 'a', 'sending'),
		('00000000-0000-4000-8000-00000000000b', 'b', 'completed'),
		('00000000-0000-4000-8000-00000000000c', 'c', 'completed'),
		('00000000-0000-4000-8000-00000000000d', 'd', 'draft')`)
	exec(t, pool, `UPDATE campaigns SET skipped_over_limit = 2 WHERE brief = 'c'`)
	for i := 1; i <= 6; i++ {
		exec(t, pool, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at) VALUES ($1,'U','T',$2,$3,'Istanbul',$4)`,
			i, fmt.Sprintf("u%d@example.test", i), fmt.Sprintf("+9055%08d", i), now)
	}
	add := func(campaign string, user int, ch, status string, due time.Time) {
		exec(t, pool, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, status, idempotency_key, next_attempt_at)
			VALUES ($1::uuid, $2, $3::channel, 'b', $4::message_status, $5, $6)`, campaign, user, ch, status, fmt.Sprintf("k-%s-%d-%s", campaign[len(campaign)-1:], user, ch), due)
	}
	a := "00000000-0000-4000-8000-00000000000a"
	add(a, 1, "sms", "sent", now)
	add(a, 2, "sms", "sent", now)
	add(a, 3, "sms", "queued", now.Add(-time.Minute)) // due
	add(a, 4, "sms", "queued", now.Add(time.Hour))    // not due yet
	add(a, 5, "email", "failed", now)
	b := "00000000-0000-4000-8000-00000000000b"
	add(b, 1, "sms", "skipped", now)
	add(b, 1, "email", "skipped", now)
	// attempts: 2 sent + 1 rate_limited + 1 transient + 1 lease_expired
	var ids []int64
	rows, err := pool.Query(context.Background(), `SELECT id FROM messages ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for i, outcome := range []string{"sent", "sent", "rate_limited", "transient", "lease_expired"} {
		exec(t, pool, `INSERT INTO message_attempts (message_id, attempt_no, outcome, at) VALUES ($1, 1, $2, $3)`, ids[i], outcome, now)
	}
}

func scrape(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("status %d content type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	return rec.Body.String()
}

func TestMetrics_ReflectsRealRows(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	out := scrape(t, New(pool, clock.NewFake(now), nil))
	for _, want := range []string{
		`composer_messages{channel="sms",status="sent"} 2`,
		`composer_messages{channel="sms",status="queued"} 2`,
		`composer_messages{channel="sms",status="skipped"} 1`,
		`composer_messages{channel="email",status="failed"} 1`,
		`composer_messages{channel="email",status="sending"} 0`, // zero-filled
		`composer_queue_depth{channel="sms"} 1`,                 // only the due one
		`composer_queue_depth{channel="email"} 0`,
		`composer_message_attempts_total{channel="sms",outcome="sent"} 2`,
		`composer_provider_errors_total{channel="sms",outcome="rate_limited"} 1`,
		`composer_provider_errors_total{channel="sms",outcome="transient"} 1`,
		`composer_lease_reclaims_total 1`,
		`composer_campaigns{status="sending"} 1`,
		`composer_campaigns{status="completed"} 2`,
		`composer_campaigns{status="draft"} 1`,
		`composer_campaigns_all_skipped 2`, // B (every row skipped) and C (nothing left, 2 over limit)
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing line %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "composer_stale_results_total") || strings.Contains(out, "composer_ratelimiter") {
		t.Error("process-local metrics must be absent when no dispatcher runs here (API-only role)")
	}
}

var (
	sample = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*(\{[a-z_]+="[^"\\]*"(,[a-z_]+="[^"\\]*")*\})? -?[0-9]+(\.[0-9]+)?(e[+-]?[0-9]+)?$`)
	help   = regexp.MustCompile(`^# HELP [a-zA-Z_:][a-zA-Z0-9_:]* .+$`)
	typ    = regexp.MustCompile(`^# TYPE [a-zA-Z_:][a-zA-Z0-9_:]* (counter|gauge)$`)
)

func TestMetrics_IsValidExpositionFormat(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	local := func() dispatch.Stats {
		return dispatch.Stats{StaleResults: 3, Limiters: map[provider.Channel]dispatch.LimiterStats{provider.ChannelSMS: {Waits: 4, Total: 1500 * time.Millisecond}}}
	}
	out := scrape(t, New(pool, clock.NewFake(now), local))
	declared := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		switch {
		case help.MatchString(line):
		case typ.MatchString(line):
			declared[strings.Fields(line)[2]] = true
		case sample.MatchString(line):
			name := line
			if i := strings.IndexAny(line, "{ "); i >= 0 {
				name = line[:i]
			}
			if !declared[name] {
				t.Errorf("sample before its # TYPE: %q", line)
			}
		default:
			t.Errorf("invalid exposition line: %q", line)
		}
	}
	for _, want := range []string{
		`composer_stale_results_total 3`,
		`composer_ratelimiter_wait_seconds_total{channel="sms"} 1.5`,
		`composer_ratelimiter_waits_total{channel="sms"} 4`,
		`composer_ratelimiter_wait_seconds_total{channel="email"} 0`,
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing %q", want)
		}
	}
}

func TestMetrics_DatabaseDownIs503(t *testing.T) {
	pool := testdb.New(t)
	h := New(pool, clock.NewFake(now), nil)
	pool.Close()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 (a half-empty scrape would look like zero traffic)", rec.Code)
	}
}

// The gauge shares the Progress rule: a skipped message with an ambiguous
// attempt in its history may have been delivered, so its campaign is not
// "all skipped".
func TestMetrics_AllSkippedIgnoresCampaignsWithAmbiguousHistory(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	exec(t, pool, `INSERT INTO message_attempts (message_id, attempt_no, outcome, at)
		SELECT id, 1, 'timeout_ambiguous', $1 FROM messages WHERE status = 'skipped'`, now)
	out := scrape(t, New(pool, clock.NewFake(now), nil))
	if !strings.Contains(out, "composer_campaigns_all_skipped 1\n") { // only C (no rows, 2 over limit) is left
		t.Errorf("want composer_campaigns_all_skipped 1 in:\n%s", out)
	}
}

// A scheduled campaign's rows are queued but not due: they are in the message
// gauge and not in the depth, until the send time arrives.
func TestMetrics_ScheduledRowsAreNotQueueDepth(t *testing.T) {
	pool := testdb.New(t)
	exec(t, pool, `INSERT INTO campaigns (id, brief, status, send_at) VALUES ('10000000-0000-0000-0000-000000000001', 's', 'approved', $1)`, now.Add(time.Hour))
	exec(t, pool, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at)
		SELECT i, 'U', 'T', 'u' || i || '@example.test', '+9055' || lpad(i::text, 8, '0'), 'Istanbul', $1 FROM generate_series(1, 3) i`, now)
	exec(t, pool, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key, next_attempt_at)
		SELECT '10000000-0000-0000-0000-000000000001', i, 'sms', 'b', 'k' || i, $1 FROM generate_series(1, 3) i`, now.Add(time.Hour))
	before := scrape(t, New(pool, clock.NewFake(now), nil))
	for _, want := range []string{`composer_messages{channel="sms",status="queued"} 3`, `composer_queue_depth{channel="sms"} 0`, `composer_campaigns{status="approved"} 1`} {
		if !strings.Contains(before, want+"\n") {
			t.Errorf("before the send time: missing %q in:\n%s", want, before)
		}
	}
	after := scrape(t, New(pool, clock.NewFake(now.Add(time.Hour)), nil))
	if !strings.Contains(after, `composer_queue_depth{channel="sms"} 3`+"\n") {
		t.Errorf("at the send time the depth should be 3:\n%s", after)
	}
}

// A cancel skips every row; that is not "every recipient was skipped".
func TestMetrics_CancelledCampaignIsNotAllSkipped(t *testing.T) {
	pool := testdb.New(t)
	exec(t, pool, `INSERT INTO campaigns (id, brief, status, send_at, cancelled_at) VALUES ('10000000-0000-0000-0000-000000000002', 'c', 'cancelled', $1, $2)`, now.Add(time.Hour), now)
	exec(t, pool, `INSERT INTO users (id, first_name, last_name, email, phone, city, created_at) VALUES (1, 'U', 'T', 'u@example.test', '+905500000001', 'Istanbul', $1)`, now)
	exec(t, pool, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key, status, last_error)
		VALUES ('10000000-0000-0000-0000-000000000002', 1, 'sms', 'b', 'k1', 'skipped', 'campaign cancelled')`)
	out := scrape(t, New(pool, clock.NewFake(now), nil))
	for _, want := range []string{`composer_campaigns_all_skipped 0`, `composer_campaigns{status="cancelled"} 1`, `composer_messages{channel="sms",status="skipped"} 1`} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

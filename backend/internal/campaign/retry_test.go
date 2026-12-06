package campaign

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"smartcampaign/internal/queue"
)

// campaignWithMessages inserts a campaign in status with one sms message per
// given message status; every message has used 5 attempts.
func campaignWithMessages(t *testing.T, e *env, status string, messages ...string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status) VALUES ('b', $1::campaign_status) RETURNING id::text`, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := e.count(t, `SELECT coalesce(max(id), 0)::int FROM users`)
	for i, st := range messages {
		uid := int64(base + i + 1)
		addUser(t, e.pool, userSpec{ID: uid, SMS: "granted"})
		if _, err := e.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, status, attempts, idempotency_key, next_attempt_at)
			VALUES ($1::uuid, $2, 'sms', 'body', $3::message_status, 5, $4, $5)`, id, uid, st, fmt.Sprintf("%s-%d", id, uid), e.clk.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (e *env) state(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := e.pool.QueryRow(context.Background(), `SELECT c.status::text || ' ' || coalesce((SELECT string_agg(m.status::text || ':' || m.attempt_base, ',' ORDER BY m.id) FROM messages m WHERE m.campaign_id = c.id), '')
		FROM campaigns c WHERE c.id = $1::uuid`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRetryFailed_RequeuesAndReopens(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed", "sent", "failed", "skipped")
	n, c, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{})
	if err != nil || n != 2 || c.Status != StatusSending {
		t.Fatalf("n=%d status=%s err=%v", n, c.Status, err)
	}
	if got := e.state(t, id); got != "sending queued:5,sent:0,queued:5,skipped:0" {
		t.Errorf("state = %s", got)
	}
}

func TestRetryFailed_NothingFailedChangesNothing(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "sent", "skipped")
	n, c, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{})
	if err != nil || n != 0 || c.Status != StatusCompleted {
		t.Fatalf("n=%d status=%s err=%v", n, c.Status, err)
	}
}

func TestRetryFailed_WrongStateIsRefused(t *testing.T) {
	e := newEnv(t)
	for _, status := range []string{"draft", "approved", "sending", "cancelled"} {
		id := campaignWithMessages(t, e, status, "failed")
		if _, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{}); !errors.Is(err, ErrInvalidState) {
			t.Errorf("%s: err = %v, want ErrInvalidState", status, err)
		}
		if got := e.state(t, id); got != status+" failed:0" {
			t.Errorf("%s: state = %s", status, got)
		}
	}
}

func TestRetryFailed_NotFound(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"nope", "00000000-0000-0000-0000-000000000000"} {
		if _, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestRetryFailed_ConcurrentDouble(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed", "failed", "failed")
	type result struct {
		n   int
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{})
			results <- result{n, err}
		}()
	}
	close(start)
	won, refused := 0, 0
	for i := 0; i < 2; i++ {
		switch r := <-results; {
		case r.err == nil && r.n == 3:
			won++
		case errors.Is(r.err, ErrInvalidState):
			refused++
		default:
			t.Errorf("n=%d err=%v", r.n, r.err)
		}
	}
	if won != 1 || refused != 1 {
		t.Fatalf("won=%d refused=%d, want one of each", won, refused)
	}
	if got := e.state(t, id); got != "sending queued:5,queued:5,queued:5" {
		t.Errorf("state = %s", got)
	}
}

// Only the row lock makes this call see the other transaction's status: without
// it, it reads "completed" and goes on.
func TestRetryFailed_WaitsForTheCampaignLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "failed")
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'sending' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("returned %v while the campaign row was locked", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrInvalidState) {
		t.Fatalf("err = %v, want ErrInvalidState", err)
	}
}

func TestRetryFailed_SweepRunningAlongsideNeverCompletesOverQueuedRows(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	q := queue.New(e.pool, e.clk)
	for i := 0; i < 20; i++ {
		id := campaignWithMessages(t, e, "completed", "failed")
		stop := make(chan struct{})
		swept := make(chan struct{})
		go func() {
			defer close(swept)
			for {
				if _, err := q.Sweep(ctx); err != nil {
					t.Error(err)
					return
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
		if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{}); err != nil {
			t.Fatal(err)
		}
		close(stop)
		<-swept
		if got := e.state(t, id); got != "sending queued:5" {
			t.Fatalf("round %d: %s", i, got)
		}
	}
}

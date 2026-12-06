package campaign

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// markAmbiguous gives the first failed message of the campaign an attempt that
// may have delivered it, followed by a clean failure (the failed view must look
// at every attempt, not only the last).
func markAmbiguous(t *testing.T, e *env, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO message_attempts (message_id, attempt_no, outcome)
		SELECT m.id, 1, 'timeout_ambiguous' FROM messages m WHERE m.campaign_id = $1::uuid AND m.status = 'failed' ORDER BY m.id LIMIT 1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO message_attempts (message_id, attempt_no, outcome, http_status)
		SELECT m.id, 2, 'transient', 500 FROM messages m WHERE m.campaign_id = $1::uuid AND m.status = 'failed' ORDER BY m.id LIMIT 1`, id); err != nil {
		t.Fatal(err)
	}
}

func setRounds(t *testing.T, e *env, id string, n int) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET retry_rounds = $2 WHERE id = $1::uuid`, id, n); err != nil {
		t.Fatal(err)
	}
}

func rounds(t *testing.T, e *env, id string) int {
	t.Helper()
	return e.count(t, `SELECT retry_rounds FROM campaigns WHERE id = $1::uuid`, id)
}

// refail puts the campaign back in the state a finished round leaves: every
// message failed again, campaign completed.
func refail(t *testing.T, e *env, id string) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`UPDATE messages SET status = 'failed' WHERE campaign_id = $1::uuid`,
		`UPDATE campaigns SET status = 'completed' WHERE id = $1::uuid`,
	} {
		if _, err := e.pool.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetryFailed_AmbiguousWithoutConfirmationIsRefusedAndQueuesNothing(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed", "failed")
	markAmbiguous(t, e, id)
	n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0})
	if !errors.Is(err, ErrRetryConfirmation) || n != 0 {
		t.Fatalf("n=%d err=%v, want ErrRetryConfirmation", n, err)
	}
	if got := e.state(t, id); got != "completed failed:0,failed:0" {
		t.Errorf("state = %s: nothing may be queued", got)
	}
	if r := rounds(t, e, id); r != 0 {
		t.Errorf("retry_rounds = %d, want 0", r)
	}
}

func TestRetryFailed_AmbiguousWithConfirmationRequeues(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed", "failed")
	markAmbiguous(t, e, id)
	n, c, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0, ConfirmAmbiguous: true})
	if err != nil || n != 2 || c.Status != StatusSending {
		t.Fatalf("n=%d status=%s err=%v", n, c.Status, err)
	}
	if r := rounds(t, e, id); r != 1 {
		t.Errorf("retry_rounds = %d, want 1", r)
	}
}

func TestRetryFailed_NoAmbiguousNeedsNoConfirmation(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed")
	if n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0}); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestRetryFailed_ConfirmWithoutAmbiguousIsAccepted(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed")
	if n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0, ConfirmAmbiguous: true}); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

// Rounds 0, 1 and 2 pass; the fourth, round 3, is refused. The counter and the
// rows stay as they were.
func TestRetryFailed_RoundLimit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "failed")
	for r := 0; r < MaxRetryRounds; r++ {
		if n, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: r}); err != nil || n != 1 {
			t.Fatalf("round %d: n=%d err=%v", r, n, err)
		}
		refail(t, e, id)
	}
	n, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: MaxRetryRounds, ConfirmAmbiguous: true})
	if !errors.Is(err, ErrRetryLimit) || n != 0 {
		t.Fatalf("round %d: n=%d err=%v, want ErrRetryLimit", MaxRetryRounds, n, err)
	}
	if r := rounds(t, e, id); r != MaxRetryRounds {
		t.Errorf("retry_rounds = %d, want %d", r, MaxRetryRounds)
	}
	if got := e.state(t, id); got != "completed failed:5" {
		t.Errorf("state = %s", got)
	}
}

// The limit is checked before anything is requeued, so with nothing failed the
// campaign still answers "no rounds left" instead of 200 with 0.
func TestRetryFailed_LimitAppliesEvenWithNothingFailed(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "sent")
	setRounds(t, e, id, MaxRetryRounds)
	if _, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: MaxRetryRounds}); !errors.Is(err, ErrRetryLimit) {
		t.Fatalf("err = %v, want ErrRetryLimit", err)
	}
}

// A stale round beats the limit and the confirmation: an old tab is told to
// reload before it is told anything else, and confirming cannot bypass it.
func TestRetryFailed_StaleRound(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "failed")
	markAmbiguous(t, e, id)
	for _, confirm := range []bool{false, true} {
		if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 1, ConfirmAmbiguous: confirm}); !errors.Is(err, ErrRetryRoundStale) {
			t.Errorf("round 1 on a campaign at 0, confirm=%v: err = %v", confirm, err)
		}
	}
	setRounds(t, e, id, 1)
	if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 0, ConfirmAmbiguous: true}); !errors.Is(err, ErrRetryRoundStale) {
		t.Errorf("round 0 on a campaign at 1: err = %v", err)
	}
	setRounds(t, e, id, MaxRetryRounds)
	if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 0}); !errors.Is(err, ErrRetryRoundStale) {
		t.Errorf("stale round at the limit: err = %v, want ErrRetryRoundStale", err)
	}
	if got := e.state(t, id); got != "completed failed:0" {
		t.Errorf("state = %s: nothing may be queued", got)
	}
}

func TestRetryFailed_NegativeRoundIsStale(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed")
	if _, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: -1}); !errors.Is(err, ErrRetryRoundStale) {
		t.Fatalf("err = %v", err)
	}
}

// Two tabs with the same view: one resend happens, the counter moves once.
func TestRetryFailed_ConcurrentSameRoundCountsOnce(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed", "failed", "failed")
	markAmbiguous(t, e, id)
	const callers = 8
	type result struct {
		n   int
		err error
	}
	start := make(chan struct{})
	results := make(chan result, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0, ConfirmAmbiguous: true})
			results <- result{n, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	won := 0
	for r := range results {
		switch {
		case r.err == nil && r.n == 3:
			won++
		case errors.Is(r.err, ErrInvalidState), errors.Is(r.err, ErrRetryRoundStale):
		default:
			t.Errorf("n=%d err=%v", r.n, r.err)
		}
	}
	if won != 1 {
		t.Fatalf("%d calls won, want exactly one", won)
	}
	if r := rounds(t, e, id); r != 1 {
		t.Errorf("retry_rounds = %d, want 1", r)
	}
}

func TestFailed_ReportsTheRetryRound(t *testing.T) {
	e := newEnv(t)
	id := campaignWithMessages(t, e, "completed", "failed")
	setRounds(t, e, id, 2)
	p, err := e.svc.Failed(context.Background(), id, FailedOptions{Limit: 10})
	if err != nil || p.RetryRound != 2 || p.MaxRetryRounds != MaxRetryRounds {
		t.Fatalf("page = %+v err=%v", p, err)
	}
}

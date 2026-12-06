package dispatch

import (
	"context"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

// scheduled inserts an approved campaign whose n sms messages become due at at
// (what Approve does with a send time), and returns its id.
func (e *env) scheduled(t *testing.T, start, n int, at time.Time) string {
	t.Helper()
	id := e.campaign(t, sms, start, n)
	if _, err := e.pool.Exec(context.Background(), `UPDATE messages SET next_attempt_at = $2 WHERE campaign_id = $1::uuid`, id, at); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET send_at = $2 WHERE id = $1::uuid`, id, at); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) campaignStatus(t *testing.T, id string) string {
	t.Helper()
	return e.scalar(t, `SELECT status FROM campaigns WHERE id = $1::uuid`, id)
}

func TestScheduled_NothingIsSentBeforeItsTime(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 5, at)
	counter := newCounting(provider.NewFake())
	d := e.dispatcher(t, counter)
	for _, now := range []time.Time{e.clk.Now(), at.Add(-time.Minute), at.Add(-time.Microsecond)} {
		e.clk.Set(now)
		if n := drain(t, d, sms); n != 0 {
			t.Fatalf("at %v: %d messages sent before the send time", now, n)
		}
	}
	if _, calls := counter.total(); calls != 0 {
		t.Errorf("provider calls = %d, want 0", calls)
	}
	if s := e.campaignStatus(t, id); s != "approved" {
		t.Errorf("status = %s, want approved", s)
	}
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'queued' AND attempts = 0`, id); n != "5" {
		t.Errorf("untouched queued rows = %s, want 5", n)
	}
}

func TestScheduled_SentOnceAtItsTime(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 5, at)
	counter := newCounting(provider.NewFake())
	d := e.dispatcher(t, counter)
	e.clk.Set(at)
	if n := drain(t, d, sms); n != 5 {
		t.Fatalf("sent %d at the send time, want 5", n)
	}
	if s := e.campaignStatus(t, id); s != "sending" {
		t.Errorf("status = %s, want sending", s)
	}
	if done, err := e.q.Sweep(context.Background()); err != nil || len(done) != 1 || done[0] != id {
		t.Fatalf("sweep = %v, %v", done, err)
	}
	if keys, calls := counter.total(); keys != 5 || calls != 5 {
		t.Errorf("%d keys, %d calls; want 5 and 5", keys, calls)
	}
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'sent' AND sent_at >= $2`, id, at); n != "5" {
		t.Errorf("sent rows stamped at or after the send time = %s, want 5", n)
	}
}

// Consent is re-checked when the message goes out, however long ago the
// campaign was approved (CLAUDE.md hard rule 5).
func TestScheduled_ConsentRevokedAfterApprovalIsSkippedAtSendTime(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 4, at)
	if _, err := e.pool.Exec(context.Background(), `UPDATE channel_consents SET status = 'revoked' WHERE user_id = 2 AND channel = 'sms'`); err != nil {
		t.Fatal(err)
	}
	counter := newCounting(provider.NewFake())
	d := e.dispatcher(t, counter)
	e.clk.Set(at)
	drain(t, d, sms)
	if keys, calls := counter.total(); keys != 3 || calls != 3 {
		t.Errorf("%d keys, %d calls; want 3 and 3: the revoked user must not be sent to", keys, calls)
	}
	if got := e.scalar(t, `SELECT status || ':' || last_error FROM messages WHERE campaign_id = $1::uuid AND user_id = 2`, id); got != "skipped:consent revoked before send" {
		t.Errorf("revoked recipient's row = %s", got)
	}
}

func TestScheduled_CancelledSendsNothingAtTheOriginalTime(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 5, at)
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid AND status = 'approved'`, id, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if n, err := e.q.SkipCancelled(context.Background()); err != nil || n != 5 {
		t.Fatalf("skip = %d, %v", n, err)
	}
	counter := newCounting(provider.NewFake())
	d := e.dispatcher(t, counter)
	e.clk.Set(at.Add(time.Hour))
	if n := drain(t, d, sms); n != 0 {
		t.Fatalf("%d messages sent for a cancelled campaign", n)
	}
	if _, calls := counter.total(); calls != 0 {
		t.Errorf("provider calls = %d", calls)
	}
	if got := e.scalar(t, `SELECT string_agg(DISTINCT status::text, ',') FROM messages WHERE campaign_id = $1::uuid`, id); got != "skipped" {
		t.Errorf("row statuses = %s, want only skipped", got)
	}
}

// The window between a cancel's status commit and its row skip, and a crash in
// it: the rows are still queued and due, yet nothing is sent, and the running
// dispatcher's own sweep tick finishes the job.
func TestScheduled_CancelledButRowsStillQueued_NotSentAndHealedBySweepTick(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 5, at)
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid`, id, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at.Add(time.Minute)) // past due
	counter := newCounting(provider.NewFake())
	if n := drain(t, e.dispatcher(t, counter), sms); n != 0 {
		t.Fatalf("%d messages sent for a cancelled campaign whose rows were still queued", n)
	}
	d := e.realDispatcher(t, counter)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	waitFor(t, "the sweep tick skipped the cancelled rows", func() bool {
		return e.scalar(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped'`, id) == "5"
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, calls := counter.total(); calls != 0 {
		t.Errorf("provider calls = %d, want 0", calls)
	}
}

// A new process (new queue, new dispatcher) over the same database: the wait
// lives in the rows, so a restart before the send time loses and sends nothing,
// and the new process sends at the time.
func TestScheduled_RestartBeforeAndAfterTheSendTime(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	e.scheduled(t, 1, 6, at)
	counter := newCounting(provider.NewFake())
	if n := drain(t, e.dispatcher(t, counter), sms); n != 0 {
		t.Fatalf("first process sent %d early", n)
	}

	restarted := queue.New(e.pool, e.clk) // the "new process"
	d2, err := New(restarted, counter, e.clk, e.config(), func() float64 { return 0 }, e.advanceSleep)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at.Add(-time.Second))
	if n := drain(t, d2, sms); n != 0 {
		t.Fatalf("restarted process sent %d early", n)
	}
	e.clk.Set(at)
	if n := drain(t, d2, sms); n != 6 {
		t.Fatalf("restarted process sent %d at the time, want 6", n)
	}
	if keys, calls := counter.total(); keys != 6 || calls != 6 {
		t.Errorf("%d keys, %d calls; want 6 and 6", keys, calls)
	}
}

// The server was down through the send time (a morning campaign, a night
// outage): on the next start every message goes out, once, however late. This
// is the documented cost of "no message is lost" (ADR-0012).
func TestScheduled_ServerDownPastTheSendTime_SendsEverythingOnceLate(t *testing.T) {
	e := newEnv(t)
	at := e.clk.Now().Add(time.Hour)
	id := e.scheduled(t, 1, 8, at)
	e.clk.Set(at.Add(26 * time.Hour)) // down for more than a day
	counter := newCounting(provider.NewFake())
	d := e.dispatcher(t, counter)
	if n := drain(t, d, sms); n != 8 {
		t.Fatalf("sent %d after the outage, want 8", n)
	}
	if n := drain(t, d, sms); n != 0 {
		t.Errorf("a second drain sent %d more", n)
	}
	if keys, calls := counter.total(); keys != 8 || calls != 8 {
		t.Errorf("%d keys, %d calls; want 8 and 8", keys, calls)
	}
	if _, err := e.q.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := e.campaignStatus(t, id); s != "completed" {
		t.Errorf("status = %s, want completed", s)
	}
}

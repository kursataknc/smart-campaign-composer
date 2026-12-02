package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/provider/mockserver"
)

var (
	sms   = provider.ChannelSMS
	email = provider.ChannelEmail
)

func TestDispatch_NoDoubleSend(t *testing.T) {
	e := newEnv(t)
	const rows = 400
	e.campaign(t, sms, 1, rows)
	counter := newCounting(provider.NewFake())
	a, b := e.dispatcher(t, counter), e.dispatcher(t, counter) // two dispatchers, one queue
	var wg sync.WaitGroup
	for _, d := range []*Dispatcher{a, b} {
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					worked, err := d.RunOnce(context.Background(), sms)
					if err != nil {
						t.Error(err)
						return
					}
					if !worked {
						return
					}
				}
			}()
		}
	}
	wg.Wait()
	keys, calls := counter.total()
	if keys != rows || calls != rows {
		t.Fatalf("%d keys, %d Send calls, want %d of each (a double claim would show as calls > keys)", keys, calls, rows)
	}
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE status='sent'`); n != "400" {
		t.Errorf("sent rows = %s", n)
	}
}

func TestDispatch_CrashedWorkerIsRecovered(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 5)
	fake := provider.NewFake()
	counter := newCounting(fake)
	ctx := context.Background()

	// A worker claims everything, sends two of them to the provider, then dies
	// before it can record anything.
	dead, err := e.q.Claim(ctx, sms, 5, 30*time.Second)
	if err != nil || len(dead) != 5 {
		t.Fatalf("claim = %d, %v", len(dead), err)
	}
	for _, c := range dead[:2] {
		if _, err := fake.Send(ctx, provider.Message{Channel: sms, To: c.To, Body: c.Body, IdempotencyKey: c.Key}); err != nil {
			t.Fatal(err)
		}
	}

	d := e.dispatcher(t, counter)
	if n := drain(t, d, sms); n != 0 {
		t.Fatalf("a live lease was stolen: %d messages processed", n)
	}
	e.clk.Advance(31 * time.Second)
	if _, _, err := e.q.Reap(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if n := drain(t, d, sms); n != 5 {
		t.Fatalf("recovered %d messages, want 5", n)
	}
	if got := len(fake.Accepted()); got != 5 {
		t.Errorf("provider holds %d unique sends, want 5 (idempotency key must absorb the two re-sends)", got)
	}
	if n := e.scalar(t, `SELECT count(*) FROM message_attempts WHERE outcome = 'replayed'`); n != "2" {
		t.Errorf("replayed attempts = %s, want 2", n)
	}
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE status = 'sent'`); n != "5" {
		t.Errorf("sent = %s", n)
	}
}

func TestDispatch_AmbiguousTimeoutDoesNotDoubleSend(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	mock := mockserver.New(mockserver.Options{Seed: 1, Rates: mockserver.Rates{Delay: 1}, Delay: 400 * time.Millisecond, RetryAfter: time.Second})
	srv := httptest.NewServer(mock.Handler())
	defer srv.Close()
	sender := provider.NewHTTPSender(srv.URL, 100*time.Millisecond) // shorter than the delay: the client gives up
	d := e.dispatcher(t, sender)

	if _, err := d.RunOnce(context.Background(), sms); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "queued/1" {
		t.Fatalf("after the timeout row = %s, want queued/1", got)
	}
	e.clk.Advance(time.Minute)
	if _, err := d.RunOnce(context.Background(), sms); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "sent/2" {
		t.Fatalf("after the retry row = %s, want sent/2", got)
	}
	resp, err := http.Get(srv.URL + "/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st struct {
		Accepted map[string]int `json:"accepted"`
		Replays  int            `json:"replays"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.Accepted["sms"] != 1 || st.Replays != 1 {
		t.Errorf("provider stats = %+v, want 1 accepted send and 1 replay (the retry must not send twice)", st)
	}
}

func rateLimited(after time.Duration) error {
	return &provider.Error{Kind: provider.KindRateLimited, Status: 429, RetryAfter: after, Err: errors.New("slow down")}
}

func TestDispatch_429HonorsRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	fake := provider.NewFake()
	fake.Enqueue(rateLimited(3 * time.Second))
	d := e.dispatcher(t, fake)
	start := e.clk.Now()

	if worked, err := d.RunOnce(context.Background(), sms); err != nil || !worked {
		t.Fatal(worked, err)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||(next_attempt_at = $1)::text FROM messages`, start.Add(3*time.Second)); got != "queued/true" {
		t.Fatalf("row = %s, want queued exactly Retry-After later", got)
	}
	if got := e.scalar(t, `SELECT outcome||'/'||http_status FROM message_attempts`); got != "rate_limited/429" {
		t.Errorf("attempt = %s", got)
	}
	if worked, _ := d.RunOnce(context.Background(), sms); worked {
		t.Error("the message was retried before Retry-After")
	}
	e.clk.Advance(3 * time.Second)
	if n := drain(t, d, sms); n != 1 {
		t.Fatalf("retry processed %d", n)
	}
	if got := e.scalar(t, `SELECT status::text FROM messages`); got != "sent" {
		t.Errorf("status = %s", got)
	}
}

func TestDispatch_5xxExhaustsToFailed(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	fake := provider.NewFake()
	for i := 0; i < 8; i++ {
		fake.Enqueue(&provider.Error{Kind: provider.KindTransient, Status: 503, Err: errors.New("unavailable")})
	}
	d := e.dispatcher(t, fake)
	for round := 0; round < 10; round++ {
		if _, err := d.RunOnce(context.Background(), sms); err != nil {
			t.Fatal(err)
		}
		e.clk.Advance(10 * time.Minute)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/5" {
		t.Errorf("row = %s, want failed/5", got)
	}
	if fake.Attempts() != 5 {
		t.Errorf("Send calls = %d, want exactly MaxAttempts (5)", fake.Attempts())
	}
	if n := e.scalar(t, `SELECT count(*) FROM message_attempts WHERE outcome = 'transient'`); n != "5" {
		t.Errorf("attempt rows = %s, want 5", n)
	}
}

func TestDispatch_4xxFailsImmediately(t *testing.T) {
	for _, status := range []int{400, 422} {
		e := newEnv(t)
		e.campaign(t, sms, 1, 1)
		fake := provider.NewFake()
		fake.Enqueue(&provider.Error{Kind: provider.KindPermanent, Status: status, Err: errors.New("rejected")})
		d := e.dispatcher(t, fake)
		drain(t, d, sms)
		e.clk.Advance(time.Hour)
		drain(t, d, sms)
		if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/1" {
			t.Errorf("status %d: row = %s, want failed/1", status, got)
		}
		if fake.Attempts() != 1 {
			t.Errorf("status %d: %d sends, want 1", status, fake.Attempts())
		}
	}
}

func TestDispatch_MalformedResponseIsRetriedAndMarkedAmbiguous(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	fake := provider.NewFake()
	fake.Enqueue(&provider.Error{Kind: provider.KindTransient, Status: 200, Err: provider.ErrMalformedResponse})
	d := e.dispatcher(t, fake)
	drain(t, d, sms)
	if got := e.scalar(t, `SELECT status::text||'/'||left(last_error, 10) FROM messages`); got != "queued/ambiguous:" {
		t.Fatalf("after the malformed answer: %s", got)
	}
	e.clk.Advance(time.Minute)
	drain(t, d, sms)
	if got := e.scalar(t, `SELECT status::text FROM messages`); got != "sent" {
		t.Errorf("status = %s, want sent after the retry", got)
	}
	if fake.Attempts() != 2 || len(fake.Accepted()) != 1 {
		t.Errorf("sends = %d, provider records = %d, want 2 and 1", fake.Attempts(), len(fake.Accepted()))
	}
	if got := e.scalar(t, `SELECT outcome FROM message_attempts WHERE attempt_no = 1`); got != "ambiguous" {
		t.Errorf("first attempt outcome = %s", got)
	}
}

func TestDispatch_ConsentRevokedAfterApprovalIsSkipped(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 2)
	if _, err := e.pool.Exec(context.Background(), `UPDATE channel_consents SET status='revoked' WHERE user_id = 1`); err != nil {
		t.Fatal(err)
	}
	fake := provider.NewFake()
	d := e.dispatcher(t, fake)
	drain(t, d, sms)
	if got := e.scalar(t, `SELECT status::text||'/'||last_error FROM messages WHERE user_id = 1`); !strings.HasPrefix(got, "skipped/") || !strings.Contains(got, "consent") {
		t.Errorf("revoked user's row = %s", got)
	}
	if fake.Attempts() != 1 {
		t.Errorf("Send calls = %d, want 1 (only the user who still consents)", fake.Attempts())
	}
	if got := e.scalar(t, `SELECT status::text FROM messages WHERE user_id = 2`); got != "sent" {
		t.Errorf("consenting user's row = %s", got)
	}
}

func TestDispatch_SkipAndEmptyClaimBurnNoToken(t *testing.T) {
	e := newEnv(t)
	d := e.dispatcher(t, provider.NewFake())
	if worked, err := d.RunOnce(context.Background(), sms); err != nil || worked {
		t.Fatal(worked, err)
	}
	e.campaign(t, sms, 1, 1)
	if _, err := e.pool.Exec(context.Background(), `UPDATE channel_consents SET status='revoked'`); err != nil {
		t.Fatal(err)
	}
	drain(t, d, sms) // skipped
	if _, wait := d.limiters[sms].Reserve(); wait != 0 {
		t.Errorf("the limiter's first token was already spent (wait %v): an empty claim or a skip burned a token", wait)
	}
}

func TestDispatch_NullPhoneFailsWithoutRetry(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET phone = NULL`); err != nil {
		t.Fatal(err)
	}
	fake := provider.NewFake()
	d := e.dispatcher(t, fake)
	drain(t, d, sms)
	e.clk.Advance(time.Hour)
	drain(t, d, sms)
	if got := e.scalar(t, `SELECT status::text||'/'||attempts FROM messages`); got != "failed/1" {
		t.Errorf("row = %s, want failed/1", got)
	}
	if got := e.scalar(t, `SELECT outcome FROM message_attempts`); got != "invalid_message" {
		t.Errorf("outcome = %s", got)
	}
}

// blockingSender holds every Send until release is closed and reports whether
// the context it was given had been cancelled by then.
type blockingSender struct {
	entered   chan struct{}
	release   chan struct{}
	ctxErr    error
	onceEnter sync.Once
}

func (b *blockingSender) Send(ctx context.Context, m provider.Message) (provider.Result, error) {
	b.onceEnter.Do(func() { close(b.entered) })
	<-b.release
	b.ctxErr = ctx.Err()
	return provider.Result{ProviderMessageID: "late-ok"}, nil
}

func TestDispatch_ContextCancelDuringSendStillRecords(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	b := &blockingSender{entered: make(chan struct{}), release: make(chan struct{})}
	d := e.dispatcher(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := d.RunOnce(ctx, sms); done <- err }()
	<-b.entered
	cancel() // shutdown begins while the provider call is in flight
	close(b.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if b.ctxErr != nil {
		t.Errorf("the in-flight Send saw its context cancelled: %v", b.ctxErr)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||provider_message_id FROM messages`); got != "sent/late-ok" {
		t.Errorf("row = %s, want the result recorded despite the cancel", got)
	}
}

func TestDispatch_CancelWhileWaitingForTokenReleasesTheMessage(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 2)
	fake := provider.NewFake()
	blocked := make(chan struct{})
	d, err := New(e.q, fake, e.clk, e.config(), func() float64 { return 0 }, func(ctx context.Context, _ time.Duration) error {
		close(blocked)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	// Spend the free token so the next worker has to wait.
	d.limiters[sms].Reserve()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = d.RunOnce(ctx, sms) }()
	<-blocked
	cancel()
	<-done
	if fake.Attempts() != 0 {
		t.Errorf("a message was sent after the shutdown began")
	}
	if got := e.scalar(t, `SELECT count(*) FROM messages WHERE status='queued' AND attempts = 0`); got != "2" {
		t.Errorf("queued untouched rows = %s, want 2 (the claimed one released without an attempt)", got)
	}
}

// Review finding 1: a shutdown between the claim and the consent check must not
// strand the message in `sending` (it would wait out the whole lease and then be
// recorded as an ambiguous send that never happened).
func TestDispatch_CancelBetweenClaimAndConsentReleasesTheMessage(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 1)
	fake := provider.NewFake()
	d := e.dispatcher(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	d.afterClaim = cancel // the shutdown signal arrives right after the claim commits
	if _, err := d.RunOnce(ctx, sms); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(t, `SELECT status::text||'/'||attempts||'/'||coalesce(locked_until::text,'null') FROM messages`); got != "queued/0/null" {
		t.Errorf("row = %s, want queued/0/null (released, no attempt used)", got)
	}
	if fake.Attempts() != 0 {
		t.Errorf("%d sends after the shutdown began", fake.Attempts())
	}
}

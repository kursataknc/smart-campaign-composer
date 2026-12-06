package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/provider/mockserver"
)

// resend completes the campaign, then retries its failed messages through the
// domain service, as the API does, as a sender who confirmed the ambiguity
// warning.
func (e *env) resend(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.q.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	svc := campaign.NewService(campaign.Deps{Pool: e.pool, Clock: e.clk})
	if n, _, err := svc.RetryFailed(ctx, id, campaign.RetryOptions{ConfirmAmbiguous: true}); err != nil || n != 1 {
		t.Fatalf("retry: n=%d err=%v", n, err)
	}
}

func (e *env) finish(t *testing.T, id, wantMessage string) {
	t.Helper()
	if _, err := e.q.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(t, `SELECT (SELECT status::text FROM campaigns WHERE id = $1::uuid) || ' ' || (SELECT status::text FROM messages)`, id); got != "completed "+wantMessage {
		t.Errorf("campaign and message = %s, want completed %s", got, wantMessage)
	}
}

func run(t *testing.T, d *Dispatcher) {
	t.Helper()
	if worked, err := d.RunOnce(context.Background(), sms); err != nil || !worked {
		t.Fatalf("worked=%v err=%v", worked, err)
	}
}

// The provider accepted the first send but the answer never arrived, and the
// message ran out of attempts. The resend uses the same key: replay, no second
// delivery.
func TestResend_AmbiguousSendIsReplayedNotRepeated(t *testing.T) {
	e := newEnv(t)
	id := e.campaign(t, sms, 1, 1)
	mock := mockserver.New(mockserver.Options{Seed: 1, Rates: mockserver.Rates{Delay: 1}, Delay: 400 * time.Millisecond})
	srv := httptest.NewServer(mock.Handler())
	defer srv.Close()
	d := e.dispatcher(t, provider.NewHTTPSender(srv.URL, 100*time.Millisecond), func(c *Config) { c.Policy.MaxAttempts = 1 })
	run(t, d)
	if got := e.scalar(t, `SELECT status FROM messages`); got != "failed" {
		t.Fatalf("after the timeout: %s", got)
	}
	e.resend(t, id)
	run(t, d)
	e.finish(t, id, "sent")
	if got := e.scalar(t, `SELECT string_agg(outcome, ',' ORDER BY id) FROM message_attempts`); got != "timeout_ambiguous,replayed" {
		t.Errorf("outcomes = %s", got)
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
		t.Errorf("provider = %+v, want one accepted send and one replay", st)
	}
}

func TestResend_ConsentRevokedAfterFailureIsSkipped(t *testing.T) {
	e := newEnv(t)
	id := e.campaign(t, sms, 1, 1)
	fake := provider.NewFake()
	fake.Enqueue(&provider.Error{Kind: provider.KindPermanent, Status: 400, Err: errors.New("no")})
	d := e.dispatcher(t, fake)
	run(t, d)
	if _, err := e.pool.Exec(context.Background(), `UPDATE channel_consents SET status = 'revoked'`); err != nil {
		t.Fatal(err)
	}
	e.resend(t, id)
	run(t, d)
	e.finish(t, id, "skipped")
	if fake.Attempts() != 1 {
		t.Errorf("provider calls = %d, want only the one before consent was withdrawn", fake.Attempts())
	}
}

// Same key, other recipient: the provider answers 422 and the message ends
// failed after one try instead of looping.
func TestResend_ChangedAddressEndsFailedNotLooping(t *testing.T) {
	e := newEnv(t)
	id := e.campaign(t, sms, 1, 1)
	mock := mockserver.New(mockserver.Options{Seed: 1, Rates: mockserver.Rates{Delay: 1}, Delay: 400 * time.Millisecond})
	srv := httptest.NewServer(mock.Handler())
	defer srv.Close()
	d := e.dispatcher(t, provider.NewHTTPSender(srv.URL, 100*time.Millisecond), func(c *Config) { c.Policy.MaxAttempts = 1 })
	run(t, d)
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET phone = '+905550000000'`); err != nil {
		t.Fatal(err)
	}
	e.resend(t, id)
	run(t, d)
	e.finish(t, id, "failed")
	if got := e.scalar(t, `SELECT outcome || '/' || http_status FROM message_attempts ORDER BY id DESC LIMIT 1`); got != "permanent/422" {
		t.Errorf("last attempt = %s", got)
	}
}

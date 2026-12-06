package campaign

import (
	"context"
	"errors"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

// A resend needs a completed campaign: a scheduled one (approved) and a
// cancelled one are refused, and nothing about the campaign or its rows moves.
func TestResend_ScheduledAndCancelledCampaignsAreRefused(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	// Even a failed row (it cannot happen before sending, but the gate is the status) changes nothing.
	for name, prep := range map[string]func(){
		"scheduled": func() {},
		"cancelled": func() {
			if _, err := e.svc.Cancel(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		},
	} {
		prep()
		before := e.state(t, id)
		n, _, err := e.svc.RetryFailed(context.Background(), id, RetryOptions{Round: 0, ConfirmAmbiguous: true})
		if !errors.Is(err, ErrInvalidState) || n != 0 {
			t.Errorf("%s: n=%d err=%v, want ErrInvalidState", name, n, err)
		}
		if after := e.state(t, id); after != before {
			t.Errorf("%s: state changed from %q to %q", name, before, after)
		}
		if r := rounds(t, e, id); r != 0 {
			t.Errorf("%s: retry_rounds = %d, want 0", name, r)
		}
	}
}

// Once a scheduled campaign has been sent and completed it is an ordinary
// completed campaign: the round counter, the stale-round check and the
// confirmation gate of the manual resend (ADR-0011) apply unchanged.
func TestResend_ScheduledCampaignAfterCompletion_UsesRoundsAndTheGate(t *testing.T) {
	ctx := context.Background()
	e, id := approvable(t)
	at := testNow.Add(time.Hour)
	approveAt(t, e, id, sendAtOf(at))
	q := e.queue()

	e.clk.Set(at)
	var firstSMS int64
	for _, ch := range []provider.Channel{provider.ChannelSMS, provider.ChannelEmail} {
		claimed, err := q.Claim(ctx, ch, 10, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range claimed {
			res := queue.Result{Status: queue.StatusSent, Outcome: "accepted"}
			switch {
			case ch == provider.ChannelEmail:
				res = queue.Result{Status: queue.StatusFailed, Outcome: "permanent", Error: "rejected"}
			case firstSMS == 0:
				firstSMS = c.ID
				res = queue.Result{Status: queue.StatusFailed, Outcome: "timeout_ambiguous", Error: "timeout"} // may have been delivered
			}
			if ok, err := q.Record(ctx, c, res); err != nil || !ok {
				t.Fatalf("record: %v %v", ok, err)
			}
		}
	}
	if done, err := q.Sweep(ctx); err != nil || len(done) != 1 {
		t.Fatalf("sweep = %v, %v", done, err)
	}

	// The gate: an ambiguous failure needs the sender's confirmation.
	if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 0}); !errors.Is(err, ErrRetryConfirmation) {
		t.Fatalf("err = %v, want ErrRetryConfirmation", err)
	}
	// The stale-round check.
	if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 1, ConfirmAmbiguous: true}); !errors.Is(err, ErrRetryRoundStale) {
		t.Fatalf("err = %v, want ErrRetryRoundStale", err)
	}
	if r := rounds(t, e, id); r != 0 {
		t.Fatalf("rounds moved to %d by refused resends", r)
	}
	n, c, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 0, ConfirmAmbiguous: true})
	if err != nil || n != 2 || c.Status != StatusSending {
		t.Fatalf("n=%d status=%s err=%v; want 2 requeued and sending", n, c.Status, err)
	}
	if r := rounds(t, e, id); r != 1 {
		t.Errorf("rounds = %d, want 1", r)
	}
	// The same request again names a round that has moved.
	if _, _, err := e.svc.RetryFailed(ctx, id, RetryOptions{Round: 0, ConfirmAmbiguous: true}); !errors.Is(err, ErrInvalidState) && !errors.Is(err, ErrRetryRoundStale) {
		t.Errorf("repeat: err = %v, want a refusal", err)
	}
}

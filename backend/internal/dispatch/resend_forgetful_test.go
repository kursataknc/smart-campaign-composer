package dispatch

import (
	"context"
	"errors"
	"testing"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/provider"
)

// The provider delivered the message but the answer was lost, and the provider
// has forgotten the idempotency key (real providers expire keys).
//
// What this test shows, and what it cannot show:
//   - The confirmation gate works: without confirmation the resend is refused,
//     nothing is queued and nothing reaches the provider.
//   - The gate does NOT prevent the double delivery. With confirmation the
//     message is sent again under the same key and, because this provider does
//     not honour the key, delivered a second time. The gate warns the human; it
//     cannot know whether the provider will replay. That is the provider
//     contract and is recorded as a known limit (ADR-0011).
func TestResend_ForgetfulProviderDeliversTwiceOnlyAfterConfirmation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.campaign(t, sms, 1, 1)
	key := e.scalar(t, `SELECT idempotency_key FROM messages`)
	prov := provider.NewForgetful()
	prov.Enqueue(&provider.Error{Kind: provider.KindTransient, Err: errors.New("connection reset after the request was written")})
	d := e.dispatcher(t, prov, func(c *Config) { c.Policy.MaxAttempts = 1 })
	run(t, d)
	if got := e.scalar(t, `(SELECT status FROM messages) || '/' || (SELECT outcome FROM message_attempts)`); got != "failed/transport_ambiguous" {
		t.Fatalf("after the lost answer: %s", got)
	}
	if prov.Deliveries(key) != 1 {
		t.Fatalf("deliveries = %d, want 1 (delivered, answer lost)", prov.Deliveries(key))
	}
	if _, err := e.q.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	svc := campaign.NewService(campaign.Deps{Pool: e.pool, Clock: e.clk})

	if _, _, err := svc.RetryFailed(ctx, id, campaign.RetryOptions{Round: 0}); !errors.Is(err, campaign.ErrRetryConfirmation) {
		t.Fatalf("unconfirmed resend: err = %v, want ErrRetryConfirmation", err)
	}
	if got := e.scalar(t, `(SELECT status FROM messages) || '/' || (SELECT status FROM campaigns)`); got != "failed/completed" {
		t.Errorf("after the refusal: %s, nothing may be queued", got)
	}
	if worked, err := d.RunOnce(ctx, sms); err != nil || worked {
		t.Errorf("worked=%v err=%v: nothing was queued, so there is nothing to send", worked, err)
	}
	if prov.Deliveries(key) != 1 {
		t.Errorf("deliveries = %d after the refusal, want still 1", prov.Deliveries(key))
	}

	if n, _, err := svc.RetryFailed(ctx, id, campaign.RetryOptions{Round: 0, ConfirmAmbiguous: true}); err != nil || n != 1 {
		t.Fatalf("confirmed resend: n=%d err=%v", n, err)
	}
	run(t, d)
	e.finish(t, id, "sent")
	if got := prov.Deliveries(key); got != 2 {
		t.Errorf("deliveries = %d, want 2: the forgetful provider delivers twice and no check on our side can prevent it", got)
	}
}

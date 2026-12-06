package campaign

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/content"
)

// repeatEnv returns an env with campaign a approved (messages queued for the
// sample audience: sms users 1 and 2, email user 2) and campaign b a draft with
// the same copy.
func repeatEnv(t *testing.T) (e *env, a, b string) {
	t.Helper()
	e = newEnv(t, toolStep(sampleRule), contentStep(goodContent), toolStep(sampleRule), contentStep(goodContent))
	seedSample(t, e.pool)
	ctx := context.Background()
	ca, err := e.svc.Create(ctx, sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	drain(t, e, ca.ID)
	if _, err := e.svc.Approve(ctx, ca.ID, ApproveOptions{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	cb, err := e.svc.Create(ctx, sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	drain(t, e, cb.ID)
	return e, ca.ID, cb.ID
}

func (e *env) repeats(t *testing.T, id string) RepeatNotice {
	t.Helper()
	n, err := e.svc.Repeats(context.Background(), id, 1)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestRepeats_SameTextCountsPeoplePerChannel(t *testing.T) {
	e, _, b := repeatEnv(t)
	got := e.repeats(t, b)
	if got.SMS != 2 || got.Email != 1 || got.Total != 2 || got.Revision != 1 {
		t.Fatalf("notice = %+v, want sms 2, email 1, total 2, revision 1", got)
	}
}

func TestRepeats_NothingToWarnAboutWithoutAnEarlierCampaign(t *testing.T) {
	e := newEnv(t, toolStep(sampleRule), contentStep(goodContent))
	seedSample(t, e.pool)
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	drain(t, e, c.ID)
	if got := e.repeats(t, c.ID); got != (RepeatNotice{Revision: 1}) {
		t.Fatalf("notice = %+v", got)
	}
}

// What counts is the text the person would receive, so a different email body
// removes the email count while the sms count stays.
func TestRepeats_DifferentRenderedTextIsNotARepeat(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET rendered_body = rendered_body || '!' WHERE campaign_id = $1::uuid AND channel = 'email'`, a)
	if got := e.repeats(t, b); got.SMS != 2 || got.Email != 0 || got.Total != 2 {
		t.Fatalf("email body differs: %+v", got)
	}
	e.exec(t, `UPDATE messages SET rendered_subject = 'other' WHERE campaign_id = $1::uuid AND channel = 'email'`, a)
	e.exec(t, `UPDATE messages SET rendered_body = replace(rendered_body, '!', '') WHERE campaign_id = $1::uuid AND channel = 'email'`, a)
	if got := e.repeats(t, b); got.Email != 0 {
		t.Fatalf("email subject differs: %+v", got)
	}
}

func TestRepeats_SkippedAndCancelledRowsAreNotRepeats(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET status = 'skipped', last_error = 'campaign cancelled' WHERE campaign_id = $1::uuid`, a)
	e.exec(t, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1::uuid`, a)
	if got := e.repeats(t, b); got != (RepeatNotice{Revision: 1}) {
		t.Fatalf("notice = %+v", got)
	}
}

func TestRepeats_SentCountsOnlyInsideTheWindow(t *testing.T) {
	e, a, b := repeatEnv(t)
	set := func(ago time.Duration) {
		e.exec(t, `UPDATE messages SET status = 'sent', sent_at = $2 WHERE campaign_id = $1::uuid`, a, e.clk.Now().Add(-ago))
	}
	set(25 * time.Hour)
	if got := e.repeats(t, b); got.Total != 0 {
		t.Fatalf("sent 25h ago counted: %+v", got)
	}
	set(23 * time.Hour)
	if got := e.repeats(t, b); got.SMS != 2 || got.Email != 1 || got.Total != 2 {
		t.Fatalf("sent 23h ago not counted: %+v", got)
	}
}

// A campaign approved days ago can still be waiting for its send time (Phase
// 13), so its pending rows count whatever the approval date is.
func TestRepeats_ScheduledPendingRowsCountWhateverTheApprovalAge(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE campaigns SET approved_at = $2, send_at = $3 WHERE id = $1::uuid`, a,
		e.clk.Now().Add(-72*time.Hour), e.clk.Now().Add(24*time.Hour))
	e.exec(t, `UPDATE messages SET next_attempt_at = $2 WHERE campaign_id = $1::uuid`, a, e.clk.Now().Add(24*time.Hour))
	if got := e.repeats(t, b); got.SMS != 2 || got.Total != 2 {
		t.Fatalf("scheduled rows not counted: %+v", got)
	}
}

// A failed message counts only when an attempt may have been delivered.
func TestRepeats_FailedCountsOnlyWhenAmbiguous(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET status = 'failed', attempts = 5 WHERE campaign_id = $1::uuid`, a)
	if got := e.repeats(t, b); got.Total != 0 {
		t.Fatalf("clean failures counted: %+v", got)
	}
	e.attempt(t, 1, 1, "timeout_ambiguous", 0)
	if got := e.repeats(t, b); got.SMS != 1 || got.Email != 0 || got.Total != 1 {
		t.Fatalf("ambiguous failure of user 1 (sms) not counted alone: %+v", got)
	}
}

// The notice belongs to one revision: asking for another is refused, so the
// page never shows a notice for text the person has since changed.
func TestRepeats_RevisionAndState(t *testing.T) {
	e, a, b := repeatEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Repeats(ctx, b, 2); !errors.Is(err, ErrContentChanged) {
		t.Errorf("stale revision: %v", err)
	}
	if _, err := e.svc.EditContent(ctx, b, content.Content{
		SMSBody: "Tamamen farklı bir metin {{first_name}}.", EmailSubject: "Başka konu", EmailBody: "Başka gövde."}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Repeats(ctx, b, 1); !errors.Is(err, ErrContentChanged) {
		t.Errorf("old revision after an edit: %v", err)
	}
	n, err := e.svc.Repeats(ctx, b, 2)
	if err != nil || n.Total != 0 || n.Revision != 2 {
		t.Errorf("edited copy: %+v, %v", n, err)
	}
	if _, err := e.svc.Repeats(ctx, a, 1); !errors.Is(err, ErrInvalidState) {
		t.Errorf("approved campaign: %v", err)
	}
	if _, err := e.svc.Repeats(ctx, "00000000-0000-0000-0000-000000000000", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown campaign: %v", err)
	}
}

// A real model rewrites the copy every time, so the second tier counts the
// people who have any message from another campaign, whatever its text.
func TestRepeats_ContactedCountsADifferentTextToo(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET rendered_body = rendered_body || '!' WHERE campaign_id = $1::uuid`, a)
	got := e.repeats(t, b)
	want := RepeatNotice{Revision: 1, ContactedSMS: 2, ContactedEmail: 1, ContactedTotal: 2}
	if got != want {
		t.Fatalf("notice = %+v, want %+v", got, want)
	}
}

// Exact text on one channel and another text on the other: the exact tier
// keeps only the first, the contacted tier counts the person once.
func TestRepeats_ContactedIsASupersetAndCountsPeopleOnce(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET rendered_body = rendered_body || '!' WHERE campaign_id = $1::uuid AND channel = 'email'`, a)
	got := e.repeats(t, b)
	want := RepeatNotice{Revision: 1, SMS: 2, Email: 0, Total: 2, ContactedSMS: 2, ContactedEmail: 1, ContactedTotal: 2}
	if got != want {
		t.Fatalf("notice = %+v, want %+v", got, want)
	}
}

// The second tier follows the same row rules as the first (ADR-0013 D3).
func TestRepeats_ContactedFollowsTheSameRowRules(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE messages SET rendered_body = rendered_body || '!' WHERE campaign_id = $1::uuid`, a)
	sent := func(ago time.Duration) {
		e.exec(t, `UPDATE messages SET status = 'sent', sent_at = $2 WHERE campaign_id = $1::uuid`, a, e.clk.Now().Add(-ago))
	}
	sent(25 * time.Hour)
	if got := e.repeats(t, b); got.ContactedTotal != 0 {
		t.Fatalf("sent 25h ago counted: %+v", got)
	}
	sent(23 * time.Hour)
	if got := e.repeats(t, b); got.ContactedSMS != 2 || got.ContactedTotal != 2 {
		t.Fatalf("sent 23h ago not counted: %+v", got)
	}
	e.exec(t, `UPDATE messages SET status = 'skipped' WHERE campaign_id = $1::uuid`, a)
	if got := e.repeats(t, b); got.ContactedTotal != 0 {
		t.Fatalf("skipped counted: %+v", got)
	}
	e.exec(t, `UPDATE messages SET status = 'failed', attempts = 5 WHERE campaign_id = $1::uuid`, a)
	if got := e.repeats(t, b); got.ContactedTotal != 0 {
		t.Fatalf("clean failures counted: %+v", got)
	}
}

// A recipient whose copy would be over a limit is never queued by Approve, so
// neither tier counts them.
func TestRepeats_OverLimitRecipientsAreLeftOut(t *testing.T) {
	e, a, b := repeatEnv(t)
	ctx := context.Background()
	long := content.Content{SMSBody: strings.Repeat("x", 106) + "{{first_name}}", EmailSubject: "s", EmailBody: "b"}
	if _, err := e.svc.EditContent(ctx, b, long); err != nil {
		t.Fatal(err)
	}
	addUser(t, e.pool, userSpec{ID: 9, First: strings.Repeat("n", 70), SMS: "granted", Email: "granted", CartDaysAgo: 2})
	e.exec(t, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key, next_attempt_at)
		VALUES ($1::uuid, 9, 'sms', 'anything', 'k9', $2)`, a, e.clk.Now())
	n, err := e.svc.Repeats(ctx, b, 2)
	if err != nil {
		t.Fatal(err)
	}
	if n.ContactedSMS != 2 || n.SMS != 0 {
		t.Fatalf("the over-limit recipient was counted: %+v", n)
	}
}

// Cancelling is two steps (ADR-0012 D6): between them the campaign's rows are
// still queued, but they will never be sent.
func TestRepeats_CancelledCampaignRowsDoNotCountBeforeTheyAreSkipped(t *testing.T) {
	e, a, b := repeatEnv(t)
	e.exec(t, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1::uuid`, a)
	if got := e.repeats(t, b); got != (RepeatNotice{Revision: 1}) {
		t.Fatalf("notice = %+v", got)
	}
}

// The campaign's own rows are not a repeat of itself.
func TestRepeats_IgnoresTheCampaignsOwnMessages(t *testing.T) {
	e := newEnv(t, toolStep(sampleRule), contentStep(goodContent))
	seedSample(t, e.pool)
	ctx := context.Background()
	c, err := e.svc.Create(ctx, sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	drain(t, e, c.ID)
	e.exec(t, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key, next_attempt_at)
		VALUES ($1::uuid, 1, 'sms', 'Merhaba Ayşe, sepetin seni bekliyor! %30 indirim.', 'k', $2)`, c.ID, e.clk.Now())
	if got := e.repeats(t, c.ID); got.Total != 0 {
		t.Fatalf("own row counted: %+v", got)
	}
}

// Looking a person up must not read the whole messages table: at 200,000 rows
// the endpoint took 1.5 s without an index on (user_id, channel) and 12 ms with
// one (measured by hand). With sequential scans disabled the plan shows which
// access path the query was written for.
func TestRepeats_LookupUsesTheUserChannelIndex(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN `+repeatsSQL,
		"00000000-0000-0000-0000-000000000000", []int64{1}, []*string{nil}, []string{"x"}, "sms", e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	var plan string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan += line + "\n"
	}
	rows.Close()
	if !strings.Contains(plan, "messages_user_channel_idx") {
		t.Errorf("the lookup does not use messages_user_channel_idx:\n%s", plan)
	}
}

package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

// approvable returns an env whose draft has the sample audience (sms: users 1,2;
// email: user 2) and a stored llm content revision.
func approvable(t *testing.T) (*env, string) {
	t.Helper()
	e, id := draftEnv(t, contentStep(goodContent))
	evs := drain(t, e, id)
	if evs[len(evs)-1].Kind != llm.EventFinal {
		t.Fatalf("content did not finish: %+v", evs[len(evs)-1])
	}
	return e, id
}

func TestApprove_QueuesRenderedMessages(t *testing.T) {
	e, id := approvable(t)
	c, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != StatusApproved || c.Approval == nil || !c.Approval.ApprovedAt.Equal(testNow) {
		t.Fatalf("campaign = %+v", c)
	}
	if c.Approval.Queued != (Counts{SMS: 2, Email: 1, Total: 2}) || c.Approval.SkippedOverLimit != 0 {
		t.Errorf("approval = %+v", c.Approval)
	}
	var body string
	var subject *string
	var key string
	var status string
	err = e.pool.QueryRow(context.Background(), `SELECT rendered_body, rendered_subject, idempotency_key, status::text FROM messages
		WHERE campaign_id=$1::uuid AND user_id=1 AND channel='sms'`, id).Scan(&body, &subject, &key, &status)
	if err != nil || !strings.HasPrefix(body, "Merhaba Ayşe,") || strings.Contains(body, "{{") || subject != nil || status != "queued" {
		t.Errorf("sms message = %q %v %s, %v", body, subject, status, err)
	}
	if want := IdempotencyKey(id, 1, segment.ChannelSMS); key != want {
		t.Errorf("idempotency key = %q, want %q", key, want)
	}
	err = e.pool.QueryRow(context.Background(), `SELECT rendered_subject FROM messages WHERE campaign_id=$1::uuid AND user_id=2 AND channel='email'`, id).Scan(&subject)
	if err != nil || subject == nil || *subject != "Mehmet, %30 indirim seni bekliyor" {
		t.Errorf("email subject = %v, %v", subject, err)
	}
	if IdempotencyKey(id, 1, segment.ChannelSMS) == IdempotencyKey(id, 1, segment.ChannelEmail) || IdempotencyKey(id, 1, segment.ChannelSMS) == IdempotencyKey(id, 2, segment.ChannelSMS) {
		t.Error("idempotency keys must differ by user and by channel")
	}
}

func TestApprove_Twice_IsIdempotent(t *testing.T) {
	e, id := approvable(t)
	first, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(3600e9)
	second, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1})
	if err != nil {
		t.Fatalf("second approval must not be an error: %v", err)
	}
	if !second.Approval.ApprovedAt.Equal(first.Approval.ApprovedAt) || second.Approval.Queued != first.Approval.Queued {
		t.Errorf("second = %+v, first = %+v", second.Approval, first.Approval)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid`, id); n != 3 {
		t.Errorf("messages = %d, want 3", n)
	}
}

func TestApprove_ConcurrentDouble(t *testing.T) {
	e, id := approvable(t)
	const n = 8
	var ready, start sync.WaitGroup
	ready.Add(n)
	start.Add(1)
	results := make([]Campaign, n)
	errs := make([]error, n)
	var done sync.WaitGroup
	for i := 0; i < n; i++ {
		done.Add(1)
		go func(i int) {
			defer done.Done()
			ready.Done()
			start.Wait()
			results[i], errs[i] = e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1})
		}(i)
	}
	ready.Wait()
	start.Done()
	done.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("approver %d: %v", i, errs[i])
		}
		if results[i].Approval == nil || results[i].Approval.Queued != (Counts{SMS: 2, Email: 1, Total: 2}) || !results[i].Approval.ApprovedAt.Equal(results[0].Approval.ApprovedAt) {
			t.Errorf("approver %d got %+v", i, results[i].Approval)
		}
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND channel='sms'`, id); got != 2 {
		t.Errorf("sms messages = %d, want 2", got)
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND channel='email'`, id); got != 1 {
		t.Errorf("email messages = %d, want 1", got)
	}
}

func TestEnqueue_ConflictDoNothing(t *testing.T) {
	e, id := approvable(t)
	v, err := content.Validate(content.Content{SMSBody: "Selam {{first_name}}", EmailSubject: "s", EmailBody: "b"}, content.WorstCase{MaxFirstNameRunes: 10})
	if err != nil {
		t.Fatal(err)
	}
	rs := []recipient{{1, "Ayşe"}, {2, "Mehmet"}}
	for round, want := range []int{2, 0} {
		tx, err := e.pool.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) }) // a failing round must not leave the pool blocked
		queued, skipped, err := enqueue(context.Background(), tx, id, segment.ChannelSMS, v, rs, testNow)
		if err != nil || queued != want || skipped != 0 {
			t.Fatalf("round %d: queued=%d skipped=%d err=%v, want queued=%d", round, queued, skipped, err, want)
		}
		if err := tx.Commit(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid`, id); n != 2 {
		t.Errorf("messages = %d, want 2", n)
	}
}

func TestEnqueue_SkipsOverLimitRecipient(t *testing.T) {
	e, id := approvable(t)
	addUser(t, e.pool, userSpec{ID: 20, First: strings.Repeat("n", 70)})
	// Validated for the fallback-length worst case only: a 70-rune name overflows at render.
	v, err := content.Validate(content.Content{SMSBody: strings.Repeat("x", 106) + "{{first_name}}", EmailSubject: "s", EmailBody: "b"}, content.WorstCase{})
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := e.pool.Begin(context.Background())
	defer tx.Rollback(context.Background())
	queued, skipped, err := enqueue(context.Background(), tx, id, segment.ChannelSMS, v, []recipient{{1, "Ayşe"}, {20, strings.Repeat("n", 70)}}, testNow)
	if err != nil || queued != 1 || skipped != 1 {
		t.Fatalf("queued=%d skipped=%d err=%v, want 1 and 1", queued, skipped, err)
	}
}

func TestApprove_ConsentRevokedAfterPreview(t *testing.T) {
	e, id := approvable(t)
	ctx := context.Background()
	before, _ := e.svc.Get(ctx, id)
	if _, err := e.pool.Exec(ctx, `UPDATE channel_consents SET status='revoked' WHERE user_id=1 AND channel='sms'`); err != nil {
		t.Fatal(err)
	}
	addUser(t, e.pool, userSpec{ID: 7, First: "Yeni", SMS: "granted", Email: "granted", CartDaysAgo: 2})
	addUser(t, e.pool, userSpec{ID: 8, First: "Daha", SMS: "granted", Email: "granted", CartDaysAgo: 2})
	c, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND user_id=1`, id); n != 0 {
		t.Errorf("the user who revoked consent got %d messages", n)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND user_id IN (7,8)`, id); n != 4 {
		t.Errorf("new users got %d messages, want 4", n)
	}
	if c.Segment.Shown != before.Segment.Shown || c.Segment.Shown != (Counts{SMS: 2, Email: 1, Total: 2}) {
		t.Errorf("shown changed: %+v", c.Segment.Shown)
	}
	if c.Approval.Approved != (Counts{SMS: 3, Email: 3, Total: 3}) {
		t.Errorf("approved = %+v", c.Approval.Approved)
	}
	if len(c.Approval.Warnings) != 1 || c.Approval.Warnings[0] != "audience_changed" {
		t.Errorf("warnings = %v", c.Approval.Warnings)
	}
	var size int
	var rule string
	if err := e.pool.QueryRow(ctx, `SELECT segment_size, segment_rule::text FROM campaigns WHERE id=$1::uuid`, id).Scan(&size, &rule); err != nil || size != 3 {
		t.Errorf("segment_size = %d, %v; want the approved total 3", size, err)
	}
	if string(c.Segment.Rule) != string(before.Segment.Rule) {
		t.Errorf("approved rule %s differs from the shown rule %s", c.Segment.Rule, before.Segment.Rule)
	}
}

func TestApprove_LongNameAfterValidation(t *testing.T) {
	e, id := approvable(t)
	ctx := context.Background()
	// Valid while every name is short (stored worst case 6), too long for a 70-rune name.
	tpl := content.Content{SMSBody: strings.Repeat("x", 106) + "{{first_name}}", EmailSubject: "s", EmailBody: "b"}
	if _, err := e.svc.EditContent(ctx, id, tpl); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("n", 70)
	addUser(t, e.pool, userSpec{ID: 30, First: long, SMS: "granted", Email: "revoked", CartDaysAgo: 2})
	c, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	if c.Approval.SkippedOverLimit != 1 || c.Approval.Queued.SMS != 2 || c.Approval.Approved.SMS != 3 {
		t.Errorf("approval = %+v", c.Approval)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND user_id=30`, id); n != 0 {
		t.Errorf("over-limit recipient was queued (%d rows)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND char_length(rendered_body) > 160`, id); n != 0 {
		t.Error("a stored message is over 160 runes")
	}
	if n := e.count(t, `SELECT skipped_over_limit FROM campaigns WHERE id=$1::uuid`, id); n != 1 {
		t.Errorf("skipped_over_limit = %d, want 1", n)
	}
}

func TestApprove_EmptyAudience(t *testing.T) {
	e, id := approvable(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE channel_consents SET status='revoked'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); !errors.Is(err, ErrEmptyAudience) {
		t.Fatalf("err = %v, want ErrEmptyAudience", err)
	}
	if n := e.count(t, `SELECT count(*) FROM campaigns WHERE id=$1::uuid AND status='draft' AND approved_at IS NULL`, id); n != 1 {
		t.Error("campaign must stay a draft")
	}
	c, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1, AllowEmptyAudience: true})
	if err != nil || c.Status != StatusApproved || c.Approval.Approved.Total != 0 || c.Approval.Queued.Total != 0 {
		t.Errorf("with the flag: %+v, %v", c, err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid`, id); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
}

func TestApprove_Preconditions(t *testing.T) {
	e, id := draftEnv(t) // rule, no content
	ctx := context.Background()
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); !errors.Is(err, ErrNoContent) {
		t.Errorf("no content: %v", err)
	}
	var bare string
	if err := e.pool.QueryRow(ctx, `INSERT INTO campaigns (brief) VALUES ('x') RETURNING id::text`).Scan(&bare); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, bare, ApproveOptions{Revision: 1}); !errors.Is(err, ErrNoSegment) {
		t.Errorf("no rule: %v", err)
	}
	if _, err := e.svc.Approve(ctx, "00000000-0000-0000-0000-000000000000", ApproveOptions{Revision: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE campaigns SET status='cancelled' WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); !errors.Is(err, ErrInvalidState) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestApprove_LocksContentAndStream(t *testing.T) {
	e, id := approvable(t)
	ctx := context.Background()
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	rows := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id)
	if _, err := e.svc.EditContent(ctx, id, content.Content{SMSBody: "a", EmailSubject: "s", EmailBody: "b"}); !errors.Is(err, ErrInvalidState) {
		t.Errorf("edit after approval: %v", err)
	}
	if _, err := e.svc.StreamContent(ctx, id); !errors.Is(err, ErrInvalidState) {
		t.Errorf("stream after approval: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id); n != rows {
		t.Errorf("content rows changed after approval: %d -> %d", rows, n)
	}
}

func TestApprove_RollsBackOnFailure(t *testing.T) {
	e, id := approvable(t)
	ctx := context.Background()
	for _, ddl := range []string{
		`CREATE FUNCTION boom() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'boom'; END $$`,
		`CREATE TRIGGER boom_email BEFORE INSERT ON messages FOR EACH ROW WHEN (NEW.channel = 'email') EXECUTE FUNCTION boom()`,
	} {
		if _, err := e.pool.Exec(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); err == nil {
		t.Fatal("approval must fail when the email insert fails")
	}
	if n := e.count(t, `SELECT count(*) FROM messages`); n != 0 {
		t.Errorf("messages = %d, want 0 (sms rows must roll back with the email failure)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM campaigns WHERE id=$1::uuid AND status='draft' AND approved_at IS NULL`, id); n != 1 {
		t.Error("campaign must stay a draft")
	}
}

// The human approves the revision they saw. A newer one (a regenerate, a second
// tab) must not be queued unseen.
func TestApprove_PinsTheRevisionTheHumanSaw(t *testing.T) {
	e, id := approvable(t) // revision 1
	ctx := context.Background()
	if _, err := e.svc.EditContent(ctx, id, content.Content{SMSBody: "Başka metin", EmailSubject: "s", EmailBody: "b"}); err != nil { // revision 2
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 1}); !errors.Is(err, ErrContentChanged) {
		t.Fatalf("approving revision 1 while 2 is current: err = %v, want ErrContentChanged", err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages`); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM campaigns WHERE id=$1::uuid AND status='draft'`, id); n != 1 {
		t.Error("campaign must stay a draft")
	}
	c, err := e.svc.Approve(ctx, id, ApproveOptions{Revision: 2})
	if err != nil || c.Status != StatusApproved {
		t.Fatalf("approving revision 2: %+v, %v", c, err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND rendered_body='Başka metin'`, id); n != 2 {
		t.Errorf("sms messages with the approved text = %d, want 2", n)
	}
}

func TestApprove_RevisionIsRequired(t *testing.T) {
	e, id := approvable(t)
	if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{}); !errors.Is(err, ErrRevisionRequired) {
		t.Fatalf("err = %v, want ErrRevisionRequired", err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages`); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
}

func TestApprove_RetryNeedsNoRevision(t *testing.T) {
	e, id := approvable(t)
	if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if c, err := e.svc.Approve(context.Background(), id, ApproveOptions{}); err != nil || c.Status != StatusApproved {
		t.Errorf("a retry of a finished approval must return the stored result: %+v, %v", c, err)
	}
}

func TestIdempotencyKey_CaseInsensitiveCampaignID(t *testing.T) {
	const lower = "0a1b2c3d-4e5f-6789-abcd-ef0123456789"
	upper := strings.ToUpper(lower)
	if IdempotencyKey(upper, 7, segment.ChannelSMS) != IdempotencyKey(lower, 7, segment.ChannelSMS) {
		t.Error("an upper-case campaign id must give the same key as the lower-case one")
	}
	sum := sha256.Sum256([]byte(lower + "|7|sms"))
	if got, want := IdempotencyKey(lower, 7, segment.ChannelSMS), hex.EncodeToString(sum[:]); got != want {
		t.Errorf("key changed for lower-case ids: %s, want %s (stored Phase 5 keys must stay valid)", got, want)
	}
}

func TestApprove_NextAttemptAtComesFromClock(t *testing.T) {
	e, id := approvable(t)
	if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id=$1::uuid AND next_attempt_at <> $2`, id, testNow); n != 0 {
		t.Errorf("%d messages have a next_attempt_at that is not the service clock's now", n)
	}
}

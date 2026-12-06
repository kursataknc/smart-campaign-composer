package campaign

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func approved(t *testing.T) (*env, string) {
	t.Helper()
	e, id := approvable(t)
	if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	return e, id
}

func TestProgress_CountsByChannelAndStatus(t *testing.T) {
	e, id := approved(t) // sms: users 1,2; email: user 2
	ctx := context.Background()
	for _, q := range []string{
		`UPDATE messages SET status='sent' WHERE campaign_id=$1::uuid AND channel='sms' AND user_id=1`,
		`UPDATE messages SET status='failed' WHERE campaign_id=$1::uuid AND channel='sms' AND user_id=2`,
		`UPDATE messages SET status='sending' WHERE campaign_id=$1::uuid AND channel='email'`,
	} {
		if _, err := e.pool.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	p, err := e.svc.Progress(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusApproved || p.Total != 3 {
		t.Errorf("progress = %+v", p)
	}
	if want := (StatusCounts{Sent: 1, Failed: 1}); p.SMS != want {
		t.Errorf("sms = %+v, want %+v", p.SMS, want)
	}
	if want := (StatusCounts{Sending: 1}); p.Email != want {
		t.Errorf("email = %+v, want %+v", p.Email, want)
	}
	if len(p.Warnings) != 0 {
		t.Errorf("warnings = %v", p.Warnings)
	}
}

func TestProgress_UnknownCampaign(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"nope", "00000000-0000-4000-8000-000000000000"} {
		if _, err := e.svc.Progress(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Progress(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestProgress_AllRecipientsSkippedIsVisible(t *testing.T) {
	e, id := approved(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE messages SET status='skipped' WHERE campaign_id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Progress(ctx, id)
	if err != nil || !reflect.DeepEqual(p.Warnings, []string{WarningAllSkipped}) {
		t.Fatalf("progress warnings = %v, %v", p.Warnings, err)
	}
	c, err := e.svc.Get(ctx, id)
	if err != nil || c.Approval == nil || !reflect.DeepEqual(c.Approval.Warnings, []string{WarningAllSkipped}) {
		t.Fatalf("campaign approval warnings = %+v, %v", c.Approval, err)
	}
}

func TestProgress_SomeSentIsNotAllSkipped(t *testing.T) {
	e, id := approved(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE messages SET status='skipped' WHERE campaign_id=$1::uuid AND user_id=1`, id); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.Progress(ctx, id); len(p.Warnings) != 0 {
		t.Errorf("warnings = %v", p.Warnings)
	}
}

// Every recipient over a limit means zero messages although people were
// reachable: also "all skipped" (ADR-0006 deferred note).
func TestProgress_NoMessagesBecauseEveryoneWasOverLimit(t *testing.T) {
	e, id := approved(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `DELETE FROM messages WHERE campaign_id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE campaigns SET skipped_over_limit = 3 WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Progress(ctx, id)
	if err != nil || p.Total != 0 || !reflect.DeepEqual(p.Warnings, []string{WarningAllSkipped}) {
		t.Fatalf("progress = %+v, %v", p, err)
	}
}

// A message that was skipped (consent withdrawn before a resend) after an
// attempt that may have delivered it is not proof that nothing was delivered.
func TestProgress_SkippedAfterAmbiguousAttemptIsNotAllSkipped(t *testing.T) {
	e, id := approved(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE messages SET status='skipped' WHERE campaign_id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO message_attempts (message_id, attempt_no, outcome)
		SELECT id, 1, 'timeout_ambiguous' FROM messages WHERE campaign_id=$1::uuid AND user_id=1 AND channel='sms'`, id); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Progress(ctx, id)
	if err != nil || len(p.Warnings) != 0 {
		t.Fatalf("warnings = %v, err = %v", p.Warnings, err)
	}
}

// A clean attempt history does not hide the warning.
func TestProgress_SkippedAfterCleanFailureIsStillAllSkipped(t *testing.T) {
	e, id := approved(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE messages SET status='skipped' WHERE campaign_id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO message_attempts (message_id, attempt_no, outcome)
		SELECT id, 1, 'transient' FROM messages WHERE campaign_id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Progress(ctx, id)
	if err != nil || !reflect.DeepEqual(p.Warnings, []string{WarningAllSkipped}) {
		t.Fatalf("warnings = %v, err = %v", p.Warnings, err)
	}
}

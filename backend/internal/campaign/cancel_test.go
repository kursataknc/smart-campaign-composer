package campaign

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

func approveAt(t *testing.T, e *env, id string, at *time.Time) Campaign {
	t.Helper()
	c, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) queue() *queue.Queue { return queue.New(e.pool, e.clk) }

func TestCancel_Scheduled_SkipsEveryQueuedRow(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	e.clk.Advance(time.Minute)
	c, err := e.svc.Cancel(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != StatusCancelled || c.CancelledAt == nil || !c.CancelledAt.Equal(e.clk.Now()) {
		t.Fatalf("campaign = %+v", c)
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped' AND last_error = 'campaign cancelled'`, id); got != 3 {
		t.Errorf("skipped rows = %d, want 3", got)
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status <> 'skipped'`, id); got != 0 {
		t.Errorf("rows not skipped = %d", got)
	}
	if got := e.count(t, `SELECT count(*) FROM message_attempts`); got != 0 {
		t.Errorf("attempts = %d: nothing was sent", got)
	}
	// Nothing is claimable later, even at the original send time.
	e.clk.Set(testNow.Add(2 * time.Hour))
	if got, err := e.queue().Claim(context.Background(), provider.ChannelSMS, 10, time.Minute); err != nil || len(got) != 0 {
		t.Errorf("claimed %d after cancel, %v", len(got), err)
	}
}

func TestCancel_TwiceIsIdempotent(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	first, err := e.svc.Cancel(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	second, err := e.svc.Cancel(context.Background(), id)
	if err != nil || second.Status != StatusCancelled || !second.CancelledAt.Equal(*first.CancelledAt) {
		t.Fatalf("second cancel = %+v, %v; want the first cancel's result", second, err)
	}
}

func TestCancel_ConcurrentDouble(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := e.svc.Cancel(context.Background(), id)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a concurrent cancel failed: %v", err)
		}
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped'`, id); got != 3 {
		t.Errorf("skipped = %d, want 3", got)
	}
}

func TestCancel_AfterFirstClaim_TooLate(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, nil)
	if got, err := e.queue().Claim(context.Background(), provider.ChannelSMS, 1, time.Minute); err != nil || len(got) != 1 {
		t.Fatalf("claim: %d, %v", len(got), err)
	}
	_, err := e.svc.Cancel(context.Background(), id)
	if !errors.Is(err, ErrCancelTooLate) {
		t.Fatalf("err = %v, want ErrCancelTooLate", err)
	}
	if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped'`, id); got != 0 {
		t.Errorf("a refused cancel skipped %d rows", got)
	}
	if got := e.count(t, `SELECT count(*) FROM campaigns WHERE id = $1::uuid AND status = 'sending' AND cancelled_at IS NULL`, id); got != 1 {
		t.Error("the campaign must be untouched")
	}
}

func TestCancel_CompletedAndDraftAndUnknown(t *testing.T) {
	e, id := approvable(t)
	if _, err := e.svc.Cancel(context.Background(), id); !errors.Is(err, ErrInvalidState) {
		t.Errorf("draft: err = %v, want ErrInvalidState", err)
	}
	done := campaignWithMessages(t, e, "completed", "sent")
	if _, err := e.svc.Cancel(context.Background(), done); !errors.Is(err, ErrCancelTooLate) {
		t.Errorf("completed: err = %v, want ErrCancelTooLate", err)
	}
	for _, bad := range []string{"nope", "00000000-0000-0000-0000-000000000000"} {
		if _, err := e.svc.Cancel(context.Background(), bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", bad, err)
		}
	}
}

// Whichever of approve and cancel gets the campaign row first, the end state is
// consistent: approved with every row queued, or (cancel came second) cancelled
// with every row skipped; a cancel before the approval is refused.
func TestApproveAndCancel_Concurrent(t *testing.T) {
	for i := 0; i < 15; i++ {
		i := i
		t.Run(fmt.Sprintf("round%d", i), func(t *testing.T) { // one subtest per round: its database is dropped at once
			e, id := approvable(t)
			start := make(chan struct{})
			var wg sync.WaitGroup
			var approveErr, cancelErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				_, approveErr = e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(testNow.Add(time.Hour))})
			}()
			go func() {
				defer wg.Done()
				<-start
				_, cancelErr = e.svc.Cancel(context.Background(), id)
			}()
			close(start)
			wg.Wait()
			if approveErr != nil {
				t.Fatalf("round %d: approve: %v", i, approveErr)
			}
			status := e.state(t, id)
			switch {
			case errors.Is(cancelErr, ErrInvalidState):
				if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'queued'`, id); got != 3 || status[:8] != "approved" {
					t.Fatalf("round %d: cancel lost but state = %s, queued = %d", i, status, got)
				}
			case cancelErr == nil:
				if got := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'skipped'`, id); got != 3 || status[:9] != "cancelled" {
					t.Fatalf("round %d: cancel won but state = %s, skipped = %d", i, status, got)
				}
			default:
				t.Fatalf("round %d: cancel: %v", i, cancelErr)
			}
		})
	}
}

// The race the claim gate exists for, with real goroutines and a repeated run:
// a cancel and the first claim contest the campaign row. Exactly one wins, and
// the end state never mixes them: either the cancel succeeded and no row was
// leased, or the cancel was refused and the leased rows belong to a sending
// campaign.
func TestCancelAndFirstClaim_Concurrent(t *testing.T) {
	cancelWins, claimWins := 0, 0
	for i := 0; i < 30; i++ {
		i := i
		t.Run(fmt.Sprintf("round%d", i), func(t *testing.T) {
			e, id := approvable(t)
			approveAt(t, e, id, nil)
			start := make(chan struct{})
			var wg sync.WaitGroup
			var cancelErr error
			claimed := 0
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				_, cancelErr = e.svc.Cancel(context.Background(), id)
			}()
			go func() {
				defer wg.Done()
				<-start
				got, _ := e.queue().Claim(context.Background(), provider.ChannelSMS, 10, time.Minute)
				claimed = len(got)
			}()
			close(start)
			wg.Wait()
			leased := e.count(t, `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND status = 'sending'`, id)
			status := e.count(t, `SELECT count(*) FROM campaigns WHERE id = $1::uuid AND status = 'cancelled'`, id)
			switch {
			case cancelErr == nil:
				cancelWins++
				if leased != 0 || claimed != 0 || status != 1 {
					t.Fatalf("round %d: cancel won but %d rows leased (claim returned %d), cancelled = %d", i, leased, claimed, status)
				}
			case errors.Is(cancelErr, ErrCancelTooLate):
				claimWins++
				if leased != claimed || claimed == 0 || status != 0 {
					t.Fatalf("round %d: claim won but leased = %d, claim returned %d, cancelled = %d", i, leased, claimed, status)
				}
			default:
				t.Fatalf("round %d: cancel: %v", i, cancelErr)
			}
		})
	}
	t.Logf("cancel won %d, first claim won %d of 30", cancelWins, claimWins)
}

func TestCancelHealsAfterACrashBetweenItsTwoSteps(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	// The status commit happened; the process died before SkipCancelled.
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid`, id, testNow); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(testNow.Add(2 * time.Hour))
	if got, _ := e.queue().Claim(context.Background(), provider.ChannelSMS, 10, time.Minute); len(got) != 0 {
		t.Fatalf("claimed %d rows of a cancelled campaign", len(got))
	}
	if n, err := e.queue().SkipCancelled(context.Background()); err != nil || n != 3 {
		t.Fatalf("heal skipped %d, %v; want 3", n, err)
	}
	// A cancel repeated after the heal changes nothing.
	if _, err := e.svc.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

func TestProgress_ScheduledAndCancelledCarryNoAllSkippedWarning(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	p, err := e.svc.Progress(context.Background(), id)
	if err != nil || p.Status != StatusApproved || p.Total != 3 || p.SMS.Queued != 2 || p.Email.Queued != 1 || len(p.Warnings) != 0 {
		t.Fatalf("scheduled progress = %+v, %v", p, err)
	}
	if _, err := e.svc.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	p, err = e.svc.Progress(context.Background(), id)
	if err != nil || p.Status != StatusCancelled || p.SMS.Skipped != 2 || p.Email.Skipped != 1 || len(p.Warnings) != 0 {
		t.Fatalf("cancelled progress = %+v, %v; the skipped rows are the cancel, not an all-skipped campaign", p, err)
	}
}

func TestCancelledCampaignIsCompleteInGet(t *testing.T) {
	e, id := approvable(t)
	approveAt(t, e, id, sendAtOf(testNow.Add(time.Hour)))
	if _, err := e.svc.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	c, err := e.svc.Get(context.Background(), id)
	if err != nil || c.Status != StatusCancelled || c.CancelledAt == nil || c.Approval == nil || c.Approval.SendAt == nil || len(c.Approval.Warnings) != 0 {
		t.Fatalf("campaign = %+v, approval = %+v, %v", c, c.Approval, err)
	}
}

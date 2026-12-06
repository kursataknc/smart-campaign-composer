package campaign

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestValidateSendAt_Bounds(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	plus3 := time.FixedZone("UTC+3", 3*3600)
	tests := []struct {
		name string
		at   time.Time
		err  error
	}{
		{"exactly the past tolerance", now.Add(-PastTolerance), nil},
		{"one microsecond past the tolerance", now.Add(-PastTolerance - time.Microsecond), ErrSendAtPast},
		{"sub-microsecond excess is rounded away, as Postgres does", now.Add(-PastTolerance - 500*time.Nanosecond), nil},
		{"now", now, nil},
		{"exactly the horizon", now.Add(MaxScheduleHorizon), nil},
		{"one microsecond past the horizon", now.Add(MaxScheduleHorizon + time.Microsecond), ErrSendAtTooFar},
		{"far past", now.Add(-48 * time.Hour), ErrSendAtPast},
		{"far future", now.Add(400 * 24 * time.Hour), ErrSendAtTooFar},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSendAt(now, tc.at)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if err == nil && got.Location() != time.UTC {
				t.Errorf("result zone = %v, want UTC", got.Location())
			}
		})
	}
	t.Run("an offset input is the same instant in UTC", func(t *testing.T) {
		in := time.Date(2026, 12, 14, 14, 30, 0, 0, plus3)
		got, err := ValidateSendAt(now, in)
		if err != nil || !got.Equal(in) || got.Location() != time.UTC || got.Hour() != 11 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("the result is rounded to microseconds", func(t *testing.T) {
		in := now.Add(time.Hour + 123*time.Nanosecond)
		got, err := ValidateSendAt(now, in)
		if err != nil || got.Nanosecond()%1000 != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}

func sendAtOf(t time.Time) *time.Time { return &t }

func TestApprove_WithSendAt_QueuesRowsForThatTime(t *testing.T) {
	e, id := approvable(t)
	at := testNow.Add(90 * time.Minute)
	c, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(at.In(time.FixedZone("x", 3*3600)))})
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != StatusApproved || c.Approval == nil || c.Approval.SendAt == nil || !c.Approval.SendAt.Equal(at) || c.Approval.SendAt.Location() != time.UTC {
		t.Fatalf("campaign = %+v approval = %+v", c, c.Approval)
	}
	var rows, due int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*), count(*) FILTER (WHERE next_attempt_at = $2 AND status = 'queued') FROM messages WHERE campaign_id = $1::uuid`, id, at).Scan(&rows, &due); err != nil {
		t.Fatal(err)
	}
	if rows != 3 || due != 3 {
		t.Errorf("rows = %d, of which queued for send_at = %d; want 3 and 3", rows, due)
	}
}

func TestApprove_NoSendAt_StaysImmediate(t *testing.T) {
	e, id := approvable(t)
	c, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if c.Approval.SendAt != nil {
		t.Errorf("send_at = %v, want none", c.Approval.SendAt)
	}
	var now int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid AND next_attempt_at = $2`, id, testNow).Scan(&now); err != nil || now != 3 {
		t.Errorf("rows due at approval time = %d, %v; want 3", now, err)
	}
}

func TestApprove_SendAtOutOfBounds_ChangesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		at  time.Time
		err error
	}{
		"past":    {testNow.Add(-PastTolerance - time.Microsecond), ErrSendAtPast},
		"too far": {testNow.Add(MaxScheduleHorizon + time.Microsecond), ErrSendAtTooFar},
	} {
		t.Run(name, func(t *testing.T) {
			e, id := approvable(t)
			_, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(tc.at)})
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			var status string
			var rows int
			if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT status::text FROM campaigns WHERE id = $1::uuid), (SELECT count(*) FROM messages WHERE campaign_id = $1::uuid)`, id).Scan(&status, &rows); err != nil {
				t.Fatal(err)
			}
			if status != "draft" || rows != 0 {
				t.Errorf("status = %s, rows = %d; want draft and 0", status, rows)
			}
		})
	}
}

func TestApprove_SendAtBoundariesAreAccepted(t *testing.T) {
	for name, at := range map[string]time.Time{"past tolerance": testNow.Add(-PastTolerance), "horizon": testNow.Add(MaxScheduleHorizon)} {
		t.Run(name, func(t *testing.T) {
			e, id := approvable(t)
			if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(at)}); err != nil {
				t.Fatalf("boundary refused: %v", err)
			}
		})
	}
}

// A retry of an approval that already happened must not be judged against the
// clock again: the same request, sent after the time has passed, is a replay.
func TestApprove_ReplayAfterDue_ReturnsStored(t *testing.T) {
	e, id := approvable(t)
	at := testNow.Add(10 * time.Minute)
	first, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(at)})
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(3 * time.Hour)
	for _, o := range []ApproveOptions{
		{Revision: 1, SendAt: sendAtOf(at)},
		{Revision: 1, SendAt: sendAtOf(at.Add(time.Hour))}, // a different time: the stored one stands
		{Revision: 1},
	} {
		again, err := e.svc.Approve(context.Background(), id, o)
		if err != nil {
			t.Fatalf("replay %+v: %v", o, err)
		}
		if again.Approval.SendAt == nil || !again.Approval.SendAt.Equal(*first.Approval.SendAt) {
			t.Errorf("replay send_at = %v, want %v", again.Approval.SendAt, first.Approval.SendAt)
		}
	}
	var rows int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE campaign_id = $1::uuid`, id).Scan(&rows); err != nil || rows != 3 {
		t.Errorf("rows = %d, %v; want 3 (no second batch)", rows, err)
	}
}

func TestList_CarriesSendAt(t *testing.T) {
	e, id := approvable(t)
	at := testNow.Add(time.Hour)
	if _, err := e.svc.Approve(context.Background(), id, ApproveOptions{Revision: 1, SendAt: sendAtOf(at)}); err != nil {
		t.Fatal(err)
	}
	items, _, err := e.svc.List(context.Background(), ListOptions{Limit: 10})
	if err != nil || len(items) != 1 || items[0].SendAt == nil || !items[0].SendAt.Equal(at) {
		t.Fatalf("items = %+v, %v", items, err)
	}
}

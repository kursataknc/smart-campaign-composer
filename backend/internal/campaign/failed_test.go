package campaign

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func (e *env) attempt(t *testing.T, messageUser int64, no int, outcome string, status int) {
	t.Helper()
	var st *int
	if status != 0 {
		st = &status
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO message_attempts (message_id, attempt_no, outcome, http_status, at)
		SELECT id, $2, $3, $4, $5 FROM messages WHERE user_id = $1`, messageUser, no, outcome, st, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestFailed_RowsTotalsAndAmbiguity(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "failed", "sent", "failed", "failed", "skipped") // users 1..5
	campaignWithMessages(t, e, "completed", "failed")                                              // another campaign
	// 1: ambiguous first, then a clean 500: the earlier try may have delivered.
	e.attempt(t, 1, 1, "timeout_ambiguous", 0)
	e.attempt(t, 1, 2, "transient", 500)
	e.attempt(t, 3, 1, "permanent", 422)
	e.attempt(t, 4, 1, "lease_expired", 0)
	if _, err := e.pool.Exec(ctx, `UPDATE messages SET attempt_base = 3 WHERE user_id = 3`); err != nil {
		t.Fatal(err)
	}

	p, err := e.svc.Failed(ctx, id, FailedOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 3 || p.Ambiguous != 2 || p.Next == 0 || len(p.Messages) != 2 {
		t.Fatalf("page = %+v", p)
	}
	rest, err := e.svc.Failed(ctx, id, FailedOptions{Limit: 2, After: p.Next})
	if err != nil || rest.Next != 0 || rest.Total != 3 || len(rest.Messages) != 1 {
		t.Fatalf("rest = %+v, %v", rest, err)
	}
	var got []string
	for _, m := range append(p.Messages, rest.Messages...) {
		got = append(got, fmt.Sprintf("%d/%s/%d/%s/%d/%t", m.UserID, m.Channel, m.Tries, m.Outcome, m.HTTPStatus, m.Ambiguous))
	}
	want := "[1/sms/5/transient/500/true 3/sms/2/permanent/422/false 4/sms/5/lease_expired/0/true]"
	if fmt.Sprint(got) != want {
		t.Errorf("rows = %v, want %s", got, want)
	}
}

func TestFailed_NoneNotFoundAndBadPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "sent")
	p, err := e.svc.Failed(ctx, id, FailedOptions{Limit: 20})
	if err != nil || p.Messages == nil || len(p.Messages) != 0 || p.Total != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := e.svc.Failed(ctx, "00000000-0000-0000-0000-000000000000", FailedOptions{Limit: 20}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	for _, o := range []FailedOptions{{Limit: 0}, {Limit: 101}, {Limit: 20, After: -1}} {
		if _, err := e.svc.Failed(ctx, id, o); !errors.Is(err, ErrBadPage) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// A page of failures must cost what the page and the campaign's failures
// cost, not what the whole message_attempts table costs. With sequential scans
// disabled the plan shows which access path the query was written for.
func TestFailed_PageQueryUsesTheFailedIndex(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := campaignWithMessages(t, e, "completed", "failed", "failed")
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN `+failedPageSQL, id, int64(0), 21)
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
	if !strings.Contains(plan, "messages_failed_idx") {
		t.Errorf("page plan does not use messages_failed_idx:\n%s", plan)
	}
	if strings.Contains(plan, "SubPlan") {
		t.Errorf("page plan hashes a subplan over all attempts:\n%s", plan)
	}
}

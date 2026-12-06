package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// completedWithFailure is a completed campaign whose n messages all failed.
func (f *fixture) completedWithFailure(t *testing.T, n int) string {
	t.Helper()
	id := f.approvedWithMessages(t, n)
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `UPDATE messages SET status = 'failed', attempts = 5 WHERE campaign_id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE campaigns SET status = 'completed' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRetryFailedEndpoint(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 2)
	path := "/campaigns/" + id + "/retry-failed"

	for name, tc := range map[string]struct {
		ct, body string
		status   int
		code     string
	}{
		"no body":       {"", "", 415, "unsupported_media_type"},
		"form post":     {"text/plain", "{}", 415, "unsupported_media_type"},
		"unknown field": {"application/json", `{"force":true}`, 400, "invalid_request"},
	} {
		r := f.do(t, "POST", path, tc.ct, tc.body)
		if r.Status != tc.status || get(r.JSON, "error", "code") != tc.code {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'failed'`); n != 2 {
		t.Fatalf("a refused request requeued rows: %d failed left", n)
	}

	r := f.postJSON(t, path, `{"round":0}`)
	if r.Status != 200 || get(r.JSON, "requeued") != 2.0 || get(r.JSON, "campaign", "status") != "sending" || get(r.JSON, "campaign", "id") != id {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if again := f.postJSON(t, path, `{"round":0}`); again.Status != 409 || get(again.JSON, "error", "code") != "invalid_state" {
		t.Errorf("second call: %d %s", again.Status, again.Raw)
	}
	if nf := f.postJSON(t, "/campaigns/00000000-0000-0000-0000-000000000000/retry-failed", `{"round":0}`); nf.Status != 404 {
		t.Errorf("unknown campaign: %d", nf.Status)
	}
}

// Before the retry the stream closes at once; after it, it stays open, follows
// the campaign back to completed and then closes.
func TestEvents_ResentCampaignIsFollowedBackToCompleted(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 1)
	es := f.eventsServer(t, 10*time.Millisecond, time.Minute)
	if r := f.postJSON(t, "/campaigns/"+id+"/retry-failed", `{"round":0}`); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, fr := openEvents(t, ctx, es.URL+"/campaigns/"+id+"/events")
	next := func() string {
		select {
		case b := <-fr.ch:
			return b
		case <-ctx.Done():
			t.Fatal("no event")
			return ""
		}
	}
	if first := next(); !strings.Contains(first, `"status":"sending"`) || !strings.Contains(first, `"queued":1`) {
		t.Fatalf("first event = %s", first)
	}
	select {
	case <-fr.eof:
		t.Fatal("the stream closed while the campaign was sending")
	case <-time.After(100 * time.Millisecond):
	}
	for _, q := range []string{`UPDATE messages SET status = 'sent'`, `UPDATE campaigns SET status = 'completed'`} {
		if _, err := f.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var last string
	for !strings.Contains(last, `"status":"completed"`) {
		last = next()
	}
	if !strings.Contains(last, `"sent":1`) {
		t.Errorf("final event = %s", last)
	}
	select {
	case <-fr.eof:
	case <-ctx.Done():
		t.Fatal("the stream did not close after completed")
	}
}

// round is required: the Phase 12 body {} no longer starts a resend.
func TestRetryFailedEndpoint_RoundIsRequired(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 1)
	path := "/campaigns/" + id + "/retry-failed"
	for _, body := range []string{`{}`, `{"confirm_ambiguous":true}`, `{"round":-1}`, `{"round":"0"}`, `{"round":null}`, `{"round":1.5}`} {
		r := f.postJSON(t, path, body)
		if r.Status != 400 || get(r.JSON, "error", "code") != "invalid_request" {
			t.Errorf("%s: %d %s", body, r.Status, r.Raw)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'failed'`); n != 1 {
		t.Fatalf("a refused request requeued rows: %d failed left", n)
	}
}

func (f *fixture) markAmbiguous(t *testing.T, id string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO message_attempts (message_id, attempt_no, outcome)
		SELECT id, 1, 'timeout_ambiguous' FROM messages WHERE campaign_id = $1::uuid ORDER BY id LIMIT 1`, id); err != nil {
		t.Fatal(err)
	}
}

// Ambiguous messages need the sender's confirmation on the server: a direct API
// call cannot skip it, and a refused call queues nothing.
func TestRetryFailedEndpoint_AmbiguousNeedsConfirmation(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 2)
	f.markAmbiguous(t, id)
	path := "/campaigns/" + id + "/retry-failed"
	for _, body := range []string{`{"round":0}`, `{"round":0,"confirm_ambiguous":false}`} {
		r := f.postJSON(t, path, body)
		if r.Status != 409 || get(r.JSON, "error", "code") != "retry_confirmation_required" {
			t.Fatalf("%s: %d %s", body, r.Status, r.Raw)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'failed'`); n != 2 {
		t.Fatalf("a refused resend requeued rows: %d failed left", n)
	}
	if get(f.do(t, "GET", "/campaigns/"+id, "", "").JSON, "status") != "completed" {
		t.Errorf("the campaign was reopened")
	}
	r := f.postJSON(t, path, `{"round":0,"confirm_ambiguous":true}`)
	if r.Status != 200 || get(r.JSON, "requeued") != 2.0 {
		t.Fatalf("confirmed: %d %s", r.Status, r.Raw)
	}
}

func TestRetryFailedEndpoint_StaleRoundAndLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.completedWithFailure(t, 1)
	path := "/campaigns/" + id + "/retry-failed"
	if r := f.postJSON(t, path, `{"round":2,"confirm_ambiguous":true}`); r.Status != 409 || get(r.JSON, "error", "code") != "retry_round_stale" {
		t.Errorf("stale: %d %s", r.Status, r.Raw)
	}
	for round := 0; round < 3; round++ {
		if r := f.postJSON(t, path, fmt.Sprintf(`{"round":%d}`, round)); r.Status != 200 {
			t.Fatalf("round %d: %d %s", round, r.Status, r.Raw)
		}
		for _, q := range []string{`UPDATE messages SET status = 'failed'`, `UPDATE campaigns SET status = 'completed'`} {
			if _, err := f.pool.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := f.postJSON(t, path, `{"round":3}`)
	if r.Status != 409 || get(r.JSON, "error", "code") != "retry_limit_reached" {
		t.Fatalf("fourth round: %d %s", r.Status, r.Raw)
	}
	if r := f.postJSON(t, path, `{"round":0}`); get(r.JSON, "error", "code") != "retry_round_stale" {
		t.Errorf("old round after the limit: %d %s", r.Status, r.Raw)
	}
	fr := f.do(t, "GET", "/campaigns/"+id+"/messages/failed", "", "")
	if get(fr.JSON, "retry_round") != 3.0 || get(fr.JSON, "max_retry_rounds") != 3.0 {
		t.Errorf("failed page rounds: %s", fr.Raw)
	}
}

package api_test

import (
	"context"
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

	r := f.postJSON(t, path, `{}`)
	if r.Status != 200 || get(r.JSON, "requeued") != 2.0 || get(r.JSON, "campaign", "status") != "sending" || get(r.JSON, "campaign", "id") != id {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if again := f.postJSON(t, path, `{}`); again.Status != 409 || get(again.JSON, "error", "code") != "invalid_state" {
		t.Errorf("second call: %d %s", again.Status, again.Raw)
	}
	if nf := f.postJSON(t, "/campaigns/00000000-0000-0000-0000-000000000000/retry-failed", `{}`); nf.Status != 404 {
		t.Errorf("unknown campaign: %d", nf.Status)
	}
}

// Before the retry the stream closes at once; after it, it stays open, follows
// the campaign back to completed and then closes.
func TestEvents_ResentCampaignIsFollowedBackToCompleted(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 1)
	es := f.eventsServer(t, 10*time.Millisecond, time.Minute)
	if r := f.postJSON(t, "/campaigns/"+id+"/retry-failed", `{}`); r.Status != 200 {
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

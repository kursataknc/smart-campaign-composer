package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/dispatch"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

func TestFailedMessagesEndpoint(t *testing.T) {
	f := newFixture(t)
	id := f.completedWithFailure(t, 2)
	path := "/campaigns/" + id + "/messages/failed"
	r := f.do(t, "GET", path+"?limit=1", "", "")
	items, _ := get(r.JSON, "messages").([]any)
	if r.Status != 200 || get(r.JSON, "total") != 2.0 || get(r.JSON, "ambiguous") != 0.0 || get(r.JSON, "retry_round") != 0.0 || get(r.JSON, "max_retry_rounds") != 3.0 || len(items) != 1 || get(r.JSON, "next_after") == nil {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	m := items[0].(map[string]any)
	for _, k := range []string{"id", "user_id", "channel", "tries", "outcome", "http_status", "ambiguous"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %q in %v", k, m)
		}
	}
	if len(m) != 7 || m["http_status"] != nil {
		t.Errorf("fields = %v", m)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?after=x", "?after=0", "?after=-1", "?before=1"} {
		if bad := f.do(t, "GET", path+query, "", ""); bad.Status != 400 || get(bad.JSON, "error", "code") != "invalid_request" {
			t.Errorf("%q: %d %s", query, bad.Status, bad.Raw)
		}
	}
	if nf := f.do(t, "GET", "/campaigns/nope/messages/failed", "", ""); nf.Status != 404 {
		t.Errorf("unknown: %d", nf.Status)
	}
}

// A provider may repeat the address in its error body. That text is stored in
// last_error and must never reach a client.
func TestFailed_ProviderEchoingContactDataStaysPrivate(t *testing.T) {
	for _, status := range []int{422, 500} {
		f := newFixture(t)
		ctx := context.Background()
		id := f.approvedWithMessages(t, 1) // user 1001, sms
		if _, err := f.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_subject, rendered_body, idempotency_key)
			VALUES ($1::uuid, 1001, 'email', 's', 'b', 'echo-email')`, id); err != nil {
			t.Fatal(err)
		}
		echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body) // {"to":...} comes back inside the error
			w.WriteHeader(status)
			quoted := strings.ReplaceAll(string(body), `"`, `'`)
			_, _ = io.WriteString(w, `{"error":"rejected `+quoted+`"}`)
		}))
		defer echo.Close()
		clk := clock.NewFake(time.Now().Add(time.Hour))
		q := queue.New(f.pool, clk)
		d, err := dispatch.New(q, provider.NewHTTPSender(echo.URL, time.Second), clk, dispatch.Config{
			RatePerSec: 1000, Lease: time.Minute, SendTimeout: time.Second,
			Policy: dispatch.Policy{MaxAttempts: 1, BackoffBase: time.Second, BackoffMax: time.Second},
		}, func() float64 { return 0 }, func(_ context.Context, w time.Duration) error { clk.Advance(w); return nil })
		if err != nil {
			t.Fatal(err)
		}
		for _, ch := range dispatch.Channels {
			if worked, err := d.RunOnce(ctx, ch); err != nil || !worked {
				t.Fatalf("%s: %v %v", ch, worked, err)
			}
		}
		if _, err := q.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		contacts := []string{"+905500001001", "u1001@example.test"}
		for _, c := range contacts { // precondition: the echo really was stored
			if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'failed' AND last_error LIKE '%' || $1 || '%'`, c); n != 1 {
				t.Fatalf("%d: last_error does not carry %s, the test proves nothing", status, c)
			}
		}
		r := f.do(t, "GET", "/campaigns/"+id+"/messages/failed", "", "")
		if r.Status != 200 || get(r.JSON, "total") != 2.0 {
			t.Fatalf("%d %s", r.Status, r.Raw)
		}
		all := r.Raw + f.do(t, "GET", "/campaigns", "", "").Raw + f.do(t, "GET", "/campaigns/"+id, "", "").Raw +
			f.postJSON(t, "/campaigns/"+id+"/retry-failed", `{"round":0}`).Raw
		for _, secret := range append(contacts, "rejected") {
			if strings.Contains(all, secret) {
				t.Errorf("%d: a response carries %q: %s", status, secret, all)
			}
		}
	}
}

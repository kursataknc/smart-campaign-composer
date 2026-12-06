package api_test

import (
	"context"
	"strings"
	"testing"
	"time"
)

// readyDraft is a draft with an audience and one stored content revision.
func readyDraft(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	r := f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", `{"sms_body":"Selam {{first_name}}!","email_subject":"Konu","email_body":"Gövde"}`)
	if r.Status != 200 {
		t.Fatalf("edit: %d %s", r.Status, r.Raw)
	}
	return f, id
}

func approveBody(sendAt string) string { return `{"revision":1,"send_at":` + sendAt + `}` }

func TestApprove_SendAtIsStoredAsUTCWhateverTheOffset(t *testing.T) {
	// The fixture clock is 2026-12-02T12:00:00Z.
	for name, tc := range map[string]struct{ in, want string }{
		"utc":                 {`"2026-12-02T13:00:00Z"`, "2026-12-02T13:00:00Z"},
		"positive offset":     {`"2026-12-02T16:30:00+03:00"`, "2026-12-02T13:30:00Z"},
		"negative half-hour":  {`"2026-12-02T10:00:00-03:30"`, "2026-12-02T13:30:00Z"},
		"fractional seconds":  {`"2026-12-02T13:00:00.123456Z"`, "2026-12-02T13:00:00.123456Z"},
		"nanoseconds rounded": {`"2026-12-02T13:00:00.1234564Z"`, "2026-12-02T13:00:00.123456Z"},
	} {
		t.Run(name, func(t *testing.T) {
			f, id := readyDraft(t)
			a := f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(tc.in))
			if a.Status != 200 || get(a.JSON, "status") != "approved" || get(a.JSON, "approval", "send_at") != tc.want {
				t.Fatalf("approve: %d %s", a.Status, a.Raw)
			}
			if g := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`); get(g.JSON, "approval", "send_at") != tc.want {
				t.Errorf("replay send_at = %v, want %s", get(g.JSON, "approval", "send_at"), tc.want)
			}
		})
	}
}

func TestApprove_NullOrAbsentSendAtMeansNow(t *testing.T) {
	for _, body := range []string{`{"revision":1}`, `{"revision":1,"send_at":null}`} {
		f, id := readyDraft(t)
		a := f.postJSON(t, "/campaigns/"+id+"/approve", body)
		if a.Status != 200 || get(a.JSON, "approval", "send_at") != nil {
			t.Fatalf("%s: %d %s", body, a.Status, a.Raw)
		}
	}
}

func TestApprove_SendAtErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		in     string
		status int
		code   string
	}{
		"no offset":                  {`"2026-12-02T13:00:00"`, 400, "send_at_invalid"},
		"date only":                  {`"2026-12-03"`, 400, "send_at_invalid"},
		"words":                      {`"tomorrow morning"`, 400, "send_at_invalid"},
		"empty string":               {`""`, 400, "send_at_invalid"},
		"hostile text":               {`"<script>alert(1)</script>"`, 400, "send_at_invalid"},
		"a number":                   {`1796000000`, 400, "invalid_request"},
		"past tolerance, 1us beyond": {`"2026-12-02T11:58:59.999999Z"`, 422, "send_at_in_past"},
		"a day ago":                  {`"2026-12-01T12:00:00Z"`, 422, "send_at_in_past"},
		"horizon, 1us beyond":        {`"2027-01-01T12:00:00.000001Z"`, 422, "send_at_too_far"},
		"next year":                  {`"2027-12-02T12:00:00Z"`, 422, "send_at_too_far"},
	} {
		t.Run(name, func(t *testing.T) {
			f, id := readyDraft(t)
			r := f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(tc.in))
			if r.Status != tc.status || get(r.JSON, "error", "code") != tc.code {
				t.Fatalf("%d %s, want %d %s", r.Status, r.Raw, tc.status, tc.code)
			}
			if strings.Contains(r.Raw, "script") || strings.Contains(r.Raw, "tomorrow") {
				t.Errorf("the error body echoes the input: %s", r.Raw)
			}
			if n := f.count(t, `SELECT count(*) FROM campaigns WHERE id = $1::uuid AND status = 'draft'`, id); n != 1 {
				t.Error("a refused approval must leave the draft")
			}
			if n := f.count(t, `SELECT count(*) FROM messages`); n != 0 {
				t.Errorf("a refused approval queued %d messages", n)
			}
		})
	}
}

func TestApprove_SendAtBoundariesAreAccepted(t *testing.T) {
	for name, in := range map[string]string{
		"past tolerance": `"2026-12-02T11:59:00Z"`,
		"horizon":        `"2027-01-01T12:00:00Z"`,
	} {
		t.Run(name, func(t *testing.T) {
			f, id := readyDraft(t)
			if r := f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(in)); r.Status != 200 {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
		})
	}
}

func TestSendAtErrorSentencesAreFixed(t *testing.T) {
	f, id := readyDraft(t)
	for in, want := range map[string]string{
		`"nope"`:                 "The send time is not a valid RFC 3339 date and time with an offset (for example 2026-12-02T13:00:00Z).",
		`"2026-12-01T12:00:00Z"`: "The send time is in the past.",
		`"2027-12-02T12:00:00Z"`: "The send time is too far ahead (limit: 30 days).",
	} {
		if r := f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(in)); get(r.JSON, "error", "message") != want {
			t.Errorf("%s: message = %v, want %q", in, get(r.JSON, "error", "message"), want)
		}
	}
}

func TestCancel_Endpoint(t *testing.T) {
	f, id := readyDraft(t)
	if r := f.postJSON(t, "/campaigns/"+id+"/cancel", `{}`); r.Status != 409 || get(r.JSON, "error", "code") != "invalid_state" {
		t.Errorf("cancel a draft: %d %s", r.Status, r.Raw)
	}
	if a := f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(`"2026-12-02T14:00:00Z"`)); a.Status != 200 {
		t.Fatalf("approve: %d %s", a.Status, a.Raw)
	}
	c := f.postJSON(t, "/campaigns/"+id+"/cancel", `{}`)
	if c.Status != 200 || get(c.JSON, "status") != "cancelled" || get(c.JSON, "cancelled_at") != "2026-12-02T12:00:00Z" || get(c.JSON, "approval", "send_at") != "2026-12-02T14:00:00Z" || get(c.JSON, "approval", "approved_at") != "2026-12-02T12:00:00Z" {
		t.Fatalf("cancel: %d %s", c.Status, c.Raw)
	}
	if again := f.postJSON(t, "/campaigns/"+id+"/cancel", `{}`); again.Status != 200 || again.Raw != c.Raw {
		t.Errorf("second cancel: %d, same body = %v", again.Status, again.Raw == c.Raw)
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'skipped' AND last_error = 'campaign cancelled'`); n != 3 {
		t.Errorf("skipped rows = %d, want 3", n)
	}
	if g := f.do(t, "GET", "/campaigns/"+id, "", ""); get(g.JSON, "status") != "cancelled" || get(g.JSON, "cancelled_at") == nil {
		t.Errorf("get after cancel: %s", g.Raw)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`); r.Status != 409 {
		t.Errorf("approve a cancelled campaign: %d %s", r.Status, r.Raw)
	}
	if r := f.postJSON(t, "/campaigns/00000000-0000-0000-0000-000000000000/cancel", `{}`); r.Status != 404 {
		t.Errorf("unknown campaign: %d", r.Status)
	}
}

func TestCancel_AfterSendingStartedIs409WithAFixedCode(t *testing.T) {
	f, id := readyDraft(t)
	f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`)
	for _, status := range []string{"sending", "completed"} {
		if _, err := f.pool.Exec(context.Background(), `UPDATE campaigns SET status = $2::campaign_status WHERE id = $1::uuid`, id, status); err != nil {
			t.Fatal(err)
		}
		r := f.postJSON(t, "/campaigns/"+id+"/cancel", `{}`)
		if r.Status != 409 || get(r.JSON, "error", "code") != "cancel_too_late" ||
			get(r.JSON, "error", "message") != "Sending has already started, so this campaign can no longer be cancelled." {
			t.Errorf("%s: %d %s", status, r.Status, r.Raw)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM messages WHERE status = 'skipped'`); n != 0 {
		t.Errorf("a refused cancel skipped %d rows", n)
	}
}

// Like retry-failed, cancel takes a JSON body, so a cross-origin page cannot
// trigger it without a CORS preflight.
func TestCancel_NeedsAJSONBody(t *testing.T) {
	f, id := readyDraft(t)
	f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(`"2026-12-02T14:00:00Z"`))
	if r := f.do(t, "POST", "/campaigns/"+id+"/cancel", "", ""); r.Status != 415 {
		t.Errorf("no body: %d %s", r.Status, r.Raw)
	}
	if r := f.do(t, "POST", "/campaigns/"+id+"/cancel", "text/plain", `{}`); r.Status != 415 {
		t.Errorf("text/plain: %d %s", r.Status, r.Raw)
	}
	if n := f.count(t, `SELECT count(*) FROM campaigns WHERE status = 'cancelled'`); n != 0 {
		t.Error("a malformed request cancelled the campaign")
	}
}

func TestList_CarriesSendAt(t *testing.T) {
	f, id := readyDraft(t)
	f.postJSON(t, "/campaigns/"+id+"/approve", approveBody(`"2026-12-02T14:00:00Z"`))
	r := f.do(t, "GET", "/campaigns", "", "")
	items, _ := r.JSON["campaigns"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["send_at"] != "2026-12-02T14:00:00Z" {
		t.Fatalf("list = %s", r.Raw)
	}
}

func TestEvents_ClosesAfterCancelled(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 2)
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	if first := statusOf(t, fr.next(t, 2*time.Second)); first["status"] != "approved" {
		t.Fatalf("first frame = %v", first)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/cancel", `{}`); r.Status != 200 {
		t.Fatalf("cancel: %d %s", r.Status, r.Raw)
	}
	// Cancel is two steps (ADR-0012 D6): a poll between them reads "cancelled"
	// with the rows still queued. That frame keeps the stream open on purpose
	// (the test below), so the end of the stream is the cancelled frame with
	// nothing left queued.
	last := statusOf(t, fr.next(t, 2*time.Second))
	for last["status"] != "cancelled" || get(last, "sms", "queued") != 0.0 {
		last = statusOf(t, fr.next(t, 2*time.Second))
	}
	if get(last, "sms", "skipped") != 2.0 || get(last, "sms", "queued") != 0.0 || len(last["warnings"].([]any)) != 0 {
		t.Errorf("cancelled frame = %v", last)
	}
	select {
	case <-fr.eof:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream stayed open after the campaign was cancelled")
	}
}

// Cancel is two steps (ADR-0012 D6). Between them, or after a crash there, the
// campaign is cancelled while its rows are still queued. A frame of that state
// must not end the stream: the client would keep "Queued N, Skipped 0" for good.
func TestEvents_CancelledWithQueuedRowsStaysOpenUntilTheyAreSkipped(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 2)
	if _, err := f.pool.Exec(context.Background(), `UPDATE campaigns SET status = 'cancelled' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	if first := statusOf(t, fr.next(t, 2*time.Second)); first["status"] != "cancelled" || get(first, "sms", "queued") == 0.0 {
		t.Fatalf("setup: first frame = %v", first)
	}
	select {
	case <-fr.eof:
		t.Fatal("the stream ended on a cancelled frame that still shows queued messages")
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE messages SET status = 'skipped', last_error = 'campaign cancelled' WHERE campaign_id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	last := statusOf(t, fr.next(t, 2*time.Second))
	if get(last, "sms", "queued") != 0.0 || get(last, "sms", "skipped") != 2.0 {
		t.Errorf("corrected frame = %v", last)
	}
	select {
	case <-fr.eof:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream stayed open after the rows were skipped")
	}
}

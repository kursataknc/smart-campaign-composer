package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/api"
	"smartcampaign/internal/campaign"
	"smartcampaign/internal/clock"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/testdb"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

const (
	sampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder."
	sampleRule  = `{"and":[{"field":"city","op":"eq","value":"Istanbul"},` +
		`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}},` +
		`{"not_exists":{"relation":"orders","within_days":30}}]}`
	goodContent = `{"sms_body":"Merhaba {{first_name}}, sepetin seni bekliyor! %30 indirim.","email_subject":"{{first_name}}, %30 indirim seni bekliyor","email_body":"Merhaba {{first_name}},\n\nSepetindekiler seni bekliyor."}`
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type fixture struct {
	pool  *pgxpool.Pool
	srv   *httptest.Server
	model *llm.FakeModel
	logs  *syncBuf
	svc   *campaign.Service
}

func toolStep(raw string, deltas ...string) llm.Step {
	return llm.Step{Resp: llm.Response{ToolInput: raw, Stop: llm.StopToolUse, Model: "fake-1"}, Deltas: deltas}
}

func newFixture(t *testing.T, steps ...llm.Step) *fixture {
	t.Helper()
	model := llm.NewFakeModel(steps...)
	f := newFixtureModel(t, model)
	f.model = model
	return f
}

func newFixtureModel(t *testing.T, m llm.Model) *fixture {
	t.Helper()
	pool := testdb.New(t)
	svc := campaign.NewService(campaign.Deps{
		Pool: pool, Clock: clock.NewFake(now), Model: "fake-1",
		LLM: llm.NewService(m, llm.NewPGRecorder(pool), llm.Config{Model: "fake-1"}),
	})
	logs := &syncBuf{}
	h := api.New(svc, pool.Ping, slog.New(slog.NewTextHandler(logs, nil)))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &fixture{pool: pool, srv: srv, logs: logs, svc: svc}
}

func (f *fixture) addUser(t *testing.T, id int64, first string, sms, email string, cartDays int) {
	t.Helper()
	ctx := context.Background()
	_, err := f.pool.Exec(ctx, `INSERT INTO users (id, first_name, last_name, email, phone, city, language, created_at)
		VALUES ($1,$2,'T',$3,$4,'Istanbul','tr',$5)`, id, first, fmt.Sprintf("u%d@example.test", id), fmt.Sprintf("+9055%08d", id), now.AddDate(-1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	for ch, st := range map[string]string{"sms": sms, "email": email} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO channel_consents VALUES ($1,$2::channel,$3::consent_status,$4)`, id, ch, st, now); err != nil {
			t.Fatal(err)
		}
	}
	if cartDays > 0 {
		if _, err := f.pool.Exec(ctx, `INSERT INTO cart_events (user_id, product_id, category, event_type, occurred_at) VALUES ($1,'p','fashion','added',$2)`,
			id, now.AddDate(0, 0, -cartDays)); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) seedSample(t *testing.T) {
	f.addUser(t, 1, "Ayşe", "granted", "revoked", 3)
	f.addUser(t, 2, "Mehmet", "granted", "granted", 5)
}

type resp struct {
	Status int
	Raw    string
	JSON   map[string]any
	Header http.Header
}

func (f *fixture) do(t *testing.T, method, path, ct, body string) resp {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	out := resp{Status: r.StatusCode, Raw: string(b), Header: r.Header}
	_ = json.Unmarshal(b, &out.JSON)
	return out
}

func (f *fixture) postJSON(t *testing.T, path, body string) resp {
	return f.do(t, "POST", path, "application/json", body)
}

func get(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func briefJSON(brief string) string {
	b, _ := json.Marshal(map[string]string{"brief": brief})
	return string(b)
}

func (f *fixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateCampaign_201(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	r := f.postJSON(t, "/campaigns", briefJSON(sampleBrief))
	if r.Status != 201 {
		t.Fatalf("status %d: %s", r.Status, r.Raw)
	}
	if get(r.JSON, "status") != "draft" || get(r.JSON, "id") == "" || get(r.JSON, "segment", "rule") == nil {
		t.Errorf("body = %s", r.Raw)
	}
	if get(r.JSON, "segment", "audience", "sms") != 2.0 || get(r.JSON, "segment", "audience", "email") != 1.0 || get(r.JSON, "segment", "audience", "total") != 2.0 {
		t.Errorf("audience = %v", get(r.JSON, "segment", "audience"))
	}
	if w, ok := get(r.JSON, "segment", "warnings").([]any); !ok || len(w) != 0 {
		t.Errorf("warnings must be an empty array, got %v", get(r.JSON, "segment", "warnings"))
	}
	g := f.do(t, "GET", "/campaigns/"+get(r.JSON, "id").(string), "", "")
	if g.Status != 200 || get(g.JSON, "brief") != sampleBrief {
		t.Errorf("GET = %d %s", g.Status, g.Raw)
	}
}

func TestCreateCampaign_EmptyAudienceWarning(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.addUser(t, 1, "Ayşe", "granted", "granted", 0) // Istanbul exists, nobody has a cart event
	r := f.postJSON(t, "/campaigns", briefJSON(sampleBrief))
	if w, _ := get(r.JSON, "segment", "warnings").([]any); r.Status != 201 || len(w) != 1 || w[0] != "empty_audience" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

func TestHostileRequests(t *testing.T) {
	f := newFixture(t)
	big := `{"brief":"` + strings.Repeat("a", 65<<10) + `"}`
	for name, tc := range map[string]struct {
		ct, body string
		status   int
		code     string
	}{
		"nul in brief":       {"application/json", briefJSON("a\x00b"), 400, "brief_invalid"},
		"too long":           {"application/json", briefJSON(strings.Repeat("ş", 2001)), 400, "brief_too_long"},
		"blank":              {"application/json", briefJSON("  "), 400, "brief_empty"},
		"oversized body":     {"application/json", big, 413, "body_too_large"},
		"unknown field":      {"application/json", `{"brief":"x","extra":1}`, 400, "invalid_request"},
		"trailing json":      {"application/json", `{"brief":"x"} {"brief":"y"}`, 400, "invalid_request"},
		"not json":           {"application/json", `brief=x`, 400, "invalid_request"},
		"wrong type":         {"application/json", `{"brief":5}`, 400, "invalid_request"},
		"wrong content-type": {"text/plain", `{"brief":"x"}`, 415, "unsupported_media_type"},
		"no content-type":    {"", `{"brief":"x"}`, 415, "unsupported_media_type"},
	} {
		r := f.do(t, "POST", "/campaigns", tc.ct, tc.body)
		if r.Status != tc.status || get(r.JSON, "error", "code") != tc.code || get(r.JSON, "error", "message") == "" {
			t.Errorf("%s: %d %.200s, want %d %s", name, r.Status, r.Raw, tc.status, tc.code)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM campaigns`); n != 0 {
		t.Errorf("hostile requests created %d campaigns", n)
	}
	if n := len(f.model.Requests()); n != 0 {
		t.Errorf("hostile requests made %d model calls", n)
	}
	a := f.do(t, "GET", "/campaigns/not-a-uuid", "", "")
	b := f.do(t, "GET", "/campaigns/00000000-0000-0000-0000-000000000000", "", "")
	if a.Status != 404 || b.Status != 404 || a.Raw != b.Raw || get(a.JSON, "error", "code") != "not_found" {
		t.Errorf("not found bodies differ: %q vs %q", a.Raw, b.Raw)
	}
}

func TestLLMErrorsDistinct(t *testing.T) {
	bad := toolStep(`{"nope":1}`)
	for name, tc := range map[string]struct {
		steps  []llm.Step
		status int
		code   string
	}{
		"invalid output": {[]llm.Step{bad, bad}, 502, "llm_invalid_output"},
		"truncated":      {[]llm.Step{{Resp: llm.Response{ToolInput: `{"and":[`, Stop: llm.StopMaxTokens}}}, 502, "llm_truncated"},
		"refused":        {[]llm.Step{{Resp: llm.Response{Stop: llm.StopRefusal}}}, 422, "llm_refused"},
		"provider":       {[]llm.Step{{Err: errors.New("upstream said CANARY-9c1")}}, 502, "llm_unavailable"},
		"config":         {[]llm.Step{{Err: fmt.Errorf("%w: bad key CANARY-9c1", llm.ErrConfig)}}, 503, "llm_misconfigured"},
	} {
		f := newFixture(t, tc.steps...)
		f.seedSample(t)
		r := f.postJSON(t, "/campaigns", briefJSON(sampleBrief))
		if r.Status != tc.status || get(r.JSON, "error", "code") != tc.code {
			t.Errorf("%s: %d %s, want %d %s", name, r.Status, r.Raw, tc.status, tc.code)
		}
		if id, _ := get(r.JSON, "error", "campaign_id").(string); id == "" {
			t.Errorf("%s: error lacks campaign_id: %s", name, r.Raw)
		}
		if strings.Contains(r.Raw, "CANARY") || strings.Contains(f.logs.String(), "CANARY") {
			t.Errorf("%s: model/provider text leaked into the response or the log", name)
		}
	}
}

func TestNoLeak(t *testing.T) {
	f := newFixture(t, toolStep(`{"CANARY-7f3a":1}`), toolStep(`{"CANARY-7f3a":2}`))
	f.seedSample(t)
	r := f.postJSON(t, "/campaigns", briefJSON(sampleBrief))
	for _, secret := range []string{"CANARY-7f3a", "unknown key"} {
		if strings.Contains(r.Raw, secret) || strings.Contains(f.logs.String(), secret) {
			t.Errorf("%q leaked (response: %s)", secret, r.Raw)
		}
	}
	if strings.Contains(f.logs.String(), "Son 30 günde") {
		t.Error("the brief was logged")
	}
	// The raw answer is kept for audit, just not shown.
	if n := f.count(t, `SELECT count(*) FROM llm_calls WHERE raw_response::text LIKE '%CANARY-7f3a%'`); n != 2 {
		t.Errorf("audit rows with the raw answer = %d, want 2", n)
	}
	// An internal failure answers with a fixed message.
	g := newFixture(t)
	id := "00000000-0000-0000-0000-000000000001"
	g.pool.Close()
	d := g.do(t, "GET", "/campaigns/"+id, "", "")
	if d.Status != 500 || get(d.JSON, "error", "code") != "internal" {
		t.Fatalf("closed pool: %d %s", d.Status, d.Raw)
	}
	for _, leak := range []string{"pool", "pgx", "SQL", "closed", "goroutine"} {
		if strings.Contains(d.Raw, leak) {
			t.Errorf("internal error response contains %q: %s", leak, d.Raw)
		}
	}
}

func TestEditAndApprove(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	ok := `{"sms_body":"Selam {{first_name}}!","email_subject":"Konu","email_body":"Gövde"}`
	e := f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", ok)
	if e.Status != 200 || get(e.JSON, "revision") != 1.0 || get(e.JSON, "source") != "human_edit" {
		t.Fatalf("edit: %d %s", e.Status, e.Raw)
	}
	for name, tc := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"over limit":  {`{"sms_body":"` + strings.Repeat("a", 161) + `","email_subject":"s","email_body":"b"}`, 422, "content_over_limit"},
		"unknown var": {`{"sms_body":"Hi {{last_name}}","email_subject":"s","email_body":"b"}`, 422, "content_invalid"},
		"missing":     {`{"sms_body":"Hi"}`, 422, "content_invalid"},
		"extra field": {`{"sms_body":"a","email_subject":"s","email_body":"b","x":1}`, 400, "invalid_request"},
	} {
		r := f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", tc.body)
		if r.Status != tc.status || get(r.JSON, "error", "code") != tc.code {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	a := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`)
	if a.Status != 200 || get(a.JSON, "status") != "approved" || get(a.JSON, "approval", "queued", "sms") != 2.0 || get(a.JSON, "approval", "queued", "email") != 1.0 {
		t.Fatalf("approve: %d %s", a.Status, a.Raw)
	}
	b := f.do(t, "POST", "/campaigns/"+id+"/approve", "", "") // no body at all
	if b.Status != 200 || b.Raw != a.Raw {
		t.Errorf("second approval: %d, body equal=%v", b.Status, b.Raw == a.Raw)
	}
	if n := f.count(t, `SELECT count(*) FROM messages`); n != 3 {
		t.Errorf("messages = %d, want 3", n)
	}
	if r := f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", ok); r.Status != 409 || get(r.JSON, "error", "code") != "invalid_state" {
		t.Errorf("edit after approval: %d %s", r.Status, r.Raw)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{"surprise":true}`); r.Status != 400 {
		t.Errorf("unknown approve field: %d", r.Status)
	}
}

func TestApprove_EmptyAudienceNeedsFlag(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", `{"sms_body":"Selam","email_subject":"s","email_body":"b"}`)
	if _, err := f.pool.Exec(context.Background(), `UPDATE channel_consents SET status='revoked'`); err != nil {
		t.Fatal(err)
	}
	r := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`)
	if r.Status != 409 || get(r.JSON, "error", "code") != "empty_audience" {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	r = f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1,"allow_empty_audience":true}`)
	if r.Status != 200 || get(r.JSON, "status") != "approved" {
		t.Errorf("with flag: %d %s", r.Status, r.Raw)
	}
}

func TestApprove_NotReady(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{}`); r.Status != 409 || get(r.JSON, "error", "code") != "content_missing" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

func TestHealthz(t *testing.T) {
	f := newFixture(t)
	if r := f.do(t, "GET", "/healthz", "", ""); r.Status != 200 {
		t.Errorf("healthy: %d", r.Status)
	}
	h := api.New(f.svc, func(context.Context) error { return errors.New("secret dsn postgres://u:p@h/db") }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 503 || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "postgres://") {
		t.Errorf("unhealthy: %d %s", rec.Code, rec.Body.String())
	}
}

func TestApprove_RevisionPinning(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.seedSample(t)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	put := func(sms string) {
		f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", `{"sms_body":"`+sms+`","email_subject":"s","email_body":"b"}`)
	}
	put("bir") // revision 1
	put("iki") // revision 2
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{}`); r.Status != 400 || get(r.JSON, "error", "code") != "revision_required" {
		t.Errorf("no revision: %d %s", r.Status, r.Raw)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`); r.Status != 409 || get(r.JSON, "error", "code") != "content_changed" {
		t.Errorf("stale revision: %d %s", r.Status, r.Raw)
	}
	if n := f.count(t, `SELECT count(*) FROM messages`); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":2}`); r.Status != 200 || get(r.JSON, "status") != "approved" {
		t.Errorf("current revision: %d %s", r.Status, r.Raw)
	}
}

// The browser counter needs the length of the longest first name, never the name.
func TestContent_CarriesNameBudgetNotNames(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule), toolStep(goodContent))
	f.seedSample(t)
	long := "Zq" + strings.Repeat("w", 23) // 25 runes
	f.addUser(t, 3, long, "granted", "granted", 2)
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)

	check := func(step string, r resp, path ...string) {
		t.Helper()
		if got := get(r.JSON, path...); r.Status != 200 || got != 25.0 {
			t.Errorf("%s: %d, budget = %v, want 25: %s", step, r.Status, got, r.Raw)
		}
		if strings.Contains(r.Raw, long) {
			t.Errorf("%s: the response contains a first name", step)
		}
	}
	_, evs := f.stream(t, id)
	last := evs[len(evs)-1]
	raw, _ := json.Marshal(last.Data)
	if last.Name != "final" || get(last.Data, "content", "max_first_name_runes") != 25.0 || strings.Contains(string(raw), long) {
		t.Errorf("final event = %s %s", last.Name, raw)
	}
	check("edit", f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", `{"sms_body":"Selam {{first_name}}!","email_subject":"Konu","email_body":"Gövde"}`), "max_first_name_runes")
	check("get", f.do(t, "GET", "/campaigns/"+id, "", ""), "content", "max_first_name_runes")
	check("approve", f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":2}`), "content", "max_first_name_runes")
}

func TestContent_EmptyAudienceNameBudgetIsZero(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	f.addUser(t, 1, "Ayşe", "granted", "granted", 0) // nobody has a cart event
	id := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	r := f.do(t, "PUT", "/campaigns/"+id+"/content", "application/json", `{"sms_body":"Hi","email_subject":"s","email_body":"b"}`)
	if got, ok := r.JSON["max_first_name_runes"]; r.Status != 200 || !ok || got != 0.0 {
		t.Errorf("%d, budget = %v (present %v): %s", r.Status, got, ok, r.Raw)
	}
}

// The one place model text reaches a client (ADR-0009, exception to ADR-0006):
// the explanation of why a brief cannot be expressed. It is never logged.
func TestBriefUnsupported(t *testing.T) {
	f := newFixture(t, toolStep(`{"unsupported":{"reason":"CANARY-r41 age <b>is not</b> stored."}}`))
	f.seedSample(t)
	r := f.postJSON(t, "/campaigns", briefJSON(sampleBrief))
	if r.Status != 422 || get(r.JSON, "error", "code") != "brief_unsupported" {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if got := get(r.JSON, "error", "reason"); got != "CANARY-r41 age <b>is not</b> stored." {
		t.Errorf("reason = %q", got)
	}
	if got := get(r.JSON, "error", "message"); got != "This audience cannot be expressed with the available data." {
		t.Errorf("message = %q", got)
	}
	id, _ := get(r.JSON, "error", "campaign_id").(string)
	if id == "" {
		t.Fatal("no campaign_id")
	}
	if strings.Contains(f.logs.String(), "CANARY") || !strings.Contains(f.logs.String(), "brief_unsupported") {
		t.Errorf("log must name the code and not the reason: %s", f.logs.String())
	}
	if n := f.count(t, `SELECT count(*) FROM campaigns WHERE id=$1::uuid AND segment_rule IS NULL`, id); n != 1 {
		t.Errorf("the draft must keep no rule, got %d", n)
	}
	// No other error carries a reason.
	g := newFixture(t, llm.Step{Resp: llm.Response{Stop: llm.StopRefusal}})
	g.seedSample(t)
	if other := g.postJSON(t, "/campaigns", briefJSON(sampleBrief)); strings.Contains(other.Raw, "reason") {
		t.Errorf("reason on another error: %s", other.Raw)
	}
}

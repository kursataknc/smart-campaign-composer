package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/llm"
)

type sseEvent struct {
	Name string
	Data map[string]any
}

func readSSE(t *testing.T, body *bufio.Reader, stopAfter int) []sseEvent {
	t.Helper()
	var evs []sseEvent
	var cur sseEvent
	for {
		line, err := body.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			cur.Name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.Data)
		case line == "" && cur.Name != "":
			evs = append(evs, cur)
			cur = sseEvent{}
			if stopAfter > 0 && len(evs) >= stopAfter {
				return evs
			}
		}
		if err != nil {
			return evs
		}
	}
}

func (f *fixture) stream(t *testing.T, id string) (*http.Response, []sseEvent) {
	t.Helper()
	r, err := http.Post(f.srv.URL+"/campaigns/"+id+"/content/stream", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	return r, readSSE(t, bufio.NewReader(r.Body), 0)
}

func (f *fixture) newDraft(t *testing.T) string {
	t.Helper()
	f.seedSample(t)
	return get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
}

func TestSSE_PreviewsThenOneFinal(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule), toolStep(goodContent, `{"sms_body":"Merhaba {{first`, `_name}}, sepetin","email_subject":"Kon`, `u","email_body":"x"}`))
	id := f.newDraft(t)
	r, evs := f.stream(t, id)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") || r.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("headers: %d %v", r.StatusCode, r.Header)
	}
	if len(evs) < 2 || evs[0].Name != "preview" {
		t.Fatalf("events = %+v", evs)
	}
	finals := 0
	for i, ev := range evs {
		if ev.Name == "final" {
			finals++
			if i != len(evs)-1 {
				t.Errorf("final is not last")
			}
		}
	}
	last := evs[len(evs)-1]
	if finals != 1 || last.Name != "final" || get(last.Data, "content", "revision") != 1.0 || get(last.Data, "repaired") != false {
		t.Fatalf("events = %+v", evs)
	}
	if _, ok := evs[0].Data["sms_body"]; !ok {
		t.Errorf("preview lacks sms_body: %v", evs[0].Data)
	}
	if n := f.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id); n != 2 {
		t.Errorf("stored rows = %d, want 2", n)
	}
}

func TestSSE_RetryThenFinal(t *testing.T) {
	over := `{"sms_body":"` + strings.Repeat("a", 170) + `","email_subject":"s","email_body":"b"}`
	f := newFixture(t, toolStep(sampleRule), toolStep(over, over[:40], over[40:]), toolStep(goodContent, goodContent[:30], goodContent[30:]))
	_, evs := f.stream(t, f.newDraft(t))
	names := []string{}
	for _, e := range evs {
		names = append(names, e.Name)
	}
	retry := -1
	for i, n := range names {
		if n == "retry" {
			retry = i
		}
	}
	last := evs[len(evs)-1]
	if retry < 0 || last.Name != "final" || get(last.Data, "repaired") != true {
		t.Errorf("events = %v, last = %v", names, last.Data)
	}
}

func TestSSE_ErrorEvent(t *testing.T) {
	bad := toolStep(`{"CANARY-5e2":1}`, `{"CANARY-5e2":1}`)
	f := newFixture(t, toolStep(sampleRule), bad, bad)
	r, evs := f.stream(t, f.newDraft(t))
	last := evs[len(evs)-1]
	if r.StatusCode != 200 || last.Name != "error" || get(last.Data, "code") != "llm_invalid_output" || get(last.Data, "message") == "" {
		t.Fatalf("events = %+v", evs)
	}
	for _, e := range evs {
		if e.Name == "final" {
			t.Error("an error stream must not contain final")
		}
	}
	raw, _ := json.Marshal(evs)
	if strings.Contains(string(raw), "CANARY") || strings.Contains(f.logs.String(), "CANARY") {
		t.Error("model text leaked into the stream or the log")
	}
	if n := f.count(t, `SELECT count(*) FROM campaign_contents`); n != 0 {
		t.Errorf("content rows = %d, want 0", n)
	}
}

func TestSSE_PreStreamErrorsAreJSON(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule))
	id := f.newDraft(t)
	for name, path := range map[string]string{"unknown": "/campaigns/00000000-0000-0000-0000-000000000000/content/stream", "malformed": "/campaigns/zzz/content/stream"} {
		r := f.postJSON(t, path, "")
		if r.Status != 404 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %v", name, r.Status, r.Header.Get("Content-Type"))
		}
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE campaigns SET status='approved' WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if r := f.postJSON(t, "/campaigns/"+id+"/content/stream", ""); r.Status != 409 || get(r.JSON, "error", "code") != "invalid_state" {
		t.Errorf("approved: %d %s", r.Status, r.Raw)
	}
}

// blockingModel answers the segment call, then streams one chunk of content
// and waits for its context to be cancelled.
type blockingModel struct {
	started, cancelled chan struct{}
}

func (m *blockingModel) Call(ctx context.Context, req llm.Request, onDelta func(string)) (llm.Response, error) {
	if req.Kind == llm.KindSegment {
		return llm.Response{ToolInput: sampleRule, Stop: llm.StopToolUse, Model: "fake-1"}, nil
	}
	onDelta(`{"sms_body":"Merha`)
	close(m.started)
	select {
	case <-ctx.Done():
		close(m.cancelled)
		return llm.Response{}, ctx.Err()
	case <-time.After(5 * time.Second): // bounded, so a regression fails instead of hanging the suite
		return llm.Response{}, errors.New("test model: never cancelled")
	}
}

func TestSSE_ClientDisconnect(t *testing.T) {
	m := &blockingModel{started: make(chan struct{}), cancelled: make(chan struct{})}
	f := newFixtureModel(t, m)
	id := f.newDraft(t)

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", f.srv.URL+"/campaigns/"+id+"/content/stream", nil)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	evs := readSSE(t, bufio.NewReader(r.Body), 1)
	if len(evs) != 1 || evs[0].Name != "preview" {
		t.Fatalf("first event = %+v", evs)
	}
	cancel()
	r.Body.Close()
	select {
	case <-m.cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the model call was not cancelled after the client left")
	}
	deadline := time.Now().Add(3 * time.Second)
	for f.count(t, `SELECT count(*) FROM llm_calls WHERE kind='content'`) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // a (wrong) repair call would have started by now
	if n := f.count(t, `SELECT count(*) FROM llm_calls WHERE kind='content'`); n != 1 {
		t.Errorf("content model calls = %d, want exactly 1 (the interrupted one, still audited)", n)
	}
	if n := f.count(t, `SELECT count(*) FROM llm_calls WHERE repaired`); n != 0 {
		t.Errorf("repair calls = %d, want 0", n)
	}
	if n := f.count(t, `SELECT count(*) FROM campaign_contents`); n != 0 {
		t.Errorf("content rows = %d, want 0", n)
	}
}

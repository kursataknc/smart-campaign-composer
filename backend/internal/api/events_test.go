package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/api"
)

// eventsServer serves the API with a fast poll and reports when a handler
// call returns, so a leak shows up as a missing signal, not a goroutine count.
type eventsServer struct {
	*httptest.Server
	returned chan struct{}
	shutdown chan struct{}
	once     sync.Once
}

func (es *eventsServer) stop() { es.once.Do(func() { close(es.shutdown) }) }

func (f *fixture) eventsServer(t *testing.T, poll, heartbeat time.Duration) *eventsServer {
	t.Helper()
	es := &eventsServer{returned: make(chan struct{}, 16), shutdown: make(chan struct{})}
	h := api.New(f.svc, f.pool.Ping, slog.New(slog.NewTextHandler(io.Discard, nil)),
		api.WithShutdown(es.shutdown), api.WithEventsTiming(poll, heartbeat))
	es.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { es.returned <- struct{}{} }()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(es.Close)
	t.Cleanup(es.stop) // runs first: a leaked stream must fail the test, not hang Close
	return es
}

// approvedWithMessages inserts an approved campaign with n sms messages.
func (f *fixture) approvedWithMessages(t *testing.T, n int) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := f.pool.QueryRow(ctx, `INSERT INTO campaigns (brief, status) VALUES ('b', 'approved') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		f.addUser(t, int64(1000+i), "U", "granted", "granted", 0)
		if _, err := f.pool.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_body, idempotency_key) VALUES ($1::uuid, $2, 'sms', 'b', $3)`,
			id, 1000+i, id+"-"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

type frames struct {
	ch  chan string // each "event: ...\ndata: ..." block or ": comment"
	eof chan struct{}
}

func openEvents(t *testing.T, ctx context.Context, url string) (*http.Response, *frames) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	fr := &frames{ch: make(chan string, 64), eof: make(chan struct{})}
	go func() {
		defer close(fr.eof)
		sc := bufio.NewScanner(resp.Body)
		var block []string
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if len(block) > 0 {
					fr.ch <- strings.Join(block, "\n")
					block = nil
				}
				continue
			}
			block = append(block, line)
			if strings.HasPrefix(line, ":") {
				fr.ch <- line
				block = nil
			}
		}
	}()
	return resp, fr
}

func (fr *frames) next(t *testing.T, within time.Duration) string {
	t.Helper()
	select {
	case s := <-fr.ch:
		return s
	case <-time.After(within):
		t.Fatalf("no frame within %v", within)
		return ""
	}
}

func statusOf(t *testing.T, frame string) map[string]any {
	t.Helper()
	i := strings.Index(frame, "data: ")
	if !strings.HasPrefix(frame, "event: status") || i < 0 {
		t.Fatalf("not a status frame: %q", frame)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(frame[i+6:]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEvents_EmitsOnChangeOnly(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 2)
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	resp, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	first := statusOf(t, fr.next(t, 2*time.Second))
	if first["status"] != "approved" || first["total"].(float64) != 2 || first["sms"].(map[string]any)["queued"].(float64) != 2 {
		t.Fatalf("first frame = %v", first)
	}
	select {
	case s := <-fr.ch:
		t.Fatalf("a frame arrived although nothing changed: %q", s)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE messages SET status='sent' WHERE campaign_id=$1::uuid AND user_id = 1001`, id); err != nil {
		t.Fatal(err)
	}
	second := statusOf(t, fr.next(t, 2*time.Second))
	if sms := second["sms"].(map[string]any); sms["sent"].(float64) != 1 || sms["queued"].(float64) != 1 {
		t.Errorf("second frame = %v", second)
	}
}

func TestEvents_ClosesAfterCompleted(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 1)
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	statusOf(t, fr.next(t, 2*time.Second))
	if _, err := f.pool.Exec(context.Background(), `UPDATE messages SET status='sent'; UPDATE campaigns SET status='completed'`); err != nil {
		t.Fatal(err)
	}
	last := statusOf(t, fr.next(t, 2*time.Second))
	if last["status"] != "completed" {
		t.Fatalf("last frame = %v", last)
	}
	select {
	case <-fr.eof:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream stayed open after the campaign completed")
	}
}

func TestEvents_AlreadyCompletedSendsOneFrameAndCloses(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 1)
	if _, err := f.pool.Exec(context.Background(), `UPDATE campaigns SET status='completed'`); err != nil {
		t.Fatal(err)
	}
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	if got := statusOf(t, fr.next(t, 2*time.Second)); got["status"] != "completed" {
		t.Fatalf("frame = %v", got)
	}
	select {
	case <-fr.eof:
	case <-time.After(2 * time.Second):
		t.Fatal("stream not closed")
	}
}

func TestEvents_UnknownCampaign404(t *testing.T) {
	f := newFixture(t)
	es := f.eventsServer(t, 20*time.Millisecond, time.Hour)
	for _, id := range []string{"nope", "00000000-0000-4000-8000-000000000000"} {
		r, err := http.Get(es.URL + "/campaigns/" + id + "/events")
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Error struct{ Code string } }
		_ = json.NewDecoder(r.Body).Decode(&body)
		r.Body.Close()
		if r.StatusCode != 404 || body.Error.Code != "not_found" {
			t.Errorf("%s: status %d code %q", id, r.StatusCode, body.Error.Code)
		}
		<-es.returned
	}
}

func TestEvents_ClientDisconnectEndsHandler(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 1)
	es := f.eventsServer(t, time.Hour, time.Hour) // nothing but the signal under test can end it
	ctx, cancel := context.WithCancel(context.Background())
	_, fr := openEvents(t, ctx, es.URL+"/campaigns/"+id+"/events")
	statusOf(t, fr.next(t, 2*time.Second))
	cancel()
	select {
	case <-es.returned:
	case <-time.After(2 * time.Second):
		t.Fatal("the handler is still running after the client left (goroutine leak)")
	}
}

func TestEvents_ShutdownChannelEndsHandler(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 1)
	es := f.eventsServer(t, time.Hour, time.Hour) // nothing but the signal under test can end it
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	statusOf(t, fr.next(t, 2*time.Second))
	es.stop()
	select {
	case <-es.returned:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived the server shutdown signal")
	}
}

func TestEvents_HeartbeatKeepsAnIdleStreamAlive(t *testing.T) {
	f := newFixture(t)
	id := f.approvedWithMessages(t, 1)
	es := f.eventsServer(t, 10*time.Millisecond, 40*time.Millisecond)
	_, fr := openEvents(t, context.Background(), es.URL+"/campaigns/"+id+"/events")
	statusOf(t, fr.next(t, 2*time.Second))
	if hb := fr.next(t, 2*time.Second); !strings.HasPrefix(hb, ":") {
		t.Errorf("idle frame = %q, want a comment heartbeat", hb)
	}
}

func TestMetricsRouteIsServedOnlyWhenConfigured(t *testing.T) {
	f := newFixture(t)
	with := httptest.NewServer(api.New(f.svc, f.pool.Ping, slog.New(slog.NewTextHandler(io.Discard, nil)),
		api.WithMetrics(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("composer_x 1\n")) }))))
	defer with.Close()
	r, err := http.Get(with.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Errorf("configured: status %d", r.StatusCode)
	}
	r, err = http.Get(f.srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Errorf("not configured: status %d, want 404", r.StatusCode)
	}
}

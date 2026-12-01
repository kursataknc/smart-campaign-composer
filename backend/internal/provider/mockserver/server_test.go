package mockserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type sleeper struct {
	mu    sync.Mutex
	calls []time.Duration
}

func (s *sleeper) Sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.calls = append(s.calls, d)
	s.mu.Unlock()
	return nil
}

func (s *sleeper) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func newServer(t *testing.T, opts Options) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(New(opts).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, ts *httptest.Server, path, key, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func getStats(t *testing.T, ts *httptest.Server) (accepted map[string]int, replays int, faults map[string]int) {
	t.Helper()
	resp, err := http.Get(ts.URL + "/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s struct {
		Accepted map[string]int `json:"accepted"`
		Replays  int            `json:"replays"`
		Faults   map[string]int `json:"faults"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s.Accepted, s.Replays, s.Faults
}

func idFrom(t *testing.T, body string) string {
	t.Helper()
	var v struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil || v.MessageID == "" {
		t.Fatalf("no message_id in %q (%v)", body, err)
	}
	return v.MessageID
}

const smsBody = `{"to":"+905551112233","body":"Merhaba İstanbul şğı"}`
const emailBody = `{"to":"a@example.test","subject":"Hello","body":"Body"}`

func TestServer_acceptsSMSAndEmail(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	for _, tc := range []struct{ path, body string }{{"/v1/sms", smsBody}, {"/v1/email", emailBody}} {
		resp, body := post(t, ts, tc.path, "k-"+tc.path, tc.body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: status %d body %s", tc.path, resp.StatusCode, body)
		}
		if id := idFrom(t, body); !strings.HasPrefix(id, "msg_") {
			t.Fatalf("id %q", id)
		}
	}
}

func TestServer_healthz(t *testing.T) {
	ts := newServer(t, Options{})
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	resp.Body.Close()
}

func TestServer_requiresIdempotencyKey(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	resp, _ := post(t, ts, "/v1/sms", "", smsBody)
	if resp.StatusCode != 400 {
		t.Fatalf("absent key: status %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/sms", strings.NewReader(smsBody))
	req.Header.Set("Idempotency-Key", "")
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != 400 {
		t.Fatalf("empty key: status %d", r2.StatusCode)
	}
	if acc, _, _ := getStats(t, ts); acc["sms"] != 0 {
		t.Fatalf("unkeyed send was accepted: %v", acc)
	}
}

func TestServer_rejectsBadPayloads(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	bad := []struct{ name, path, body string }{
		{"malformed json", "/v1/sms", `{"to":`},
		{"unknown field", "/v1/sms", `{"to":"+90555","body":"x","extra":1}`},
		{"sms with subject", "/v1/sms", `{"to":"+90555","subject":"s","body":"x"}`},
		{"empty body", "/v1/sms", `{"to":"+90555","body":""}`},
		{"empty to", "/v1/email", `{"to":"","subject":"s","body":"x"}`},
		{"trailing garbage", "/v1/sms", `{"to":"+90555","body":"x"} {}`},
	}
	for i, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := post(t, ts, tc.path, fmt.Sprintf("bad-%d", i), tc.body)
			if resp.StatusCode != 400 {
				t.Fatalf("status %d body %s", resp.StatusCode, body)
			}
		})
	}
	if acc, _, _ := getStats(t, ts); acc["sms"]+acc["email"] != 0 {
		t.Fatalf("bad payload accepted: %v", acc)
	}
}

func TestServer_sameKeyReplays(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	r1, b1 := post(t, ts, "/v1/sms", "k1", smsBody)
	r2, b2 := post(t, ts, "/v1/sms", "k1", smsBody)
	if r1.StatusCode != 200 || r2.StatusCode != 200 {
		t.Fatalf("statuses %d %d", r1.StatusCode, r2.StatusCode)
	}
	if b1 != b2 {
		t.Fatalf("replay body differs: %q vs %q", b1, b2)
	}
	if r1.Header.Get("Idempotent-Replay") != "" || r2.Header.Get("Idempotent-Replay") != "true" {
		t.Fatalf("replay headers: %q %q", r1.Header.Get("Idempotent-Replay"), r2.Header.Get("Idempotent-Replay"))
	}
	acc, replays, _ := getStats(t, ts)
	if acc["sms"] != 1 || replays != 1 {
		t.Fatalf("accepted=%v replays=%d", acc, replays)
	}
}

func TestServer_sameKeyDifferentPayloadIs422(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	post(t, ts, "/v1/sms", "k1", smsBody)
	resp, _ := post(t, ts, "/v1/sms", "k1", `{"to":"+905559998877","body":"different"}`)
	if resp.StatusCode != 422 {
		t.Fatalf("status %d, want 422", resp.StatusCode)
	}
	// same key on another channel is also a different message
	resp, _ = post(t, ts, "/v1/email", "k1", emailBody)
	if resp.StatusCode != 422 {
		t.Fatalf("cross-channel status %d, want 422", resp.StatusCode)
	}
	if acc, _, _ := getStats(t, ts); acc["sms"] != 1 || acc["email"] != 0 {
		t.Fatalf("accepted %v", acc)
	}
}

func TestServer_rateLimitFaultHasRetryAfter(t *testing.T) {
	ts := newServer(t, Options{Rates: Rates{RateLimit: 1}, RetryAfter: 2 * time.Second, Sleep: (&sleeper{}).Sleep})
	resp, _ := post(t, ts, "/v1/sms", "k1", smsBody)
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "2" {
		t.Fatalf("status %d Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	acc, _, faults := getStats(t, ts)
	if acc["sms"] != 0 || faults["rate_limit"] != 1 {
		t.Fatalf("accepted=%v faults=%v", acc, faults)
	}
}

func TestServer_serverErrorFaultNotRecorded(t *testing.T) {
	ts := newServer(t, Options{Rates: Rates{ServerError: 1}, Sleep: (&sleeper{}).Sleep})
	resp, _ := post(t, ts, "/v1/email", "k1", emailBody)
	if resp.StatusCode < 500 || resp.StatusCode > 503 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	acc, _, faults := getStats(t, ts)
	if acc["email"] != 0 || faults["server_error"] != 1 {
		t.Fatalf("accepted=%v faults=%v", acc, faults)
	}
}

func TestServer_delayFaultRecordsThenReplays(t *testing.T) {
	sl := &sleeper{}
	ts := newServer(t, Options{Rates: Rates{Delay: 1}, Delay: 3 * time.Second, Sleep: sl.Sleep})
	r1, b1 := post(t, ts, "/v1/sms", "k1", smsBody)
	if r1.StatusCode != 200 {
		t.Fatalf("status %d", r1.StatusCode)
	}
	if len(sl.calls) != 1 || sl.calls[0] != 3*time.Second {
		t.Fatalf("sleep calls %v", sl.calls)
	}
	if acc, _, faults := getStats(t, ts); acc["sms"] != 1 || faults["delay"] != 1 {
		t.Fatalf("accepted=%v faults=%v", acc, faults)
	}
	r2, b2 := post(t, ts, "/v1/sms", "k1", smsBody)
	if r2.Header.Get("Idempotent-Replay") != "true" || b2 != b1 {
		t.Fatalf("second call not a replay of the first: %q vs %q", b2, b1)
	}
	if sl.count() != 1 {
		t.Fatalf("replay slept again: %v", sl.calls)
	}
}

func TestServer_replayBypassesFaults(t *testing.T) {
	sl := &sleeper{}
	ts := newServer(t, Options{Rates: Rates{Delay: 1}, Delay: time.Second, Sleep: sl.Sleep})
	for i := 0; i < 4; i++ {
		post(t, ts, "/v1/sms", "k1", smsBody)
	}
	if sl.count() != 1 {
		t.Fatalf("Sleep called %d times for 4 requests with one key, want 1", sl.count())
	}
}

func TestServer_failedAttemptDoesNotPinPayload(t *testing.T) {
	rates := Rates{ServerError: 0.5}
	var key string
	for i := 0; i < 1000; i++ {
		k := fmt.Sprintf("probe-%d", i)
		if Decide(1, rates, k, 1).Kind == FaultServerError && Decide(1, rates, k, 2).Kind == FaultNone {
			key = k
			break
		}
	}
	if key == "" {
		t.Fatal("no probe key found")
	}
	ts := newServer(t, Options{Seed: 1, Rates: rates, Sleep: (&sleeper{}).Sleep})
	r1, _ := post(t, ts, "/v1/sms", key, smsBody)
	if r1.StatusCode < 500 {
		t.Fatalf("first attempt status %d, want 5xx", r1.StatusCode)
	}
	r2, body := post(t, ts, "/v1/sms", key, `{"to":"+905559998877","body":"corrected text"}`)
	if r2.StatusCode != 200 {
		t.Fatalf("retry with a corrected payload: status %d body %s", r2.StatusCode, body)
	}
}

func TestServer_deterministicFaultSequence(t *testing.T) {
	run := func(seed int64) []int {
		ts := newServer(t, Options{Seed: seed, Rates: Rates{RateLimit: 0.3, ServerError: 0.3}, Sleep: (&sleeper{}).Sleep})
		out := make([]int, 200)
		for i := range out {
			resp, _ := post(t, ts, "/v1/sms", fmt.Sprintf("k%d", i), smsBody)
			out[i] = resp.StatusCode
		}
		return out
	}
	a, b, c := run(7), run(7), run(8)
	same := func(x, y []int) bool {
		for i := range x {
			if x[i] != y[i] {
				return false
			}
		}
		return true
	}
	if !same(a, b) {
		t.Fatal("same seed produced different sequences")
	}
	if same(a, c) {
		t.Fatal("different seeds produced identical sequences over 200 requests")
	}
}

func TestServer_delayedRequestsDoNotSerialize(t *testing.T) {
	const n = 5
	var inside int32
	allIn := make(chan struct{})
	var timedOut atomic.Bool
	barrier := func(ctx context.Context, d time.Duration) error {
		if atomic.AddInt32(&inside, 1) == n {
			close(allIn)
		}
		select {
		case <-allIn:
			return nil
		case <-time.After(5 * time.Second):
			timedOut.Store(true)
			return errors.New("barrier timeout: Sleep callers are being serialized")
		}
	}
	ts := newServer(t, Options{Rates: Rates{Delay: 1}, Delay: time.Second, Sleep: barrier})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, body := post(t, ts, "/v1/sms", fmt.Sprintf("k%d", i), smsBody)
			if resp.StatusCode != 200 || !strings.Contains(body, "message_id") {
				t.Errorf("request %d: status %d body %q", i, resp.StatusCode, body)
			}
		}(i)
	}
	wg.Wait()
	if timedOut.Load() {
		t.Fatal("delayed requests were serialized: Sleep must not run under the mutex")
	}
}

func TestServer_concurrentSameKeyAcceptsOnce(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, body := post(t, ts, "/v1/sms", "same", smsBody)
			if resp.StatusCode != 200 {
				t.Errorf("status %d body %s", resp.StatusCode, body)
			}
		}()
	}
	wg.Wait()
	acc, replays, _ := getStats(t, ts)
	if acc["sms"] != 1 || replays != 49 {
		t.Fatalf("accepted=%v replays=%d, want 1 and 49", acc, replays)
	}
}

func TestServer_stats(t *testing.T) {
	ts := newServer(t, Options{Sleep: (&sleeper{}).Sleep})
	post(t, ts, "/v1/sms", "a", smsBody)
	post(t, ts, "/v1/sms", "b", smsBody)
	post(t, ts, "/v1/email", "c", emailBody)
	post(t, ts, "/v1/email", "c", emailBody)
	acc, replays, faults := getStats(t, ts)
	if acc["sms"] != 2 || acc["email"] != 1 || replays != 1 {
		t.Fatalf("accepted=%v replays=%d", acc, replays)
	}
	for _, k := range []string{"rate_limit", "server_error", "delay"} {
		if v, ok := faults[k]; !ok || v != 0 {
			t.Fatalf("faults[%s] = %v, present=%v", k, v, ok)
		}
	}
}

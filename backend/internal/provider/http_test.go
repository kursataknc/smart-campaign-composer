package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func stub(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

// slowHandler blocks until the client goes away or two seconds pass.
func slowHandler(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body) // the server only notices a closed connection once the body is read
	select {
	case <-r.Context().Done():
	case <-time.After(2 * time.Second):
	}
}

func smsFor(key string) Message {
	return Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: key}
}

func TestHTTPSender_sendsKeyAndJSON(t *testing.T) {
	var gotPath, gotKey, gotCT string
	var got map[string]string
	ts := stub(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey, gotCT = r.URL.Path, r.Header.Get("Idempotency-Key"), r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Idempotent-Replay", "true")
		_, _ = w.Write([]byte(`{"message_id":"msg_1"}`))
	})
	s := NewHTTPSender(ts.URL, time.Second)

	res, err := s.Send(context.Background(), Message{Channel: ChannelEmail, To: "a@example.test", Subject: "Merhaba", Body: "Merhaba İstanbul şğı", IdempotencyKey: "key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ProviderMessageID != "msg_1" || !res.Replayed {
		t.Fatalf("result %+v", res)
	}
	if gotPath != "/v1/email" || gotKey != "key-1" || gotCT != "application/json" {
		t.Fatalf("path=%q key=%q ct=%q", gotPath, gotKey, gotCT)
	}
	if got["to"] != "a@example.test" || got["subject"] != "Merhaba" || got["body"] != "Merhaba İstanbul şğı" {
		t.Fatalf("body %v", got)
	}

	got = nil // json.Decode would merge into the previous map
	if _, err := s.Send(context.Background(), smsFor("key-2")); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/sms" {
		t.Fatalf("sms path %q", gotPath)
	}
	if _, has := got["subject"]; has {
		t.Fatalf("sms body must not carry a subject: %v", got)
	}
}

func TestHTTPSender_missingKeyNeverHitsNetwork(t *testing.T) {
	var hits int32
	ts := stub(t, func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1) })
	_, err := NewHTTPSender(ts.URL, time.Second).Send(context.Background(), smsFor(""))
	if !errors.Is(err, ErrMissingIdempotencyKey) {
		t.Fatalf("got %v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("request reached the network: %d", hits)
	}
}

func TestHTTPSender_classifiesStatuses(t *testing.T) {
	tests := []struct {
		status int
		want   Kind
	}{
		{500, KindTransient}, {502, KindTransient}, {503, KindTransient},
		{429, KindRateLimited},
		{400, KindPermanent}, {404, KindPermanent}, {422, KindPermanent},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			ts := stub(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":"boom detail"}`))
			})
			_, err := NewHTTPSender(ts.URL, time.Second).Send(context.Background(), smsFor("k"))
			pe, ok := AsError(err)
			if !ok || pe.Kind != tt.want || pe.Status != tt.status {
				t.Fatalf("err = %v (%+v)", err, pe)
			}
			if got := err.Error(); !strings.Contains(got, "boom detail") {
				t.Fatalf("error text lacks server message: %q", got)
			}
		})
	}
}

func TestHTTPSender_retryAfterParsing(t *testing.T) {
	tests := []struct {
		name   string
		header string // "-" means header absent
		want   time.Duration
	}{
		{"seconds", "3", 3 * time.Second},
		{"absent", "-", 0},
		{"empty", "", 0},
		{"negative", "-5", 0},
		{"zero", "0", 0},
		{"non numeric", "abc", 0},
		{"above int64", "9223372036854775808", 0},
		{"exactly cap", "300", MaxRetryAfter},
		{"just above cap", "301", MaxRetryAfter},
		{"huge", "99999999999", MaxRetryAfter},
		{"max int64", "9223372036854775807", MaxRetryAfter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := stub(t, func(w http.ResponseWriter, r *http.Request) {
				if tt.header != "-" {
					w.Header()["Retry-After"] = []string{tt.header}
				}
				w.WriteHeader(429)
			})
			_, err := NewHTTPSender(ts.URL, time.Second).Send(context.Background(), smsFor("k"))
			pe, ok := AsError(err)
			if !ok || pe.Kind != KindRateLimited {
				t.Fatalf("err = %v", err)
			}
			if pe.RetryAfter != tt.want {
				t.Fatalf("RetryAfter = %v, want %v", pe.RetryAfter, tt.want)
			}
			if pe.RetryAfter < 0 {
				t.Fatalf("negative RetryAfter %v", pe.RetryAfter)
			}
		})
	}
}

func TestHTTPSender_clientTimeoutIsTransient(t *testing.T) {
	ts := stub(t, slowHandler)
	_, err := NewHTTPSender(ts.URL, 50*time.Millisecond).Send(context.Background(), smsFor("k"))
	pe, ok := AsError(err)
	if !ok || pe.Kind != KindTransient || pe.Status != 0 {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPSender_callerDeadlineBeforeClientTimeoutIsContextError(t *testing.T) {
	ts := stub(t, slowHandler)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := NewHTTPSender(ts.URL, 500*time.Millisecond).Send(ctx, smsFor("k"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
	if _, ok := AsError(err); ok {
		t.Fatalf("caller deadline must not be classified as a provider error: %v", err)
	}
}

func TestHTTPSender_clientTimeoutBeforeCallerDeadlineIsTransient(t *testing.T) {
	ts := stub(t, slowHandler)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := NewHTTPSender(ts.URL, 50*time.Millisecond).Send(ctx, smsFor("k"))
	pe, ok := AsError(err)
	if !ok || pe.Kind != KindTransient {
		t.Fatalf("err = %v", err)
	}
	if ctx.Err() != nil {
		t.Fatalf("caller context should still be live, got %v", ctx.Err())
	}
}

func TestHTTPSender_callerCancelIsNotClassified(t *testing.T) {
	ts := stub(t, slowHandler)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	_, err := NewHTTPSender(ts.URL, time.Second).Send(ctx, smsFor("k"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if _, ok := AsError(err); ok {
		t.Fatalf("cancel must not be a provider error: %v", err)
	}
}

func TestHTTPSender_connectionRefusedIsTransient(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()
	_, err := NewHTTPSender(url, time.Second).Send(context.Background(), smsFor("k"))
	pe, ok := AsError(err)
	if !ok || pe.Kind != KindTransient || pe.Status != 0 {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPSender_unusable2xxBodyIsTransientAndMalformed(t *testing.T) {
	for name, body := range map[string]string{
		"not json":         `not json`,
		"missing id":       `{}`,
		"empty id":         `{"message_id":""}`,
		"empty body":       ``,
		"wrong field type": `{"message_id":42}`,
	} {
		t.Run(name, func(t *testing.T) {
			ts := stub(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
			_, err := NewHTTPSender(ts.URL, time.Second).Send(context.Background(), smsFor("k"))
			pe, ok := AsError(err)
			if !ok || pe.Kind != KindTransient || pe.Status != 200 {
				t.Fatalf("err = %v", err)
			}
			if !errors.Is(err, ErrMalformedResponse) {
				t.Fatalf("errors.Is(err, ErrMalformedResponse) = false for %v", err)
			}
		})
	}
}

func TestHTTPSender_otherErrorsAreNotMalformed(t *testing.T) {
	ts := stub(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	_, err := NewHTTPSender(ts.URL, time.Second).Send(context.Background(), smsFor("k"))
	if errors.Is(err, ErrMalformedResponse) {
		t.Fatalf("a plain 503 must not be reported as a malformed 2xx: %v", err)
	}
}

// A redirect must never be followed: a 307/308 would re-POST the message (with
// its Idempotency-Key) to whatever address the response names.
func TestHTTPSender_doesNotFollowRedirects(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var targetHits int32
			target := stub(t, func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&targetHits, 1)
				_, _ = w.Write([]byte(`{"message_id":"must-never-be-reached"}`))
			})
			var firstHits int32
			first := stub(t, func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&firstHits, 1)
				http.Redirect(w, r, target.URL+r.URL.Path, code)
			})
			res, err := NewHTTPSender(first.URL, time.Second).Send(context.Background(), smsFor("k"))
			pe, ok := AsError(err)
			if !ok || pe.Kind != KindPermanent || pe.Status != code {
				t.Fatalf("res=%+v err=%v, want KindPermanent with status %d", res, err, code)
			}
			if got := atomic.LoadInt32(&targetHits); got != 0 {
				t.Fatalf("redirect target received %d request(s): the message was forwarded", got)
			}
			if got := atomic.LoadInt32(&firstHits); got != 1 {
				t.Fatalf("original server got %d requests, want 1", got)
			}
		})
	}
}

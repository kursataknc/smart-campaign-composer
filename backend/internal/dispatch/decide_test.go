package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

var pol = Policy{MaxAttempts: 5, BackoffBase: time.Second, BackoffMax: 30 * time.Second}

func perr(kind provider.Kind, status int, ra time.Duration, inner error) error {
	return fmt.Errorf("send: %w", &provider.Error{Kind: kind, Status: status, RetryAfter: ra, Err: inner})
}

func TestDecide_Success(t *testing.T) {
	d := decide(nil, 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusSent || d.Outcome != "sent" || d.Abandon {
		t.Errorf("decision = %+v", d)
	}
}

func TestDecide_TransientBacksOffWithJitterThenFails(t *testing.T) {
	err := perr(provider.KindTransient, 503, 0, errors.New("unavailable"))
	for attempts := 1; attempts <= 4; attempts++ {
		full := pol.BackoffBase << (attempts - 1)
		if full > pol.BackoffMax {
			full = pol.BackoffMax
		}
		lo := decide(err, attempts, pol, func() float64 { return 0 })
		hi := decide(err, attempts, pol, func() float64 { return 1 })
		if lo.Status != queue.StatusQueued || lo.Wait != full/2 || hi.Wait != full || lo.Outcome != "transient" || lo.HTTPStatus != 503 {
			t.Errorf("attempt %d: lo=%+v hi=%+v, want waits %v..%v", attempts, lo, hi, full/2, full)
		}
	}
	if d := decide(err, 5, pol, func() float64 { return 0 }); d.Status != queue.StatusFailed || d.Wait != 0 {
		t.Errorf("attempt 5 = %+v, want failed", d)
	}
}

func TestDecide_MaxAttemptsMeansExactlyThatManySends(t *testing.T) {
	err := perr(provider.KindTransient, 500, 0, errors.New("boom"))
	sends := 0
	for attempts := 1; ; attempts++ {
		sends++ // the dispatcher increments attempts at claim, then sends once
		if decide(err, attempts, pol, func() float64 { return 0 }).Status == queue.StatusFailed {
			break
		}
		if sends > 50 {
			t.Fatal("never failed")
		}
	}
	if sends != pol.MaxAttempts {
		t.Errorf("sends = %d, want %d", sends, pol.MaxAttempts)
	}
}

func TestDecide_RateLimited(t *testing.T) {
	j := func() float64 { return 0 }
	if d := decide(perr(provider.KindRateLimited, 429, 2*time.Second, nil), 1, pol, j); d.Status != queue.StatusQueued || d.Wait != 2*time.Second || d.Outcome != "rate_limited" || d.HTTPStatus != 429 {
		t.Errorf("with Retry-After = %+v", d)
	}
	if d := decide(perr(provider.KindRateLimited, 429, 0, nil), 2, pol, j); d.Wait != pol.BackoffBase { // d/2 of 2s
		t.Errorf("without Retry-After wait = %v, want the backoff", d.Wait)
	}
	if d := decide(perr(provider.KindRateLimited, 429, 24*time.Hour, nil), 1, pol, j); d.Wait != provider.MaxRetryAfter {
		t.Errorf("huge Retry-After wait = %v, want the %v cap", d.Wait, provider.MaxRetryAfter)
	}
	if d := decide(perr(provider.KindRateLimited, 429, time.Second, nil), 5, pol, j); d.Status != queue.StatusFailed {
		t.Errorf("a 429 on the last attempt = %+v, want failed (429 counts toward attempts)", d)
	}
}

func TestDecide_BackoffIsCapped(t *testing.T) {
	big := Policy{MaxAttempts: 100, BackoffBase: time.Second, BackoffMax: time.Hour}
	d := decide(perr(provider.KindTransient, 500, 0, nil), 99, big, func() float64 { return 1 })
	if d.Wait != provider.MaxRetryAfter {
		t.Errorf("wait = %v, want the %v cap (no overflow)", d.Wait, provider.MaxRetryAfter)
	}
}

func TestDecide_PermanentFailsAtOnce(t *testing.T) {
	for _, status := range []int{400, 404, 422, 301} {
		d := decide(perr(provider.KindPermanent, status, 0, errors.New("nope")), 1, pol, func() float64 { return 0 })
		if d.Status != queue.StatusFailed || d.Wait != 0 || d.Outcome != "permanent" || d.HTTPStatus != status {
			t.Errorf("status %d: %+v", status, d)
		}
	}
	d := decide(fmt.Errorf("x: %w", provider.ErrInvalidMessage), 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusFailed || d.Outcome != "invalid_message" {
		t.Errorf("invalid message = %+v", d)
	}
}

func TestDecide_MalformedResponseIsAmbiguousAndRetried(t *testing.T) {
	err := perr(provider.KindTransient, 200, 0, provider.ErrMalformedResponse)
	d := decide(err, 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusQueued || d.Outcome != "ambiguous" || !strings.HasPrefix(d.Error, "ambiguous:") {
		t.Errorf("first = %+v", d)
	}
	d = decide(err, 5, pol, func() float64 { return 0 })
	if d.Status != queue.StatusFailed || !strings.HasPrefix(d.Error, "ambiguous:") {
		t.Errorf("last = %+v, want failed with an ambiguous: last_error", d)
	}
}

func TestDecide_ContextErrors(t *testing.T) {
	d := decide(fmt.Errorf("send: %w", context.DeadlineExceeded), 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusQueued || d.Outcome != "timeout_ambiguous" || !strings.HasPrefix(d.Error, "ambiguous:") {
		t.Errorf("deadline = %+v", d)
	}
	if d := decide(fmt.Errorf("send: %w", context.Canceled), 1, pol, func() float64 { return 0 }); !d.Abandon {
		t.Errorf("cancel = %+v, want abandon (the lease recovers it)", d)
	}
}

func TestDecide_UnknownErrorIsRetriedAsTransient(t *testing.T) {
	d := decide(errors.New("something odd"), 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusQueued || d.Outcome != "error" {
		t.Errorf("decision = %+v", d)
	}
}

func TestDecide_ErrorTextIsBounded(t *testing.T) {
	d := decide(perr(provider.KindPermanent, 400, 0, errors.New(strings.Repeat("é", 5000))), 1, pol, func() float64 { return 0 })
	if len(d.Error) > 300 || !strings.HasPrefix(d.Error, "send: provider:") {
		t.Errorf("error length %d: %.40q", len(d.Error), d.Error)
	}
	if !strings.HasSuffix(d.Error, "é") && !strings.HasSuffix(d.Error, "…") {
		t.Errorf("cut inside a rune: %q", d.Error[len(d.Error)-4:])
	}
}

func TestJitter_SharedAcrossGoroutines(t *testing.T) {
	j := NewJitter(7)
	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if v := j(); v < 0 || v >= 1 {
					t.Errorf("jitter %v out of [0,1)", v)
					return
				}
			}
		}()
	}
	wg.Wait()
	a, b := NewJitter(7), NewJitter(7)
	if a() != b() {
		t.Error("the same seed must give the same sequence")
	}
}

// Review finding 2: a transport failure (connection reset after the request was
// written, body read failure) may follow an accepted send, like a timeout.
func TestDecide_TransportErrorIsAmbiguousAndSaysSoWhenItEndsTheMessage(t *testing.T) {
	err := perr(provider.KindTransient, 0, 0, errors.New("connection reset by peer"))
	d := decide(err, 1, pol, func() float64 { return 0 })
	if d.Status != queue.StatusQueued || d.Outcome != "transport_ambiguous" || !strings.HasPrefix(d.Error, "ambiguous:") {
		t.Errorf("first = %+v", d)
	}
	if d := decide(err, 5, pol, func() float64 { return 0 }); d.Status != queue.StatusFailed || !strings.HasPrefix(d.Error, "ambiguous:") {
		t.Errorf("last = %+v, want failed with an ambiguous: last_error", d)
	}
}

package dispatch

import (
	"context"
	"errors"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

// Policy is the retry policy.
type Policy struct {
	MaxAttempts int           // total Send calls per message, 429s included
	BackoffBase time.Duration // wait before the second attempt, before jitter
	BackoffMax  time.Duration // cap of the exponential part
}

// Decision is what to do with a message after one Send.
type Decision struct {
	Status     string        // queue.StatusSent, StatusQueued (retry after Wait) or StatusFailed
	Wait       time.Duration // for StatusQueued
	Outcome    string        // message_attempts.outcome
	Error      string        // message.last_error, bounded
	HTTPStatus int
	// Abandon means: write nothing. The caller was cancelled mid-send, so the
	// outcome is unknown and the lease reaper will recover the message.
	Abandon bool
}

const maxErrorBytes = 300

// decide maps the result of one Send to a Decision. attempts is the number of
// Send calls made so far in this retry round including this one (the claim's
// attempts minus its attempt base).
// It is a pure function so the whole table is tested without a database.
func decide(err error, attempts int, p Policy, jitter func() float64) Decision {
	if err == nil {
		return Decision{Status: queue.StatusSent, Outcome: "sent"}
	}
	last := attempts >= p.MaxAttempts
	retry := func(d Decision) Decision {
		if last {
			d.Status, d.Wait = queue.StatusFailed, 0
		} else {
			d.Status = queue.StatusQueued
		}
		return d
	}
	text := bound(err.Error())

	if errors.Is(err, provider.ErrInvalidMessage) {
		return Decision{Status: queue.StatusFailed, Outcome: "invalid_message", Error: text}
	}
	if errors.Is(err, context.Canceled) {
		return Decision{Abandon: true}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		// Our own send deadline: the provider may have accepted the message.
		return retry(Decision{Outcome: "timeout_ambiguous", Error: bound("ambiguous: send timed out: " + err.Error()), Wait: backoff(attempts, p, jitter)})
	}
	pe, ok := provider.AsError(err)
	if !ok {
		return retry(Decision{Outcome: "error", Error: text, Wait: backoff(attempts, p, jitter)})
	}
	switch {
	case errors.Is(err, provider.ErrMalformedResponse):
		return retry(Decision{Outcome: "ambiguous", HTTPStatus: pe.Status, Wait: backoff(attempts, p, jitter),
			Error: bound("ambiguous: provider returned " + statusText(pe.Status) + " with an unusable body; delivery is uncertain")})
	case pe.Kind == provider.KindRateLimited:
		wait := backoff(attempts, p, jitter)
		if pe.RetryAfter > 0 {
			wait = pe.RetryAfter
		}
		if wait > provider.MaxRetryAfter {
			wait = provider.MaxRetryAfter
		}
		return retry(Decision{Outcome: "rate_limited", HTTPStatus: pe.Status, Error: text, Wait: wait})
	case pe.Kind == provider.KindTransient && pe.Status == 0:
		// A transport failure (reset after the request was written, a body read
		// that failed after a 2xx) can follow an accepted send, like a timeout.
		return retry(Decision{Outcome: "transport_ambiguous", Error: bound("ambiguous: transport error: " + err.Error()), Wait: backoff(attempts, p, jitter)})
	case pe.Kind == provider.KindTransient:
		return retry(Decision{Outcome: "transient", HTTPStatus: pe.Status, Error: text, Wait: backoff(attempts, p, jitter)})
	default: // KindPermanent: 4xx including 422, and 3xx
		return Decision{Status: queue.StatusFailed, Outcome: "permanent", HTTPStatus: pe.Status, Error: text}
	}
}

func statusText(status int) string {
	if status == 0 {
		return "a success status"
	}
	return "status " + strconv.Itoa(status)
}

// backoff is min(base*2^(attempts-1), max) with equal jitter: half fixed, half
// random, so retries of many messages spread out without ever waiting less
// than half the step. Capped at provider.MaxRetryAfter whatever the config says.
func backoff(attempts int, p Policy, jitter func() float64) time.Duration {
	limit := p.BackoffMax
	if limit > provider.MaxRetryAfter {
		limit = provider.MaxRetryAfter
	}
	d := p.BackoffBase
	for i := 1; i < attempts && d < limit; i++ {
		d *= 2
	}
	if d > limit {
		d = limit
	}
	return d/2 + time.Duration(jitter()*float64(d/2))
}

// bound cuts s to maxErrorBytes on a rune boundary. This is a diagnostic
// string, never message content (hard rule 4 is about copy).
func bound(s string) string {
	if len(s) <= maxErrorBytes {
		return s
	}
	cut := maxErrorBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], "\x00")
}

// NewJitter returns a deterministic jitter source in [0,1) for a seed, safe for
// use by many goroutines (a bare *rand.Rand is not).
func NewJitter(seed int64) func() float64 {
	var mu sync.Mutex
	r := rand.New(rand.NewSource(seed))
	return func() float64 {
		mu.Lock()
		defer mu.Unlock()
		return r.Float64()
	}
}

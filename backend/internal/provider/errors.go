package provider

import (
	"errors"
	"fmt"
	"time"
)

// ErrMalformedResponse is wrapped in an *Error (KindTransient, Status 2xx) when
// the provider answered with a success status but an unusable body. The send
// may well have been accepted, so retrying with the same idempotency key is
// safe, but a dispatcher that gives up should record the outcome as uncertain
// (delivered, not confirmed) rather than as a plain failure.
var ErrMalformedResponse = errors.New("provider: success status with an unusable response body; the send may have been accepted")

// Kind classifies a provider failure into the retry policy of the spec.
type Kind int

const (
	// KindTransient: 5xx, client timeout or network error. Retry with backoff.
	KindTransient Kind = iota + 1
	// KindRateLimited: 429. Retry after RetryAfter when it is non-zero.
	KindRateLimited
	// KindPermanent: any other 4xx. Never retry.
	KindPermanent
)

func (k Kind) String() string {
	switch k {
	case KindTransient:
		return "transient"
	case KindRateLimited:
		return "rate_limited"
	case KindPermanent:
		return "permanent"
	}
	return fmt.Sprintf("kind(%d)", int(k))
}

// Error is a classified provider failure.
type Error struct {
	Kind       Kind
	Status     int           // HTTP status, 0 for transport failures
	RetryAfter time.Duration // only meaningful for KindRateLimited; 0 means unknown
	Err        error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("provider: %s (status %d)", e.Kind, e.Status)
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// AsError finds a *Error anywhere in err's chain.
func AsError(err error) (*Error, bool) {
	var pe *Error
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// Package mockserver is the HTTP handler behind cmd/mockprovider: a fake SMS
// and email provider with seeded fault injection and Idempotency-Key replay.
package mockserver

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// Rates are the probabilities of each injected fault per fresh attempt.
type Rates struct {
	RateLimit   float64
	ServerError float64
	Delay       float64
}

// RatesError names the offending setting: "rate_limit", "server_error",
// "delay" or "sum".
type RatesError struct {
	Field string
	Msg   string
}

func (e *RatesError) Error() string { return fmt.Sprintf("mockserver: rates: %s: %s", e.Field, e.Msg) }

// Validate is the only place the rate rules live: each rate in [0,1], sum <= 1.
func (r Rates) Validate() error {
	for _, f := range []struct {
		field string
		v     float64
	}{{"rate_limit", r.RateLimit}, {"server_error", r.ServerError}, {"delay", r.Delay}} {
		if !(f.v >= 0 && f.v <= 1) { // also rejects NaN
			return &RatesError{Field: f.field, Msg: fmt.Sprintf("must be within [0,1], got %v", f.v)}
		}
	}
	if sum := r.RateLimit + r.ServerError + r.Delay; sum > 1+1e-9 {
		return &RatesError{Field: "sum", Msg: fmt.Sprintf("rates must sum to at most 1, got %v", sum)}
	}
	return nil
}

type FaultKind int

const (
	FaultNone FaultKind = iota
	FaultRateLimit
	FaultServerError
	FaultDelay
)

// Fault is the outcome of Decide. Status is 429 for rate limits, 500/502/503
// for server errors and 0 otherwise.
type Fault struct {
	Kind   FaultKind
	Status int
}

var serverErrorStatuses = [...]int{500, 502, 503}

// Decide is a pure function of (seed, key, attempt): the same retries see the
// same faults regardless of how concurrent requests interleave.
func Decide(seed int64, rates Rates, key string, attempt int) Fault {
	h := sha256.Sum256(drawInput(seed, key, attempt))
	u := float64(binary.BigEndian.Uint64(h[:8])>>11) / (1 << 53) // uniform in [0,1)
	switch {
	case u < rates.RateLimit:
		return Fault{Kind: FaultRateLimit, Status: 429}
	case u < rates.RateLimit+rates.ServerError:
		return Fault{Kind: FaultServerError, Status: serverErrorStatuses[int(h[8])%len(serverErrorStatuses)]}
	case u < rates.RateLimit+rates.ServerError+rates.Delay:
		return Fault{Kind: FaultDelay}
	}
	return Fault{Kind: FaultNone}
}

// drawInput encodes the hash input unambiguously: fixed-width seed and
// attempt, then a length-prefixed key, so no separator can be forged.
func drawInput(seed int64, key string, attempt int) []byte {
	b := make([]byte, 0, 20+len(key))
	b = binary.BigEndian.AppendUint64(b, uint64(seed))
	b = binary.BigEndian.AppendUint64(b, uint64(int64(attempt)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(key)))
	return append(b, key...)
}

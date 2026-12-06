package campaign

import (
	"errors"
	"time"
)

// The window a send time must fall in (ADR-0012). Constants, not
// configuration: they bound what a marketer can promise, and nobody should
// widen them per deployment.
const (
	// PastTolerance covers clock skew between the browser and the server and
	// the time it takes to click Approve. A time inside it is simply "now".
	PastTolerance = time.Minute
	// MaxScheduleHorizon: the audience and the copy are frozen at approval, so a
	// campaign promised for next year would send a stale audience, and a typo in
	// the year should fail loudly.
	MaxScheduleHorizon = 30 * 24 * time.Hour
)

// Errors of ValidateSendAt; the API maps them to fixed responses.
var (
	ErrSendAtPast   = errors.New("the send time is in the past")
	ErrSendAtTooFar = errors.New("the send time is too far ahead")
)

// ValidateSendAt checks sendAt against now and returns it in UTC, rounded to
// microseconds (what timestamptz stores), so the stored value and the checked
// value are the same instant. The bounds are inclusive.
func ValidateSendAt(now, sendAt time.Time) (time.Time, error) {
	at := sendAt.UTC().Round(time.Microsecond)
	if at.Before(now.Add(-PastTolerance)) {
		return time.Time{}, ErrSendAtPast
	}
	if at.After(now.Add(MaxScheduleHorizon)) {
		return time.Time{}, ErrSendAtTooFar
	}
	return at, nil
}

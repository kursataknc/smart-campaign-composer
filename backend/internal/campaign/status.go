// Package campaign is the domain service behind the campaign API: the status
// state machine, audience queries, content revisions and approval into the
// message queue. It knows nothing about HTTP.
package campaign

import (
	"errors"
	"fmt"
)

// Status is a campaign_status enum label.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusApproved  Status = "approved"
	StatusSending   Status = "sending"
	StatusCompleted Status = "completed"
	StatusCancelled Status = "cancelled"
)

// ErrInvalidTransition is wrapped by Transition for a refused move.
var ErrInvalidTransition = errors.New("invalid campaign status transition")

// allowed is the only definition of the state machine. draft -> approved is
// written by this package; approved -> sending -> completed by the dispatcher
// (Phase 6). cancelled has no transition yet.
var allowed = map[Status]Status{
	StatusDraft:    StatusApproved,
	StatusApproved: StatusSending,
	StatusSending:  StatusCompleted,
}

// CanTransition reports whether from -> to is a legal move.
func CanTransition(from, to Status) bool {
	next, ok := allowed[from]
	return ok && next == to
}

// Transition returns nil for a legal move and an ErrInvalidTransition error otherwise.
func Transition(from, to Status) error {
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return nil
}

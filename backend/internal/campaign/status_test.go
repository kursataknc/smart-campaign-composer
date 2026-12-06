package campaign

import (
	"errors"
	"testing"
)

func TestTransitions_AllPairs(t *testing.T) {
	all := []Status{StatusDraft, StatusApproved, StatusSending, StatusCompleted, StatusCancelled}
	allowed := map[[2]Status]bool{
		{StatusDraft, StatusApproved}:     true,
		{StatusApproved, StatusSending}:   true,
		{StatusApproved, StatusCompleted}: true, // empty audience or every recipient skipped: nothing to send
		{StatusSending, StatusCompleted}:  true,
		{StatusCompleted, StatusSending}:  true, // manual retry of failed messages (ADR-0011)
		{StatusApproved, StatusCancelled}: true, // cancel before the first claim (ADR-0012)
	}
	for _, from := range all {
		for _, to := range all {
			err := Transition(from, to)
			if allowed[[2]Status{from, to}] {
				if err != nil || !CanTransition(from, to) {
					t.Errorf("%s -> %s should be allowed, got %v", from, to, err)
				}
				continue
			}
			if !errors.Is(err, ErrInvalidTransition) || CanTransition(from, to) {
				t.Errorf("%s -> %s should be refused with ErrInvalidTransition, got %v", from, to, err)
			}
		}
	}
}

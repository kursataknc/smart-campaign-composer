// Package segment turns an untrusted JSON segment rule (usually written by an
// LLM) into a validated tree and then into one parameterized SQL query.
// Identifiers come only from the allowlist table; every value is a bound
// argument (CLAUDE.md hard rule 1).
package segment

import (
	"errors"
	"fmt"
)

// ErrInvalidSegment is wrapped by every Parse and Validate failure.
var ErrInvalidSegment = errors.New("invalid segment rule")

// Cond is a field condition: users.<field> at top level, or a field of the
// relation inside a where list.
type Cond struct {
	Field string `json:"field,omitempty"`
	Op    string `json:"op,omitempty"`
	Value any    `json:"value,omitempty"`
}

// Relation is an exists/not_exists block over an allowlisted relation within
// the last WithinDays days.
type Relation struct {
	Relation   string `json:"relation"`
	WithinDays int    `json:"within_days"`
	Where      []Cond `json:"where,omitempty"`
}

// Node is one rule node. Exactly one kind must be set: And, Or, Not, a field
// condition (Cond), Exists or NotExists. And/Or are slices so that an empty
// array ("and": []) differs from an absent key (nil).
type Node struct {
	And []Node `json:"and,omitempty"`
	Or  []Node `json:"or,omitempty"`
	Not *Node  `json:"not,omitempty"`
	Cond
	Exists    *Relation `json:"exists,omitempty"`
	NotExists *Relation `json:"not_exists,omitempty"`
}

// invalid builds an error wrapping ErrInvalidSegment.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSegment, fmt.Sprintf(format, args...))
}

// echo quotes untrusted text for an error message, cut to 40 runes, so a
// hostile rule cannot inflate messages that Phase 4 feeds back to the model.
func echo(s string) string {
	r := []rune(s)
	if len(r) > 40 {
		return fmt.Sprintf("%q…", string(r[:40]))
	}
	return fmt.Sprintf("%q", s)
}

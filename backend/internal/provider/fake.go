package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Fake is an in-process Sender for tests. It mirrors the provider's
// idempotency semantics: a key that was already accepted returns the first
// result with Replayed set and is not recorded again, and the same key with a
// different message is a permanent 422 (as the real provider answers).
type Fake struct {
	mu       sync.Mutex
	script   []error
	accepted []Message
	results  map[string]accepted
	attempts int
}

type accepted struct {
	msg Message // Message is comparable: equality is the payload fingerprint
	res Result
}

func NewFake() *Fake {
	return &Fake{results: make(map[string]accepted)}
}

// Enqueue scripts the outcome of the next calls, in order. A nil entry means
// success. Calls with an already accepted key do not consume the script.
func (f *Fake) Enqueue(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = append(f.script, errs...)
}

func (f *Fake) Send(ctx context.Context, m Message) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := m.Validate(); err != nil {
		return Result{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempts++
	if prev, ok := f.results[m.IdempotencyKey]; ok {
		if prev.msg != m {
			return Result{}, &Error{Kind: KindPermanent, Status: 422, Err: errors.New("idempotency key was already used with a different message")}
		}
		r := prev.res
		r.Replayed = true
		return r, nil
	}
	if len(f.script) > 0 {
		next := f.script[0]
		f.script = f.script[1:]
		if next != nil {
			return Result{}, next
		}
	}
	r := Result{ProviderMessageID: fmt.Sprintf("fake-%d", len(f.accepted)+1)}
	f.results[m.IdempotencyKey] = accepted{msg: m, res: r}
	f.accepted = append(f.accepted, m)
	return r, nil
}

// Accepted returns the unique accepted messages in first-seen order.
func (f *Fake) Accepted() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Message(nil), f.accepted...)
}

// Attempts counts Send calls that passed validation.
func (f *Fake) Attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

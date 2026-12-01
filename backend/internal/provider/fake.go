package provider

import (
	"context"
	"fmt"
	"sync"
)

// Fake is an in-process Sender for tests. It mirrors the provider's
// idempotency semantics: a key that was already accepted returns the first
// result with Replayed set and is not recorded again.
type Fake struct {
	mu       sync.Mutex
	script   []error
	accepted []Message
	results  map[string]Result
	attempts int
}

func NewFake() *Fake {
	return &Fake{results: make(map[string]Result)}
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
	if r, ok := f.results[m.IdempotencyKey]; ok {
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
	f.results[m.IdempotencyKey] = r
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

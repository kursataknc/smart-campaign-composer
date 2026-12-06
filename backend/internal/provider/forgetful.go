package provider

import (
	"context"
	"sync"
)

// Forgetful is an in-process Sender for tests that models a provider which has
// forgotten its idempotency keys (a real provider expires them; the mock keeps
// them in memory for ever). Every Send with a valid message DELIVERS it, even a
// repeat of a key it has seen, and records that. Scripted errors are returned
// after the delivery, so "accepted, but the answer was lost" is expressible.
//
// It exists to show what the retry gate can and cannot do: the contract says a
// repeated key is a replay, and when the provider breaks that contract nothing
// on our side can tell a duplicate from a first delivery.
type Forgetful struct {
	mu         sync.Mutex
	script     []error
	deliveries map[string]int
}

func NewForgetful() *Forgetful { return &Forgetful{deliveries: make(map[string]int)} }

// Enqueue scripts the errors of the next calls, in order; nil means success.
func (f *Forgetful) Enqueue(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = append(f.script, errs...)
}

func (f *Forgetful) Send(ctx context.Context, m Message) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := m.Validate(); err != nil {
		return Result{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deliveries[m.IdempotencyKey]++
	if len(f.script) > 0 {
		next := f.script[0]
		f.script = f.script[1:]
		if next != nil {
			return Result{}, next
		}
	}
	return Result{ProviderMessageID: "forgetful"}, nil
}

// Deliveries is how many times the message with this key was delivered.
func (f *Forgetful) Deliveries(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deliveries[key]
}

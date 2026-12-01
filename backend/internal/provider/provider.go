// Package provider defines the seam between the dispatcher and an external
// SMS/email provider: a Sender interface, the message and error types it
// speaks, a real HTTP implementation and an in-process fake.
package provider

import (
	"context"
	"errors"
	"fmt"
)

// Channel is a delivery channel. Exactly two exist.
type Channel string

const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// Sentinel validation errors. ErrMissingIdempotencyKey also satisfies
// errors.Is(err, ErrInvalidMessage).
var (
	ErrInvalidMessage        = errors.New("provider: invalid message")
	ErrMissingIdempotencyKey = errors.New("provider: missing idempotency key")
)

// Message is one outbound message. Subject is only valid for email.
type Message struct {
	Channel        Channel
	To             string
	Subject        string
	Body           string
	IdempotencyKey string
}

// Validate is the single validation path shared by every Sender. It never
// inspects content length: limits belong to content generation.
func (m Message) Validate() error {
	switch m.Channel {
	case ChannelSMS, ChannelEmail:
	default:
		return fmt.Errorf("%w: unknown channel %q", ErrInvalidMessage, m.Channel)
	}
	if m.IdempotencyKey == "" {
		return fmt.Errorf("%w: %w", ErrInvalidMessage, ErrMissingIdempotencyKey)
	}
	if m.To == "" {
		return fmt.Errorf("%w: empty recipient", ErrInvalidMessage)
	}
	if m.Body == "" {
		return fmt.Errorf("%w: empty body", ErrInvalidMessage)
	}
	if m.Channel == ChannelSMS && m.Subject != "" {
		return fmt.Errorf("%w: sms cannot have a subject", ErrInvalidMessage)
	}
	return nil
}

// Result is a successful send. Replayed is true when the provider recognised
// the idempotency key and returned the first result instead of sending again.
type Result struct {
	ProviderMessageID string
	Replayed          bool
}

// Sender sends one message. Errors from the provider are *Error (see AsError);
// validation failures wrap ErrInvalidMessage; context errors are returned as is.
type Sender interface {
	Send(ctx context.Context, m Message) (Result, error)
}

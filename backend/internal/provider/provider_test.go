package provider

import (
	"errors"
	"fmt"
	"testing"
)

func TestMessageValidate(t *testing.T) {
	tests := []struct {
		name    string
		msg     Message
		wantErr bool
	}{
		{"valid sms", Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: "k"}, false},
		{"valid email with subject", Message{Channel: ChannelEmail, To: "a@example.test", Subject: "s", Body: "b", IdempotencyKey: "k"}, false},
		{"empty key", Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi"}, true},
		{"unknown channel", Message{Channel: "push", To: "x", Body: "hi", IdempotencyKey: "k"}, true},
		{"empty to", Message{Channel: ChannelSMS, Body: "hi", IdempotencyKey: "k"}, true},
		{"empty body", Message{Channel: ChannelSMS, To: "+905551112233", IdempotencyKey: "k"}, true},
		{"sms with subject", Message{Channel: ChannelSMS, To: "+905551112233", Subject: "s", Body: "hi", IdempotencyKey: "k"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.msg.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("error %v does not wrap ErrInvalidMessage", err)
			}
		})
	}
}

func TestMessageValidate_missingKeyIsSentinel(t *testing.T) {
	err := Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi"}.Validate()
	if !errors.Is(err, ErrMissingIdempotencyKey) {
		t.Fatalf("want ErrMissingIdempotencyKey, got %v", err)
	}
	if !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("missing key must also satisfy ErrInvalidMessage, got %v", err)
	}
}

func TestAsError(t *testing.T) {
	wrapped := fmt.Errorf("send: %w", &Error{Kind: KindRateLimited, Status: 429})
	pe, ok := AsError(wrapped)
	if !ok || pe.Kind != KindRateLimited || pe.Status != 429 {
		t.Fatalf("AsError(wrapped) = %+v, %v", pe, ok)
	}
	if _, ok := AsError(errors.New("plain")); ok {
		t.Fatal("AsError(plain) must be false")
	}
}

func TestMessageValidate_keyRules(t *testing.T) {
	msg := func(key string) Message {
		return Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: key}
	}
	valid := []string{"k", "hash-abc_123", "campaign:1/user:2", "a b", "ş"}
	for _, k := range valid {
		if err := msg(k).Validate(); err != nil {
			t.Errorf("key %q should be valid: %v", k, err)
		}
	}
	missing := []string{"", " ", "\t", "  \t "}
	for _, k := range missing {
		if err := msg(k).Validate(); !errors.Is(err, ErrMissingIdempotencyKey) {
			t.Errorf("blank key %q: want ErrMissingIdempotencyKey, got %v", k, err)
		}
	}
	invalid := []string{"k ", " k", "\tk", "k\n", "k\r\nX-Evil: 1", "k\x00", "k\x7f", "a\x1fb"}
	for _, k := range invalid {
		err := msg(k).Validate()
		if !errors.Is(err, ErrInvalidMessage) || errors.Is(err, ErrMissingIdempotencyKey) {
			t.Errorf("key %q: want ErrInvalidMessage (not the missing sentinel), got %v", k, err)
		}
	}
}

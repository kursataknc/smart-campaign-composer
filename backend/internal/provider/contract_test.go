package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"smartcampaign/internal/provider"
	"smartcampaign/internal/provider/mockserver"
)

// runContract is the behavior every provider.Sender must have, so the Fake the
// dispatcher tests rely on cannot drift from the real HTTP sender.
func runContract(t *testing.T, newSender func(t *testing.T) provider.Sender) {
	sms := func(key string) provider.Message {
		return provider.Message{Channel: provider.ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: key}
	}
	email := func(key string) provider.Message {
		return provider.Message{Channel: provider.ChannelEmail, To: "a@example.test", Subject: "Merhaba", Body: "Body", IdempotencyKey: key}
	}

	t.Run("accepts_sms_and_email", func(t *testing.T) {
		s := newSender(t)
		for _, m := range []provider.Message{sms("c1"), email("c2")} {
			res, err := s.Send(context.Background(), m)
			if err != nil || res.ProviderMessageID == "" || res.Replayed {
				t.Fatalf("%s: res=%+v err=%v", m.Channel, res, err)
			}
		}
	})
	t.Run("same_key_replays_same_result", func(t *testing.T) {
		s := newSender(t)
		first, err := s.Send(context.Background(), sms("c3"))
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.Send(context.Background(), sms("c3"))
		if err != nil {
			t.Fatal(err)
		}
		if first.Replayed || !second.Replayed || second.ProviderMessageID != first.ProviderMessageID {
			t.Fatalf("first=%+v second=%+v", first, second)
		}
	})
	t.Run("same_key_different_payload_is_permanent", func(t *testing.T) {
		s := newSender(t)
		first, err := s.Send(context.Background(), sms("c5"))
		if err != nil {
			t.Fatal(err)
		}
		different := sms("c5")
		different.Body = "a different message"
		otherChannel := email("c5")
		for name, m := range map[string]provider.Message{"different body": different, "different channel": otherChannel} {
			_, err := s.Send(context.Background(), m)
			pe, ok := provider.AsError(err)
			if !ok || pe.Kind != provider.KindPermanent || pe.Status != 422 {
				t.Fatalf("%s: want permanent 422, got %v", name, err)
			}
		}
		// the original message is still replayable and nothing new was accepted
		again, err := s.Send(context.Background(), sms("c5"))
		if err != nil || !again.Replayed || again.ProviderMessageID != first.ProviderMessageID {
			t.Fatalf("original replay after conflicts: %+v %v", again, err)
		}
	})
	t.Run("empty_key_rejected", func(t *testing.T) {
		if _, err := newSender(t).Send(context.Background(), sms("")); !errors.Is(err, provider.ErrMissingIdempotencyKey) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("unusable_keys_rejected_before_sending", func(t *testing.T) {
		s := newSender(t)
		for _, k := range []string{" ", "k ", "k\n", "k\r\nX-Evil: 1"} {
			if _, err := s.Send(context.Background(), sms(k)); !errors.Is(err, provider.ErrInvalidMessage) {
				t.Fatalf("key %q: got %v", k, err)
			}
		}
	})
	t.Run("invalid_message_rejected", func(t *testing.T) {
		bad := []provider.Message{
			{Channel: "push", To: "x", Body: "b", IdempotencyKey: "k"},
			{Channel: provider.ChannelSMS, Body: "b", IdempotencyKey: "k"},
			{Channel: provider.ChannelSMS, To: "x", IdempotencyKey: "k"},
			{Channel: provider.ChannelSMS, To: "x", Subject: "s", Body: "b", IdempotencyKey: "k"},
		}
		s := newSender(t)
		for i, m := range bad {
			if _, err := s.Send(context.Background(), m); !errors.Is(err, provider.ErrInvalidMessage) {
				t.Fatalf("case %d: got %v", i, err)
			}
		}
	})
	t.Run("unicode_body_round_trips_without_error", func(t *testing.T) {
		m := email("c4")
		m.Subject, m.Body = "İndirim şimdi başladı", "Merhaba Çağlar, ğüşıöç İSTANBUL"
		if _, err := newSender(t).Send(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	})
}

func TestContract_Fake(t *testing.T) {
	runContract(t, func(t *testing.T) provider.Sender { return provider.NewFake() })
}

func TestContract_HTTPAgainstMock(t *testing.T) {
	runContract(t, func(t *testing.T) provider.Sender {
		ts := httptest.NewServer(mockserver.New(mockserver.Options{}).Handler())
		t.Cleanup(ts.Close)
		return provider.NewHTTPSender(ts.URL, time.Second)
	})
}

type providerStats struct {
	Accepted map[string]int `json:"accepted"`
	Replays  int            `json:"replays"`
	Faults   map[string]int `json:"faults"`
}

func fetchStats(t *testing.T, url string) providerStats {
	t.Helper()
	resp, err := http.Get(url + "/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s providerStats
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// The provider accepts and records the send, answers too slowly, the client
// gives up, and the retry with the same key must not send a second time.
func TestHTTPAgainstMock_ambiguousTimeoutThenRetryIsOneSend(t *testing.T) {
	ts := httptest.NewServer(mockserver.New(mockserver.Options{Rates: mockserver.Rates{Delay: 1}, Delay: 300 * time.Millisecond}).Handler())
	t.Cleanup(ts.Close)
	s := provider.NewHTTPSender(ts.URL, 50*time.Millisecond)
	m := provider.Message{Channel: provider.ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: "ambiguous-1"}

	_, err := s.Send(context.Background(), m)
	if pe, ok := provider.AsError(err); !ok || pe.Kind != provider.KindTransient {
		t.Fatalf("first send: want transient timeout, got %v", err)
	}
	// The retry is a fast replay; give it a generous timeout so a loaded
	// machine cannot turn the assertion into a second ambiguous timeout.
	res, err := provider.NewHTTPSender(ts.URL, 2*time.Second).Send(context.Background(), m)
	if err != nil || !res.Replayed {
		t.Fatalf("retry: res=%+v err=%v, want a replay of the first send", res, err)
	}
	if st := fetchStats(t, ts.URL); st.Accepted["sms"] != 1 {
		t.Fatalf("provider accepted %d sms, want exactly 1", st.Accepted["sms"])
	}
}

func TestHTTPAgainstMock_retriesConvergeUnderSeededFaults(t *testing.T) {
	const total = 200
	ts := httptest.NewServer(mockserver.New(mockserver.Options{
		Seed:       3,
		Rates:      mockserver.Rates{RateLimit: 0.10, ServerError: 0.10, Delay: 0.05},
		Delay:      300 * time.Millisecond,
		RetryAfter: time.Second,
	}).Handler())
	t.Cleanup(ts.Close)
	s := provider.NewHTTPSender(ts.URL, 100*time.Millisecond)

	var slept []time.Duration // what a dispatcher would wait; the test does not sleep
	attemptsTotal := 0
	for i := 0; i < total; i++ {
		ch, to := provider.ChannelSMS, "+905551112233"
		if i%2 == 1 {
			ch, to = provider.ChannelEmail, "a@example.test"
		}
		m := provider.Message{Channel: ch, To: to, Body: "hi", IdempotencyKey: fmt.Sprintf("conv-%d", i)}
		var done bool
		for attempt := 1; attempt <= 10 && !done; attempt++ {
			attemptsTotal++
			_, err := s.Send(context.Background(), m)
			if err == nil {
				done = true
				break
			}
			pe, ok := provider.AsError(err)
			if !ok || pe.Kind == provider.KindPermanent {
				t.Fatalf("message %d attempt %d: unexpected error %v", i, attempt, err)
			}
			if pe.Kind == provider.KindRateLimited {
				slept = append(slept, pe.RetryAfter)
			}
		}
		if !done {
			t.Fatalf("message %d did not converge in 10 attempts", i)
		}
	}

	st := fetchStats(t, ts.URL)
	if got := st.Accepted["sms"] + st.Accepted["email"]; got != total {
		t.Fatalf("provider accepted %d unique sends, want %d (duplicates or losses)", got, total)
	}
	if attemptsTotal <= total {
		t.Fatalf("no retries happened (%d attempts for %d messages): faults were not exercised", attemptsTotal, total)
	}
	if len(slept) == 0 {
		t.Fatal("no 429 observed")
	}
	for _, d := range slept {
		if d != time.Second {
			t.Fatalf("429 RetryAfter = %v, want 1s", d)
		}
	}
}

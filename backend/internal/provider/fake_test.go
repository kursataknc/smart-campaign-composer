package provider

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func smsMsg(key string) Message {
	return Message{Channel: ChannelSMS, To: "+905551112233", Body: "hi", IdempotencyKey: key}
}

func TestFake_successAndReplay(t *testing.T) {
	f := NewFake()
	r1, err := f.Send(context.Background(), smsMsg("k1"))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := f.Send(context.Background(), smsMsg("k1"))
	if err != nil {
		t.Fatal(err)
	}
	if r1.Replayed || !r2.Replayed {
		t.Fatalf("Replayed: first=%v second=%v", r1.Replayed, r2.Replayed)
	}
	if r1.ProviderMessageID != "fake-1" || r2.ProviderMessageID != r1.ProviderMessageID {
		t.Fatalf("ids: %q %q", r1.ProviderMessageID, r2.ProviderMessageID)
	}
	if got := len(f.Accepted()); got != 1 {
		t.Fatalf("Accepted() = %d, want 1", got)
	}
	if f.Attempts() != 2 {
		t.Fatalf("Attempts() = %d, want 2", f.Attempts())
	}
}

func TestFake_scriptedErrorsInOrder(t *testing.T) {
	f := NewFake()
	f.Enqueue(&Error{Kind: KindTransient, Status: 503}, nil)
	_, err := f.Send(context.Background(), smsMsg("k1"))
	pe, ok := AsError(err)
	if !ok || pe.Kind != KindTransient {
		t.Fatalf("first call: %v", err)
	}
	if _, err := f.Send(context.Background(), smsMsg("k1")); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if _, err := f.Send(context.Background(), smsMsg("k2")); err != nil {
		t.Fatalf("third call: %v", err)
	}
}

func TestFake_failedSendNotRecorded(t *testing.T) {
	f := NewFake()
	f.Enqueue(&Error{Kind: KindPermanent, Status: 400})
	if _, err := f.Send(context.Background(), smsMsg("k1")); err == nil {
		t.Fatal("want scripted error")
	}
	if len(f.Accepted()) != 0 {
		t.Fatal("failed send must not be recorded")
	}
	r, err := f.Send(context.Background(), smsMsg("k1"))
	if err != nil || r.Replayed {
		t.Fatalf("retry after failure: %+v %v", r, err)
	}
}

func TestFake_rejectsInvalidMessage(t *testing.T) {
	f := NewFake()
	f.Enqueue(errors.New("must not be consumed"))
	_, err := f.Send(context.Background(), smsMsg(""))
	if !errors.Is(err, ErrMissingIdempotencyKey) {
		t.Fatalf("got %v", err)
	}
	if f.Attempts() != 0 {
		t.Fatalf("invalid message counted as attempt: %d", f.Attempts())
	}
	// the scripted error is still queued
	if _, err := f.Send(context.Background(), smsMsg("k")); err == nil || errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("scripted error should surface on first valid send, got %v", err)
	}
}

func TestFake_concurrentSameKeyAcceptsOnce(t *testing.T) {
	f := NewFake()
	var wg sync.WaitGroup
	var mu sync.Mutex
	replays := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := f.Send(context.Background(), smsMsg("same"))
			if err != nil {
				t.Error(err)
				return
			}
			if r.Replayed {
				mu.Lock()
				replays++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(f.Accepted()) != 1 || replays != 49 {
		t.Fatalf("accepted=%d replays=%d", len(f.Accepted()), replays)
	}
}

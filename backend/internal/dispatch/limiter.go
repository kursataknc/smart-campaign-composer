// Package dispatch is the sending policy: a per-channel token bucket, the
// retry decision table and the worker loop that ties them to the queue and the
// provider (ADR-0007).
package dispatch

import (
	"context"
	"errors"
	"sync"
	"time"

	"smartcampaign/internal/clock"
)

// Sleeper waits for d or until ctx ends. Injected so tests never wait for
// real time.
type Sleeper func(ctx context.Context, d time.Duration) error

// RealSleep waits on a timer and honours ctx.
func RealSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// sendLag is how long a send may take to start after it was admitted without a
// one-second window of real send times exceeding the rate.
const sendLag = 20 * time.Millisecond

// Limiter is a token bucket with burst 1: slots are one interval apart and an
// idle period earns no credit (a burst of B would allow B+rate). Slots only pace:
// a late timer or a stalled process can wake many callers at once, so Wait also
// admits at most rate sends in any window of a second plus sendLag of actual
// admission times. The achieved rate is about 2% under the ceiling. Reserve is pure arithmetic over the
// injected clock; Wait adds the sleep. One Limiter per channel, shared by all
// that channel's workers. Safe for concurrent use.
type Limiter struct {
	clk      clock.Clock
	interval time.Duration
	sleep    Sleeper

	mu       sync.Mutex
	nextFree time.Time
	admitted []time.Time // ring of the last rate admission times
	oldest   int
	waits    int64
	waited   time.Duration
}

// NewLimiter returns a Limiter for perSecond tokens per second. A nil sleep
// means RealSleep. The interval is rounded up.
func NewLimiter(clk clock.Clock, perSecond int, sleep Sleeper) (*Limiter, error) {
	if perSecond <= 0 {
		return nil, errors.New("dispatch: rate must be positive")
	}
	if sleep == nil {
		sleep = RealSleep
	}
	n := time.Duration(perSecond)
	return &Limiter{clk: clk, interval: (time.Second + sendLag + n - 1) / n, sleep: sleep, admitted: make([]time.Time, perSecond)}, nil
}

// Reserve takes the next slot and returns when it starts and how long from now
// that is (0 when the bucket is idle).
func (l *Limiter) Reserve() (slot time.Time, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	slot = l.nextFree
	if slot.Before(now) {
		slot = now
	}
	l.nextFree = slot.Add(l.interval)
	return slot, slot.Sub(now)
}

// Wait reserves a slot, sleeps until it, then waits until the send is admitted.
// A cancelled context returns its error (the slot is spent; that only makes the
// limiter more conservative).
func (l *Limiter) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, wait := l.Reserve()
	for {
		if wait > 0 {
			l.mu.Lock()
			l.waits++
			l.waited += wait
			l.mu.Unlock()
			if err := l.sleep(ctx, wait); err != nil {
				return err
			}
		}
		if wait = l.admit(); wait <= 0 {
			return nil
		}
	}
}

// admit records a send now and returns 0, or returns how long until the send
// rate places back is old enough.
func (l *Limiter) admit() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	if first := l.admitted[l.oldest]; !first.IsZero() {
		if wait := first.Add(time.Second + sendLag).Sub(now); wait > 0 {
			return wait
		}
	}
	l.admitted[l.oldest] = now
	l.oldest = (l.oldest + 1) % len(l.admitted)
	return 0
}

// Stats returns how many calls had to wait and the total time they were told
// to wait.
func (l *Limiter) Stats() (waits int64, total time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.waits, l.waited
}

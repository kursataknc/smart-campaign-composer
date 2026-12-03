package dispatch

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/clock"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// maxWindow is the largest number of instants inside any half-open window
// [t, t+w) that starts at one of the instants.
func maxWindow(ts []time.Time, w time.Duration) int {
	sorted := append([]time.Time(nil), ts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	best := 0
	for i := range sorted {
		n := 0
		for j := i; j < len(sorted) && sorted[j].Before(sorted[i].Add(w)); j++ {
			n++
		}
		if n > best {
			best = n
		}
	}
	return best
}

func reserveAll(t *testing.T, l *Limiter, total, goroutines int) []time.Time {
	t.Helper()
	var (
		mu    sync.Mutex
		slots []time.Time
		wg    sync.WaitGroup
	)
	per := total / goroutines
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				slot, _ := l.Reserve()
				mu.Lock()
				slots = append(slots, slot)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return slots
}

// A send starts a little after its slot, by a different amount each time. The
// ceiling holds in real time only if the slot rate+1 places later is more than
// a second away by at least that lag.
func TestLimiter_ToleratesSendLagWithinTheCeiling(t *testing.T) {
	const rate, lag = 100, 20 * time.Millisecond
	l, err := NewLimiter(clock.NewFake(t0), rate, nil)
	if err != nil {
		t.Fatal(err)
	}
	slots := reserveAll(t, l, 500, 1)
	for i := 0; i+rate < len(slots); i++ {
		if got := slots[i+rate].Sub(slots[i]); got < time.Second+lag {
			t.Fatalf("slots %d and %d are %s apart, want at least %s", i, i+rate, got, time.Second+lag)
		}
	}
}

func TestLimiter_SlotsNeverExceedRatePerHalfOpenSecond(t *testing.T) {
	for _, rate := range []int{100, 3, 7} {
		for _, g := range []int{1, 16} {
			l, err := NewLimiter(clock.NewFake(t0), rate, nil)
			if err != nil {
				t.Fatal(err)
			}
			slots := reserveAll(t, l, 960, g)
			if got := maxWindow(slots, time.Second); got > rate {
				t.Errorf("rate %d, %d goroutines: %d slots in one second", rate, g, got)
			}
		}
	}
}

func TestLimiter_FirstReservationIsImmediateAndLaterOnesAreSpaced(t *testing.T) {
	l, _ := NewLimiter(clock.NewFake(t0), 100, nil)
	if slot, wait := l.Reserve(); wait != 0 || !slot.Equal(t0) {
		t.Fatalf("first = %v wait %v, want now and 0", slot, wait)
	}
	if _, wait := l.Reserve(); wait != 10200*time.Microsecond {
		t.Fatalf("second wait = %v, want 10.2ms", wait)
	}
}

func TestLimiter_NoBurstCredit(t *testing.T) {
	clk := clock.NewFake(t0)
	l, _ := NewLimiter(clk, 100, nil)
	l.Reserve()
	clk.Advance(10 * time.Second) // idle: a leaky design would now allow a burst
	slots := reserveAll(t, l, 300, 4)
	if got := maxWindow(slots, time.Second); got > 100 {
		t.Errorf("%d slots in one second after an idle period", got)
	}
}

func TestLimiter_WaitUsesInjectedSleepAndCountsIt(t *testing.T) {
	var slept []time.Duration
	l, _ := NewLimiter(clock.NewFake(t0), 100, func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	})
	for i := 0; i < 3; i++ {
		if err := l.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 2 || slept[0] != 10200*time.Microsecond || slept[1] != 20400*time.Microsecond {
		t.Errorf("slept = %v, want [10.2ms 20.4ms] (the first token is free)", slept)
	}
	if n, total := l.Stats(); n != 2 || total != 30600*time.Microsecond {
		t.Errorf("stats = %d waits, %v total", n, total)
	}
}

func TestLimiter_WaitReturnsContextError(t *testing.T) {
	l, _ := NewLimiter(clock.NewFake(t0), 100, func(ctx context.Context, d time.Duration) error { return ctx.Err() })
	l.Reserve()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.Wait(ctx); err == nil {
		t.Fatal("Wait on a cancelled context must fail")
	}
}

func TestLimiter_RejectsNonPositiveRate(t *testing.T) {
	for _, r := range []int{0, -1} {
		if _, err := NewLimiter(clock.NewFake(t0), r, nil); err == nil {
			t.Errorf("rate %d accepted", r)
		}
	}
}

package clock

import (
	"sync"
	"testing"
	"time"
)

var (
	_ Clock = Real{}
	_ Clock = (*Fake)(nil)
)

func TestFake_returnsSetTimeInUTC(t *testing.T) {
	istanbul := time.FixedZone("EET", 3*3600)
	in := time.Date(2026, 12, 2, 15, 0, 0, 0, istanbul)
	got := NewFake(in).Now()
	if got.Location() != time.UTC {
		t.Fatalf("Now() location = %v, want UTC", got.Location())
	}
	if !got.Equal(in) {
		t.Fatalf("Now() = %v, want same instant as %v", got, in)
	}
}

func TestFake_advanceAndSet(t *testing.T) {
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	f := NewFake(start)
	f.Advance(24 * time.Hour)
	if want := start.Add(24 * time.Hour); !f.Now().Equal(want) {
		t.Fatalf("after Advance: %v, want %v", f.Now(), want)
	}
	f.Set(start)
	if !f.Now().Equal(start) {
		t.Fatalf("after Set: %v, want %v", f.Now(), start)
	}
}

func TestFake_concurrentUse(t *testing.T) {
	f := NewFake(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.Advance(time.Second)
			_ = f.Now()
			f.Set(f.Now())
		}()
	}
	wg.Wait()
}

// The only test in this package allowed to read the wall clock.
func TestReal_isCloseToWallClock(t *testing.T) {
	now := Real{}.Now()
	d := time.Since(now)
	if d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("Real.Now() is %v away from the wall clock", d)
	}
	if now.Location() != time.UTC {
		t.Fatal("Real.Now() must be UTC")
	}
}

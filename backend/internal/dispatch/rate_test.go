package dispatch

import (
	"context"
	"sync"
	"testing"
	"time"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

// stampSender records when each Send starts, per channel.
type stampSender struct {
	inner provider.Sender
	now   func() time.Time
	mu    sync.Mutex
	at    map[provider.Channel][]time.Time
}

func newStamp(inner provider.Sender, now func() time.Time) *stampSender {
	return &stampSender{inner: inner, now: now, at: map[provider.Channel][]time.Time{}}
}

func (s *stampSender) Send(ctx context.Context, m provider.Message) (provider.Result, error) {
	s.mu.Lock()
	s.at[m.Channel] = append(s.at[m.Channel], s.now())
	s.mu.Unlock()
	return s.inner.Send(ctx, m)
}

func (s *stampSender) times(ch provider.Channel) []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.at[ch]...)
}

// The strict proof: with a fake clock the limiter is exact, so no half-open
// one-second window holds more than 100 sends per channel, and the limiter is
// not slower than 100/s either.
func TestRate_FakeClockCeilingPerChannel(t *testing.T) {
	e := newEnv(t)
	const rows = 1000
	id := e.campaign(t, sms, 1, rows)
	e.addMessages(t, id, email, 1, rows)
	stamp := newStamp(provider.NewFake(), e.clk.Now)
	d := e.dispatcher(t, stamp, func(c *Config) { c.RatePerSec = 100 })

	for i := 0; i < rows; i++ {
		for _, ch := range Channels {
			if worked, err := d.RunOnce(context.Background(), ch); err != nil || !worked {
				t.Fatalf("%s #%d: worked=%v err=%v", ch, i, worked, err)
			}
		}
	}
	var all []time.Time
	for _, ch := range Channels {
		ts := stamp.times(ch)
		if len(ts) != rows {
			t.Fatalf("%s sent %d, want %d", ch, len(ts), rows)
		}
		if got := maxWindow(ts, time.Second); got > 100 {
			t.Errorf("%s: %d sends in one second, ceiling is 100", ch, got)
		}
		span := ts[len(ts)-1].Sub(ts[0]).Seconds()
		if rate := float64(rows-1) / span; rate < 99 || rate > 100.5 {
			t.Errorf("%s: %.2f msg/s over %.2fs of fake time, want about 100", ch, rate, span)
		}
		all = append(all, ts...)
	}
	if got := maxWindow(all, time.Second); got > 200 {
		t.Errorf("both channels together: %d in one second, want <= 200 (the limit is per channel)", got)
	}
}

// The measurement: real clock, real goroutines, real database. The upper bound
// is asserted with a small allowance for scheduler jitter (a send delayed by a
// few microseconds while the one 100 slots later is not); the numbers are
// logged for the README and are measurements, not guarantees. There is
// deliberately no lower bound: it would be flaky under -race or load.
func TestRate_RealTimeCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about 4 seconds")
	}
	e := newEnv(t)
	const rows = 350
	id := e.campaign(t, sms, 1, rows)
	e.addMessages(t, id, email, 1, rows)
	stamp := newStamp(provider.NewFake(), time.Now)
	d, err := New(queue.New(e.pool, clock.Real{}), stamp, clock.Real{}, Config{
		Workers: 8, RatePerSec: 100, Lease: time.Minute, SendTimeout: 2 * time.Second, IdlePoll: 20 * time.Millisecond,
		Policy:    Policy{MaxAttempts: 5, BackoffBase: time.Second, BackoffMax: 30 * time.Second},
		ReapEvery: time.Second, SweepEvery: 200 * time.Millisecond,
	}, func() float64 { return 0 }, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	waitFor(t, "all messages sent", func() bool {
		return e.scalar(t, `SELECT count(*) FROM messages WHERE status='sent'`) == "700"
	})
	cancel()
	<-done

	var all []time.Time
	for _, ch := range Channels {
		ts := stamp.times(ch)
		span := ts[len(ts)-1].Sub(ts[0]).Seconds()
		maxWin := maxWindow(ts, time.Second)
		t.Logf("MEASURED %s: %d messages in %.2fs = %.1f msg/s mean, max sends in any one-second window = %d", ch, len(ts), span, float64(len(ts)-1)/span, maxWin)
		if maxWin > 105 {
			t.Errorf("%s: %d sends in one second, allowance is 105 over the 100 ceiling", ch, maxWin)
		}
		all = append(all, ts...)
	}
	t.Logf("MEASURED combined sms+email: max sends in any one-second window = %d (two independent limiters)", maxWindow(all, time.Second))
}

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

// Channels is every channel the dispatcher serves.
var Channels = []provider.Channel{provider.ChannelSMS, provider.ChannelEmail}

// Config is the dispatcher's tuning. All values are validated by config.LoadDispatch.
type Config struct {
	Workers     int           // goroutines per channel
	RatePerSec  int           // tokens per second, per channel
	Lease       time.Duration // how long a claim is owned before the reaper may take it back
	SendTimeout time.Duration // deadline of one provider call
	IdlePoll    time.Duration // sleep after an empty claim
	Policy      Policy
	ReapEvery   time.Duration
	SweepEvery  time.Duration
	Log         *slog.Logger // nil discards
}

// Dispatcher claims queued messages, rate limits, sends and records results.
type Dispatcher struct {
	q        *queue.Queue
	sender   provider.Sender
	clk      clock.Clock
	cfg      Config
	jitter   func() float64
	sleep    Sleeper
	limiters map[provider.Channel]*Limiter
	stale    atomic.Int64
	log      *slog.Logger

	afterClaim func() // test seam: runs right after a claim commits
}

// New builds a Dispatcher. A nil sleep means RealSleep. The jitter source must
// be safe for concurrent use (see NewJitter).
func New(q *queue.Queue, s provider.Sender, clk clock.Clock, cfg Config, jitter func() float64, sleep Sleeper) (*Dispatcher, error) {
	if sleep == nil {
		sleep = RealSleep
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	d := &Dispatcher{q: q, sender: s, clk: clk, cfg: cfg, jitter: jitter, sleep: sleep, log: log, limiters: map[provider.Channel]*Limiter{}}
	for _, ch := range Channels {
		l, err := NewLimiter(clk, cfg.RatePerSec, sleep)
		if err != nil {
			return nil, fmt.Errorf("dispatch: %s limiter: %w", ch, err)
		}
		d.limiters[ch] = l
	}
	return d, nil
}

// LimiterStats is the process-local view of one channel's limiter.
type LimiterStats struct {
	Waits int64
	Total time.Duration
}

// Stats are the counters only this process knows; everything else is derived
// from the database (ADR-0007 D8).
type Stats struct {
	StaleResults int64
	Limiters     map[provider.Channel]LimiterStats
}

// Stats returns a snapshot.
func (d *Dispatcher) Stats() Stats {
	s := Stats{StaleResults: d.stale.Load(), Limiters: map[provider.Channel]LimiterStats{}}
	for ch, l := range d.limiters {
		n, total := l.Stats()
		s.Limiters[ch] = LimiterStats{Waits: n, Total: total}
	}
	return s
}

const recordTimeout = 10 * time.Second

// RunOnce is one deterministic worker step for ch: claim one message, re-check
// consent, take a rate-limit token, send immediately, record the outcome. It
// reports whether a message was claimed. The order matters: the token is taken
// right before Send so no database round trip sits between a slot and its
// send (actual send times stay on the slots), and an empty claim or a consent
// skip burns no token.
//
// The provider call and the result write use contexts detached from ctx: a
// shutdown must not abort a send whose outcome would then be lost. Only the
// wait for a token honours ctx, and then the message is released unsent.
func (d *Dispatcher) RunOnce(ctx context.Context, ch provider.Channel) (worked bool, err error) {
	detached := context.WithoutCancel(ctx)
	// Claim and Consent run detached: a shutdown arriving mid-statement must not
	// leave a committed claim nobody holds (it would wait out the lease and then
	// be recorded as an ambiguous send that never happened). The worker loop
	// checks ctx before every step, so no new claim starts after a shutdown.
	cctx, ccancel := context.WithTimeout(detached, recordTimeout)
	defer ccancel()
	claimed, err := d.q.Claim(cctx, ch, 1, d.cfg.Lease)
	if err != nil || len(claimed) == 0 {
		return false, err
	}
	c := claimed[0]
	if d.afterClaim != nil {
		d.afterClaim()
	}

	granted, err := d.q.Consent(cctx, c.UserID, ch)
	if err != nil {
		if _, rerr := d.q.Release(cctx, c); rerr != nil {
			return true, errors.Join(err, rerr) // the lease reaper returns the message
		}
		return true, err
	}
	if !granted {
		return true, d.record(detached, c, queue.Result{Status: queue.StatusSkipped, Outcome: "skipped", Error: "consent revoked before send"})
	}

	if err := d.limiters[ch].Wait(ctx); err != nil {
		rctx, cancel := context.WithTimeout(detached, recordTimeout)
		defer cancel()
		if _, rerr := d.q.Release(rctx, c); rerr != nil {
			return true, rerr
		}
		return true, nil
	}

	sctx, cancel := context.WithTimeout(detached, d.cfg.SendTimeout)
	started := time.Now()
	res, sendErr := d.sender.Send(sctx, provider.Message{Channel: ch, To: c.To, Subject: c.Subject, Body: c.Body, IdempotencyKey: c.Key})
	cancel()
	latency := time.Since(started)

	dec := decide(sendErr, c.Attempts-c.AttemptBase, d.cfg.Policy, d.jitter)
	if dec.Abandon {
		return true, nil
	}
	r := queue.Result{
		Status: dec.Status, Outcome: dec.Outcome, Error: dec.Error, HTTPStatus: dec.HTTPStatus,
		ProviderID: res.ProviderMessageID, Latency: latency,
	}
	if dec.Status == queue.StatusQueued {
		r.NextAt = d.clk.Now().Add(dec.Wait)
	}
	if sendErr == nil {
		r.HTTPStatus = 200
		if res.Replayed {
			r.Outcome = "replayed"
		}
	}
	return true, d.record(detached, c, r)
}

func (d *Dispatcher) record(detached context.Context, c queue.Claimed, r queue.Result) error {
	ctx, cancel := context.WithTimeout(detached, recordTimeout)
	defer cancel()
	applied, err := d.q.Record(ctx, c, r)
	if err != nil {
		return err
	}
	if !applied {
		d.stale.Add(1)
		d.log.Warn("stale result dropped: the lease was reclaimed", "message", c.ID, "attempt", c.Attempts)
	}
	return nil
}

// Run serves every channel until ctx is cancelled: Workers goroutines per
// channel on that channel's shared limiter, a lease reaper and a completion
// sweep. Cancelling ctx stops new claims; sends already in flight finish and
// are recorded before Run returns (their contexts are detached, see RunOnce).
// The caller bounds the wait; whatever is still unfinished when the process
// exits is recovered by the lease reaper of the next process.
func (d *Dispatcher) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for _, ch := range Channels {
		for i := 0; i < d.cfg.Workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				d.work(ctx, ch)
			}()
		}
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		d.every(ctx, d.cfg.ReapEvery, func() {
			requeued, failed, err := d.q.Reap(ctx, d.cfg.Policy.MaxAttempts)
			if err != nil && ctx.Err() == nil {
				d.log.Error("lease reaper failed", "err", err)
			}
			if requeued+failed > 0 {
				d.log.Warn("reclaimed expired leases", "requeued", requeued, "failed", failed)
			}
		})
	}()
	go func() {
		defer wg.Done()
		d.every(ctx, d.cfg.SweepEvery, func() {
			done, err := d.q.Sweep(ctx)
			if err != nil && ctx.Err() == nil {
				d.log.Error("completion sweep failed", "err", err)
			}
			for _, id := range done {
				d.log.Info("campaign completed", "campaign", id)
			}
			// Finishes a cancel whose process died between committing the status
			// and skipping the rows (ADR-0012). Idempotent.
			skipped, err := d.q.SkipCancelled(ctx)
			if err != nil && ctx.Err() == nil {
				d.log.Error("skipping cancelled messages failed", "err", err)
			}
			if skipped > 0 {
				d.log.Info("skipped queued messages of cancelled campaigns", "messages", skipped)
			}
		})
	}()
	wg.Wait()
	return nil
}

// work is one worker's loop. It always idles on real time, whatever clock the
// limiter uses, so a fake clock cannot turn the poll into a busy loop.
func (d *Dispatcher) work(ctx context.Context, ch provider.Channel) {
	for ctx.Err() == nil {
		worked, err := d.RunOnce(ctx, ch)
		if err != nil && ctx.Err() == nil {
			d.log.Error("worker step failed", "channel", ch, "err", err)
		}
		if !worked || err != nil {
			_ = RealSleep(ctx, d.cfg.IdlePoll)
		}
	}
}

func (d *Dispatcher) every(ctx context.Context, period time.Duration, f func()) {
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

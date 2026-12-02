package dispatch

import (
	"context"
	"fmt"
	"io"
	"log/slog"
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
	claimed, err := d.q.Claim(ctx, ch, 1, d.cfg.Lease)
	if err != nil || len(claimed) == 0 {
		return false, err
	}
	c := claimed[0]
	detached := context.WithoutCancel(ctx)

	granted, err := d.q.Consent(ctx, c.UserID, ch)
	if err != nil {
		return true, err // the lease reaper returns the message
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

	dec := decide(sendErr, c.Attempts, d.cfg.Policy, d.jitter)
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

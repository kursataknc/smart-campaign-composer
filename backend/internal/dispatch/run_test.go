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

// gateSender lets sends start, counts them, and holds them until opened.
type gateSender struct {
	inner   provider.Sender
	open    chan struct{}
	started chan struct{}
	mu      sync.Mutex
	n       int
}

func newGate(inner provider.Sender) *gateSender {
	return &gateSender{inner: inner, open: make(chan struct{}), started: make(chan struct{}, 1000)}
}

func (g *gateSender) Send(ctx context.Context, m provider.Message) (provider.Result, error) {
	g.mu.Lock()
	g.n++
	g.mu.Unlock()
	g.started <- struct{}{}
	<-g.open
	return g.inner.Send(ctx, m)
}

// runEnv is an env whose dispatcher uses the real clock (rows are due "now").
func (e *env) realDispatcher(t *testing.T, s provider.Sender, mod ...func(*Config)) *Dispatcher {
	t.Helper()
	cfg := e.config()
	cfg.RatePerSec = 5000
	for _, m := range mod {
		m(&cfg)
	}
	d, err := New(queue.New(e.pool, clock.Real{}), s, clock.Real{}, cfg, func() float64 { return 0 }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRun_EndToEndApprovedToSendingToCompleted(t *testing.T) {
	e := newEnv(t)
	id := e.campaign(t, sms, 1, 20)
	e.addMessages(t, id, email, 1, 20)
	fake := provider.NewFake()
	gate := newGate(fake)
	d := e.realDispatcher(t, gate)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	<-gate.started // the first send is in flight
	if s := e.scalar(t, `SELECT status FROM campaigns WHERE id=$1::uuid`, id); s != "sending" {
		t.Errorf("status while sending = %s, want sending", s)
	}
	close(gate.open)
	waitFor(t, "campaign completed", func() bool {
		return e.scalar(t, `SELECT status FROM campaigns WHERE id=$1::uuid`, id) == "completed"
	})
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE status='sent'`); n != "40" {
		t.Errorf("sent = %s, want 40", n)
	}
	if len(fake.Accepted()) != 40 {
		t.Errorf("provider records = %d", len(fake.Accepted()))
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRun_EmptyCampaignCompletesWithoutAnyMessage(t *testing.T) {
	e := newEnv(t)
	var id string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO campaigns (brief, status) VALUES ('empty', 'approved') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	d := e.realDispatcher(t, provider.NewFake())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	waitFor(t, "empty campaign completed", func() bool {
		return e.scalar(t, `SELECT status FROM campaigns WHERE id=$1::uuid`, id) == "completed"
	})
	cancel()
	<-done
}

func TestRun_ShutdownStopsClaimingAndWaitsForInflightSends(t *testing.T) {
	e := newEnv(t)
	e.campaign(t, sms, 1, 50)
	gate := newGate(provider.NewFake())
	d := e.realDispatcher(t, gate, func(c *Config) { c.Workers = 2 })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-gate.started
	<-gate.started // both workers are inside Send
	cancel()       // shutdown begins

	select {
	case <-done:
		t.Fatal("Run returned while sends were still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(gate.open)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(t, `SELECT count(*) FROM messages WHERE status='sending'`); n != "0" {
		t.Errorf("%s messages left sending: in-flight results were not recorded", n)
	}
	sent := e.scalar(t, `SELECT count(*) FROM messages WHERE status='sent'`)
	queued := e.scalar(t, `SELECT count(*) FROM messages WHERE status='queued'`)
	if sent != "2" || queued != "48" {
		t.Errorf("sent=%s queued=%s, want 2 and 48 (no new claims after the shutdown began)", sent, queued)
	}
}

package config

import (
	"fmt"
	"net/url"
	"time"
)

// Role selects what a server process runs.
type Role string

const (
	RoleAPI    Role = "api"    // HTTP API, SSE and /metrics only
	RoleWorker Role = "worker" // dispatcher plus /healthz and /metrics
	RoleAll    Role = "all"    // both (default)
)

// ParseRole accepts api, worker or all; empty means all.
func ParseRole(s string) (Role, error) {
	switch Role(s) {
	case RoleAPI, RoleWorker, RoleAll:
		return Role(s), nil
	case "":
		return RoleAll, nil
	}
	return "", fmt.Errorf("config: role must be api, worker or all, got %q", s)
}

func (r Role) RunsAPI() bool    { return r == RoleAPI || r == RoleAll }
func (r Role) RunsWorker() bool { return r == RoleWorker || r == RoleAll }

// Dispatch is the sending configuration. Every variable is validated here, once.
type Dispatch struct {
	ProviderURL       string // MOCK_PROVIDER_URL; required only when the role runs the worker
	RatePerSec        int    // RATE_LIMIT_PER_SEC, per channel
	MaxAttempts       int    // MAX_ATTEMPTS, total Send calls per message
	WorkersPerChannel int    // WORKERS_PER_CHANNEL
	Lease             time.Duration
	SendTimeout       time.Duration
	BackoffBase       time.Duration
	BackoffMax        time.Duration
	IdlePoll          time.Duration
	ShutdownGrace     time.Duration
	EventsInterval    time.Duration
	JitterSeed        int64 // 0 means seed from the clock
}

// recordAllowance is the time the dispatcher may spend writing a result; it
// matches dispatch's recordTimeout.
const (
	recordAllowance = 10 * time.Second
	leaseMargin     = 5 * time.Second
)

// LoadDispatch reads the dispatch variables. Defaults: 100 msg/s, 5 attempts,
// 8 workers per channel, 60 s lease, 10 s send timeout, backoff 500 ms up to
// 60 s, 200 ms idle poll, 15 s shutdown grace, 500 ms events poll. Every error
// names the variable.
func LoadDispatch(role Role) (Dispatch, error) {
	d := Dispatch{}
	var err error
	ints := []struct {
		name   string
		def    int64
		lo, hi int64
		set    func(int64)
	}{
		{"RATE_LIMIT_PER_SEC", 100, 1, 10000, func(v int64) { d.RatePerSec = int(v) }},
		{"MAX_ATTEMPTS", 5, 1, 20, func(v int64) { d.MaxAttempts = int(v) }},
		{"WORKERS_PER_CHANNEL", 8, 1, 64, func(v int64) { d.WorkersPerChannel = int(v) }},
		{"LEASE_SECONDS", 60, 1, 3600, func(v int64) { d.Lease = time.Duration(v) * time.Second }},
		{"SEND_TIMEOUT_SECONDS", 10, 1, 300, func(v int64) { d.SendTimeout = time.Duration(v) * time.Second }},
		{"BACKOFF_BASE_MS", 500, 1, 60000, func(v int64) { d.BackoffBase = time.Duration(v) * time.Millisecond }},
		{"BACKOFF_MAX_SECONDS", 60, 1, 300, func(v int64) { d.BackoffMax = time.Duration(v) * time.Second }},
		{"IDLE_POLL_MS", 200, 10, 10000, func(v int64) { d.IdlePoll = time.Duration(v) * time.Millisecond }},
		{"SHUTDOWN_GRACE_SECONDS", 15, 1, 300, func(v int64) { d.ShutdownGrace = time.Duration(v) * time.Second }},
		{"EVENTS_INTERVAL_MS", 500, 50, 60000, func(v int64) { d.EventsInterval = time.Duration(v) * time.Millisecond }},
	}
	for _, i := range ints {
		v, err := envInt64(i.name, i.def)
		if err != nil {
			return Dispatch{}, err
		}
		if v < i.lo || v > i.hi {
			return Dispatch{}, fmt.Errorf("config: %s must be between %d and %d, got %d", i.name, i.lo, i.hi, v)
		}
		i.set(v)
	}
	if d.JitterSeed, err = envInt64("JITTER_SEED", 0); err != nil {
		return Dispatch{}, err
	}
	// A worker holds its lease through the token wait (up to workers/rate), the
	// send and the result write; a lease shorter than that is reaped while the
	// first worker is still going, which burns an attempt and logs a stale result.
	tokenWait := time.Duration((int64(d.WorkersPerChannel)+int64(d.RatePerSec)-1)/int64(d.RatePerSec)) * time.Second
	if need := tokenWait + d.SendTimeout + recordAllowance + leaseMargin; d.Lease < need {
		return Dispatch{}, fmt.Errorf("config: LEASE_SECONDS (%s) must be at least %s: the token wait (WORKERS_PER_CHANNEL/RATE_LIMIT_PER_SEC, %s) + SEND_TIMEOUT_SECONDS (%s) + %s for the result write + %s margin", d.Lease, need, tokenWait, d.SendTimeout, recordAllowance, leaseMargin)
	}
	if d.BackoffMax < d.BackoffBase {
		return Dispatch{}, fmt.Errorf("config: BACKOFF_MAX_SECONDS (%s) must not be below BACKOFF_BASE_MS (%s)", d.BackoffMax, d.BackoffBase)
	}
	if role.RunsWorker() {
		d.ProviderURL = envString("MOCK_PROVIDER_URL", "")
		if err := checkProviderURL(d.ProviderURL); err != nil {
			return Dispatch{}, err
		}
	}
	return d, nil
}

// checkProviderURL rejects what the HTTP sender would otherwise turn into a
// transient error on every message (ADR-0003 known limit).
func checkProviderURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("config: MOCK_PROVIDER_URL is required (e.g. http://mockprovider:9090)")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("config: MOCK_PROVIDER_URL must be an absolute http or https URL with a host, got %q", raw)
	}
	return nil
}

// PoolSize is the total database pool for a process: one connection per worker
// (workersPerChannel for each of the two channels) plus 8 for the reaper, the
// completion sweep, HTTP handlers, SSE pollers and metrics; never below 10.
func PoolSize(workersPerChannel int) int {
	n := 2*workersPerChannel + 8
	if n < 10 {
		return 10
	}
	return n
}

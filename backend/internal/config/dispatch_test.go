package config

import (
	"strings"
	"testing"
	"time"
)

var dispatchVars = []string{"MOCK_PROVIDER_URL", "RATE_LIMIT_PER_SEC", "MAX_ATTEMPTS", "WORKERS_PER_CHANNEL", "LEASE_SECONDS",
	"SEND_TIMEOUT_SECONDS", "BACKOFF_BASE_MS", "BACKOFF_MAX_SECONDS", "IDLE_POLL_MS", "SHUTDOWN_GRACE_SECONDS", "JITTER_SEED", "EVENTS_INTERVAL_MS"}

func clearDispatchEnv(t *testing.T) {
	t.Helper()
	for _, v := range dispatchVars {
		t.Setenv(v, "")
	}
}

func TestLoadDispatch_Defaults(t *testing.T) {
	clearDispatchEnv(t)
	t.Setenv("MOCK_PROVIDER_URL", "http://mockprovider:9090")
	d, err := LoadDispatch(RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	want := Dispatch{ProviderURL: "http://mockprovider:9090", RatePerSec: 100, MaxAttempts: 5, WorkersPerChannel: 8,
		Lease: 60 * time.Second, SendTimeout: 10 * time.Second, BackoffBase: 500 * time.Millisecond, BackoffMax: 60 * time.Second,
		IdlePoll: 200 * time.Millisecond, ShutdownGrace: 15 * time.Second, EventsInterval: 500 * time.Millisecond}
	if d != want {
		t.Errorf("defaults = %+v\nwant      %+v", d, want)
	}
}

func TestLoadDispatch_RejectsBadValuesNamingTheVariable(t *testing.T) {
	cases := []struct{ name, value string }{
		{"RATE_LIMIT_PER_SEC", "0"}, {"RATE_LIMIT_PER_SEC", "10001"}, {"RATE_LIMIT_PER_SEC", "fast"},
		{"MAX_ATTEMPTS", "0"}, {"MAX_ATTEMPTS", "21"},
		{"WORKERS_PER_CHANNEL", "0"}, {"WORKERS_PER_CHANNEL", "65"},
		{"LEASE_SECONDS", "0"}, {"LEASE_SECONDS", "3601"},
		{"SEND_TIMEOUT_SECONDS", "0"}, {"SEND_TIMEOUT_SECONDS", "301"},
		{"BACKOFF_BASE_MS", "0"}, {"BACKOFF_BASE_MS", "60001"},
		{"BACKOFF_MAX_SECONDS", "0"}, {"BACKOFF_MAX_SECONDS", "301"},
		{"IDLE_POLL_MS", "9"}, {"SHUTDOWN_GRACE_SECONDS", "0"}, {"EVENTS_INTERVAL_MS", "49"},
		{"JITTER_SEED", "x"},
	}
	for _, c := range cases {
		clearDispatchEnv(t)
		t.Setenv("MOCK_PROVIDER_URL", "http://p:1")
		t.Setenv(c.name, c.value)
		if _, err := LoadDispatch(RoleAll); err == nil || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s=%s: err = %v, want one naming the variable", c.name, c.value, err)
		}
	}
}

// Review finding 3: a worker holds its lease through the token wait, the send
// and the result write.
func TestLoadDispatch_LeaseMustOutliveWaitSendAndRecord(t *testing.T) {
	clearDispatchEnv(t)
	t.Setenv("MOCK_PROVIDER_URL", "http://p:1")
	t.Setenv("SEND_TIMEOUT_SECONDS", "30")
	t.Setenv("LEASE_SECONDS", "44") // 30 send + 10 record + 1 token wait + 5 margin = 46? wait is ceil(8/100)=1 -> needs 46
	if _, err := LoadDispatch(RoleAll); err == nil || !strings.Contains(err.Error(), "LEASE_SECONDS") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("LEASE_SECONDS", "46")
	if _, err := LoadDispatch(RoleAll); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDispatch_LeaseMustOutliveTheTokenWaitOfASlowLimiter(t *testing.T) {
	clearDispatchEnv(t)
	t.Setenv("MOCK_PROVIDER_URL", "http://p:1")
	t.Setenv("RATE_LIMIT_PER_SEC", "1")
	t.Setenv("WORKERS_PER_CHANNEL", "64") // up to 64 s waiting for a token, default lease 60 s
	err := func() error { _, err := LoadDispatch(RoleAll); return err }()
	if err == nil || !strings.Contains(err.Error(), "LEASE_SECONDS") || !strings.Contains(err.Error(), "WORKERS_PER_CHANNEL") {
		t.Fatalf("err = %v, want one naming LEASE_SECONDS and WORKERS_PER_CHANNEL", err)
	}
}

func TestLoadDispatch_BackoffMaxNotBelowBase(t *testing.T) {
	clearDispatchEnv(t)
	t.Setenv("MOCK_PROVIDER_URL", "http://p:1")
	t.Setenv("BACKOFF_BASE_MS", "5000")
	t.Setenv("BACKOFF_MAX_SECONDS", "2")
	if _, err := LoadDispatch(RoleAll); err == nil || !strings.Contains(err.Error(), "BACKOFF_MAX_SECONDS") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadDispatch_ProviderURLRules(t *testing.T) {
	for _, bad := range []string{"", "mockprovider:9090", "/relative", "ftp://x:21", "http://", "http://host with space"} {
		clearDispatchEnv(t)
		t.Setenv("MOCK_PROVIDER_URL", bad)
		for _, role := range []Role{RoleWorker, RoleAll} {
			if _, err := LoadDispatch(role); err == nil || !strings.Contains(err.Error(), "MOCK_PROVIDER_URL") {
				t.Errorf("role %s, url %q: err = %v, want one naming MOCK_PROVIDER_URL", role, bad, err)
			}
		}
	}
	clearDispatchEnv(t)
	t.Setenv("MOCK_PROVIDER_URL", "https://provider.example/api")
	if _, err := LoadDispatch(RoleWorker); err != nil {
		t.Errorf("valid https url: %v", err)
	}
}

func TestLoadDispatch_APIRoleDoesNotNeedProviderURL(t *testing.T) {
	clearDispatchEnv(t)
	if _, err := LoadDispatch(RoleAPI); err != nil {
		t.Fatalf("api role without MOCK_PROVIDER_URL: %v", err)
	}
}

func TestParseRole(t *testing.T) {
	for in, want := range map[string]Role{"api": RoleAPI, "worker": RoleWorker, "all": RoleAll, "": RoleAll} {
		if got, err := ParseRole(in); err != nil || got != want {
			t.Errorf("ParseRole(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseRole("both"); err == nil || !strings.Contains(err.Error(), "api, worker or all") {
		t.Errorf("err = %v", err)
	}
	if !RoleAll.RunsAPI() || !RoleAll.RunsWorker() || RoleAPI.RunsWorker() || RoleWorker.RunsAPI() {
		t.Error("role capabilities are wrong")
	}
}

// The argument is workers PER CHANNEL, the result is the TOTAL pool: two
// channels of workers (one connection each) plus 8 for the reaper, sweep, HTTP,
// SSE pollers and metrics, never below 10.
func TestPoolSize(t *testing.T) {
	for in, want := range map[int]int{1: 10, 8: 24, 64: 136} {
		if got := PoolSize(in); got != want {
			t.Errorf("PoolSize(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestEffectiveModel_MockReportsTheDemoModel(t *testing.T) {
	if got := (LLM{Mode: "mock", Model: "claude-sonnet-5-5"}).EffectiveModel(); got != "demo" {
		t.Errorf("mock mode model = %q, want demo", got)
	}
	if got := (LLM{Mode: "anthropic", Model: "claude-sonnet-5-5"}).EffectiveModel(); got != "claude-sonnet-5-5" {
		t.Errorf("anthropic mode model = %q", got)
	}
}

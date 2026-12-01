package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"smartcampaign/internal/provider/mockserver"
)

// Upper bounds keep the multiplication to time.Duration far from int64
// overflow (a huge value would wrap to a negative duration and silently turn
// delay faults into instant responses) and are generous for a test double.
const (
	maxDelayMS           = 3_600_000 // one hour
	maxRetryAfterSeconds = 3_600     // one hour
)

// MockProvider is the configuration of cmd/mockprovider. It needs no database.
type MockProvider struct {
	Addr string
	Seed int64
	// Fault probabilities per fresh attempt (see mockserver.Rates).
	RateLimit, ServerError, Delay float64
	DelayDuration                 time.Duration // how long a delay fault holds the response
	RetryAfter                    time.Duration // advertised on injected 429s
}

// LoadMockProvider reads the MOCK_* environment variables. Defaults: address
// :9090, seed 1, rates 0.03 / 0.05 / 0.05, delay 3000 ms, Retry-After 1 s.
func LoadMockProvider() (MockProvider, error) {
	cfg := MockProvider{
		Addr:          envString("MOCK_PROVIDER_ADDR", ":9090"),
		RateLimit:     0.03,
		ServerError:   0.05,
		Delay:         0.05,
		DelayDuration: 3000 * time.Millisecond,
		RetryAfter:    time.Second,
	}
	var err error
	if cfg.Seed, err = envInt64("MOCK_SEED", 1); err != nil {
		return MockProvider{}, err
	}
	for _, r := range []struct {
		name string
		dst  *float64
	}{
		{"MOCK_RATE_LIMIT_RATE", &cfg.RateLimit},
		{"MOCK_SERVER_ERROR_RATE", &cfg.ServerError},
		{"MOCK_DELAY_RATE", &cfg.Delay},
	} {
		if v := os.Getenv(r.name); v != "" {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return MockProvider{}, fmt.Errorf("config: %s must be a number, got %q", r.name, v)
			}
			*r.dst = f
		}
	}
	// The bounds and the sum rule live in mockserver.Rates.Validate only.
	rates := mockserver.Rates{RateLimit: cfg.RateLimit, ServerError: cfg.ServerError, Delay: cfg.Delay}
	if err := rates.Validate(); err != nil {
		var re *mockserver.RatesError
		if errors.As(err, &re) {
			return MockProvider{}, fmt.Errorf("config: %s: %w", ratesEnvNames(re.Field), err)
		}
		return MockProvider{}, fmt.Errorf("config: %w", err)
	}
	ms, err := envInt64("MOCK_DELAY_MS", 3000)
	if err != nil {
		return MockProvider{}, err
	}
	if ms <= 0 || ms > maxDelayMS {
		return MockProvider{}, fmt.Errorf("config: MOCK_DELAY_MS must be between 1 and %d, got %d", maxDelayMS, ms)
	}
	cfg.DelayDuration = time.Duration(ms) * time.Millisecond
	secs, err := envInt64("MOCK_RETRY_AFTER_SECONDS", 1)
	if err != nil {
		return MockProvider{}, err
	}
	if secs <= 0 || secs > maxRetryAfterSeconds {
		return MockProvider{}, fmt.Errorf("config: MOCK_RETRY_AFTER_SECONDS must be between 1 and %d, got %d", maxRetryAfterSeconds, secs)
	}
	cfg.RetryAfter = time.Duration(secs) * time.Second
	return cfg, nil
}

// ratesEnvNames maps a mockserver.RatesError field to the setting(s) behind it.
func ratesEnvNames(field string) string {
	switch field {
	case "rate_limit":
		return "MOCK_RATE_LIMIT_RATE"
	case "server_error":
		return "MOCK_SERVER_ERROR_RATE"
	case "delay":
		return "MOCK_DELAY_RATE"
	}
	return "MOCK_RATE_LIMIT_RATE + MOCK_SERVER_ERROR_RATE + MOCK_DELAY_RATE"
}

func envString(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envInt64(name string, def int64) (int64, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer, got %q", name, v)
	}
	return n, nil
}

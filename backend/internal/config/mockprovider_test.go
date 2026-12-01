package config

import (
	"strings"
	"testing"
	"time"
)

var mockEnv = []string{
	"MOCK_PROVIDER_ADDR", "MOCK_SEED", "MOCK_RATE_LIMIT_RATE", "MOCK_SERVER_ERROR_RATE",
	"MOCK_DELAY_RATE", "MOCK_DELAY_MS", "MOCK_RETRY_AFTER_SECONDS",
}

// clearMockEnv makes the test independent of the developer's shell and .env.
func clearMockEnv(t *testing.T) {
	t.Helper()
	for _, k := range mockEnv {
		t.Setenv(k, "")
	}
}

func TestLoadMockProvider_defaults(t *testing.T) {
	clearMockEnv(t)
	got, err := LoadMockProvider()
	if err != nil {
		t.Fatal(err)
	}
	want := MockProvider{
		Addr: ":9090", Seed: 1,
		RateLimit: 0.03, ServerError: 0.05, Delay: 0.05,
		DelayDuration: 3000 * time.Millisecond, RetryAfter: time.Second,
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadMockProvider_overrides(t *testing.T) {
	clearMockEnv(t)
	t.Setenv("MOCK_PROVIDER_ADDR", "127.0.0.1:7000")
	t.Setenv("MOCK_SEED", "-12")
	t.Setenv("MOCK_RATE_LIMIT_RATE", "0.2")
	t.Setenv("MOCK_SERVER_ERROR_RATE", "0.1")
	t.Setenv("MOCK_DELAY_RATE", "0")
	t.Setenv("MOCK_DELAY_MS", "150")
	t.Setenv("MOCK_RETRY_AFTER_SECONDS", "7")
	got, err := LoadMockProvider()
	if err != nil {
		t.Fatal(err)
	}
	want := MockProvider{
		Addr: "127.0.0.1:7000", Seed: -12,
		RateLimit: 0.2, ServerError: 0.1, Delay: 0,
		DelayDuration: 150 * time.Millisecond, RetryAfter: 7 * time.Second,
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadMockProvider_rejectsBadValues(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string // every one must appear in the error
	}{
		{"rate not a number", map[string]string{"MOCK_RATE_LIMIT_RATE": "abc"}, []string{"MOCK_RATE_LIMIT_RATE"}},
		{"rate above one", map[string]string{"MOCK_SERVER_ERROR_RATE": "1.5"}, []string{"MOCK_SERVER_ERROR_RATE"}},
		{"rate negative", map[string]string{"MOCK_DELAY_RATE": "-0.1"}, []string{"MOCK_DELAY_RATE"}},
		{"rate NaN", map[string]string{"MOCK_DELAY_RATE": "NaN"}, []string{"MOCK_DELAY_RATE"}},
		{"sum above one", map[string]string{"MOCK_RATE_LIMIT_RATE": "0.5", "MOCK_SERVER_ERROR_RATE": "0.4", "MOCK_DELAY_RATE": "0.3"},
			[]string{"MOCK_RATE_LIMIT_RATE", "MOCK_SERVER_ERROR_RATE", "MOCK_DELAY_RATE"}},
		{"delay zero", map[string]string{"MOCK_DELAY_MS": "0"}, []string{"MOCK_DELAY_MS"}},
		{"delay not a number", map[string]string{"MOCK_DELAY_MS": "fast"}, []string{"MOCK_DELAY_MS"}},
		{"retry after zero", map[string]string{"MOCK_RETRY_AFTER_SECONDS": "0"}, []string{"MOCK_RETRY_AFTER_SECONDS"}},
		{"seed not a number", map[string]string{"MOCK_SEED": "x"}, []string{"MOCK_SEED"}},
		{"delay overflows to negative", map[string]string{"MOCK_DELAY_MS": "9223372036854775807"}, []string{"MOCK_DELAY_MS"}},
		{"delay overflows far into the past", map[string]string{"MOCK_DELAY_MS": "9300000000000"}, []string{"MOCK_DELAY_MS"}},
		{"delay above one hour", map[string]string{"MOCK_DELAY_MS": "3600001"}, []string{"MOCK_DELAY_MS"}},
		{"retry after overflows to negative", map[string]string{"MOCK_RETRY_AFTER_SECONDS": "9223372036854775807"}, []string{"MOCK_RETRY_AFTER_SECONDS"}},
		{"retry after above one hour", map[string]string{"MOCK_RETRY_AFTER_SECONDS": "3601"}, []string{"MOCK_RETRY_AFTER_SECONDS"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMockEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := LoadMockProvider()
			if err == nil {
				t.Fatal("want error")
			}
			for _, name := range tt.want {
				if !strings.Contains(err.Error(), name) {
					t.Fatalf("error %q does not name %s", err, name)
				}
			}
		})
	}
}

func TestLoadMockProvider_noDatabaseURLNeeded(t *testing.T) {
	clearMockEnv(t)
	t.Setenv("DATABASE_URL", "")
	if _, err := LoadMockProvider(); err != nil {
		t.Fatalf("mock provider must not need DATABASE_URL: %v", err)
	}
}

func TestLoadMockProvider_acceptsUpperBounds(t *testing.T) {
	clearMockEnv(t)
	t.Setenv("MOCK_DELAY_MS", "3600000")
	t.Setenv("MOCK_RETRY_AFTER_SECONDS", "3600")
	got, err := LoadMockProvider()
	if err != nil {
		t.Fatal(err)
	}
	if got.DelayDuration != time.Hour || got.RetryAfter != time.Hour {
		t.Fatalf("got %v and %v", got.DelayDuration, got.RetryAfter)
	}
}

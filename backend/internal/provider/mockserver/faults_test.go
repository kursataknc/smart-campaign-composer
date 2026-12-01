package mockserver

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"testing"
)

func keys(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("key-%d", i)
	}
	return out
}

func TestDecide_deterministic(t *testing.T) {
	r := Rates{RateLimit: 0.2, ServerError: 0.2, Delay: 0.2}
	want := Decide(42, r, "abc", 3)
	for i := 0; i < 100; i++ {
		if got := Decide(42, r, "abc", 3); got != want {
			t.Fatalf("repeat %d: %+v != %+v", i, got, want)
		}
	}
}

func TestDecide_varyBySeedKeyAttempt(t *testing.T) {
	r := Rates{ServerError: 0.5}
	differs := func(f func(k string) (Fault, Fault)) bool {
		for _, k := range keys(200) {
			a, b := f(k)
			if a != b {
				return true
			}
		}
		return false
	}
	if !differs(func(k string) (Fault, Fault) { return Decide(1, r, k, 1), Decide(2, r, k, 1) }) {
		t.Error("seed does not influence outcomes")
	}
	if !differs(func(k string) (Fault, Fault) { return Decide(1, r, k, 1), Decide(1, r, k, 2) }) {
		t.Error("attempt does not influence outcomes")
	}
}

func TestDecide_zeroRatesNeverFault(t *testing.T) {
	for _, k := range keys(10000) {
		if f := Decide(7, Rates{}, k, 1); f.Kind != FaultNone || f.Status != 0 {
			t.Fatalf("key %s: %+v", k, f)
		}
	}
}

func TestDecide_distributionMatchesRates(t *testing.T) {
	r := Rates{RateLimit: 0.10, ServerError: 0.15, Delay: 0.05}
	const n = 10000
	counts := map[FaultKind]int{}
	for _, k := range keys(n) {
		counts[Decide(99, r, k, 1).Kind]++
	}
	check := func(kind FaultKind, want float64) {
		got := float64(counts[kind]) / n
		if math.Abs(got-want) > 0.02 {
			t.Errorf("kind %d: share %.3f, want %.2f +/- 0.02", kind, got, want)
		}
	}
	check(FaultRateLimit, 0.10)
	check(FaultServerError, 0.15)
	check(FaultDelay, 0.05)
	check(FaultNone, 0.70)
}

func TestDecide_statuses(t *testing.T) {
	seen := map[int]int{}
	for _, k := range keys(2000) {
		f := Decide(5, Rates{ServerError: 1}, k, 1)
		if f.Kind != FaultServerError {
			t.Fatalf("rate 1 must always fault, got %+v", f)
		}
		seen[f.Status]++
	}
	for _, s := range []int{500, 502, 503} {
		if seen[s] == 0 {
			t.Errorf("status %d never produced: %v", s, seen)
		}
	}
	if len(seen) != 3 {
		t.Errorf("unexpected statuses: %v", seen)
	}
	if f := Decide(5, Rates{RateLimit: 1}, "x", 1); f.Kind != FaultRateLimit || f.Status != 429 {
		t.Errorf("rate limit fault: %+v", f)
	}
}

func TestRatesValidate(t *testing.T) {
	tests := []struct {
		name      string
		r         Rates
		wantField string // "" means valid
	}{
		{"zero", Rates{}, ""},
		{"sum exactly one", Rates{RateLimit: 0.5, ServerError: 0.25, Delay: 0.25}, ""},
		{"negative rate limit", Rates{RateLimit: -0.1}, "rate_limit"},
		{"server error above one", Rates{ServerError: 1.1}, "server_error"},
		{"delay NaN", Rates{Delay: math.NaN()}, "delay"},
		{"sum above one", Rates{RateLimit: 0.5, ServerError: 0.3, Delay: 0.21}, "sum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.r.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			var re *RatesError
			if !errors.As(err, &re) || re.Field != tt.wantField {
				t.Fatalf("want RatesError{%s}, got %v", tt.wantField, err)
			}
		})
	}
}

func TestDrawInput_noCollisions(t *testing.T) {
	type in struct {
		seed    int64
		key     string
		attempt int
	}
	cases := []in{
		{1, "a|1", 2}, {1, "a", 12}, {1, "a|", 12}, {1, "a1", 2}, {1, "a", 1},
		{1, "", 1}, {1, "\x00", 1}, {1, "", 0}, {11, "a", 1}, {1, "1a", 1},
		{1, "ab", 1}, {1, "a", 1 << 32}, {-1, "a", 1}, {1, "a", 2},
	}
	seen := map[string]in{}
	for _, c := range cases {
		b := drawInput(c.seed, c.key, c.attempt)
		if prev, dup := seen[string(b)]; dup {
			t.Fatalf("collision: %+v and %+v encode to %x", prev, c, b)
		}
		seen[string(b)] = c
	}
	if !bytes.Equal(drawInput(1, "a", 1), drawInput(1, "a", 1)) {
		t.Fatal("encoding not stable")
	}
}

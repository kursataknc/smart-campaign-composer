package evalrun

import (
	"math"
	"testing"

	"smartcampaign/internal/llm"
)

func TestCost(t *testing.T) {
	u := llm.Usage{Input: 1000, Output: 1000, CacheRead: 2000}
	for model, want := range map[string]float64{"claude-sonnet-5-5": 0.0122, "claude-haiku-5-5": 0.00062} {
		got, err := Cost(model, u)
		if err != nil || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %v %v, want %v", model, got, err, want)
		}
	}
	if got, err := Cost("claude-sonnet-5-5", llm.Usage{CacheCreation: 1_000_000}); err != nil || math.Abs(got-2.50) > 1e-9 {
		t.Errorf("cache write: %v %v", got, err)
	}
	if _, err := Cost("claude-foo", u); err == nil {
		t.Error("an unknown model must not cost nothing")
	}
}

func TestBudget_refusesBeforeExceeding(t *testing.T) {
	// Worst case for 4 calls: 4 * (8192*10 + 6000*2.5) / 1e6 = 0.38768 USD.
	b := Budget{Max: 1, Spent: 0.61}
	if !b.Allows("claude-sonnet-5-5", 4, 8192) {
		t.Error("0.61 + 0.388 fits in 1")
	}
	b.Spent = 0.62
	if b.Allows("claude-sonnet-5-5", 4, 8192) {
		t.Error("0.62 + 0.388 exceeds 1")
	}
	b.Spent = 0
	if b.Allows("claude-foo", 1, 1) {
		t.Error("an unknown model is never allowed")
	}
}

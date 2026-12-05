package evalrun

import (
	"fmt"

	"smartcampaign/internal/llm"
)

// price is USD per million tokens: base input, 5 minute cache write, cache
// read, output. Pricing page, read 2026-12-06. Haiku's row is for prompts up
// to 100K tokens; ours are a few thousand.
type price struct{ input, cacheWrite, cacheRead, output float64 }

var prices = map[string]price{
	"claude-sonnet-5-5": {2, 2.50, 0.10, 10},
	"claude-haiku-5-5":  {0.10, 0.125, 0.01, 0.50},
}

// assumedPromptTokens bounds one call's prompt when reserving budget; our
// largest observed prompt is well under half of it.
const assumedPromptTokens = 6000

// Cost prices one call. The API's input count excludes cached tokens, so the
// four counts are added up. An unknown model is an error, never free.
func Cost(model string, u llm.Usage) (float64, error) {
	p, ok := prices[model]
	if !ok {
		return 0, fmt.Errorf("evalrun: no price for model %q", model)
	}
	return (float64(u.Input)*p.input + float64(u.CacheCreation)*p.cacheWrite +
		float64(u.CacheRead)*p.cacheRead + float64(u.Output)*p.output) / 1e6, nil
}

// Budget is the spending cap of a run. It is checked before a case starts,
// against the worst that case could cost.
type Budget struct{ Max, Spent float64 }

// Allows says whether calls more calls of at most maxTokens output each can
// start without being able to pass the cap.
func (b *Budget) Allows(model string, calls, maxTokens int) bool {
	worst, err := Cost(model, llm.Usage{Output: calls * maxTokens, CacheCreation: calls * assumedPromptTokens})
	return err == nil && b.Spent+worst <= b.Max
}

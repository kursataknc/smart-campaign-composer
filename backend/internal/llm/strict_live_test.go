//go:build live

package llm

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"smartcampaign/internal/segment"
)

// Asks the live API what it does with strict: true on our two tool schemas.
// Nothing in production sets it.
//
//	ANTHROPIC_API_KEY=... go test -count=1 -tags live -run Live_StrictProbe -v ./internal/llm
func TestLive_StrictProbe(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY is not set")
	}
	for _, model := range []string{"claude-haiku-5-5", "claude-sonnet-5-5"} {
		m, err := NewAnthropicModel(key, AnthropicOptions{Model: model, MaxTokens: 2048, Effort: "medium", Timeout: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		strict := func(req Request) anthropic.MessageNewParams {
			p := m.params(req)
			p.Tools[0].OfTool.Strict = anthropic.Bool(true)
			return p
		}
		brief := briefUser("Istanbul users: 30% off this weekend. Keep it short.")

		seg := Request{System: []string{segmentSystem}, Tool: ToolSpec{Name: ToolSegment, Description: "Emit the audience segment rule for the brief.", Schema: segment.JSONSchema()}, User: brief}
		_, err = m.client.Messages.New(context.Background(), strict(seg))
		t.Logf("%s segment strict: err=%v", model, err)
		if err == nil {
			t.Errorf("%s accepted the recursive segment schema as strict: ADR-0009 assumes it does not", model)
		}

		con := Request{System: []string{"Write SMS and email copy by calling " + ToolContent + " exactly once."}, Tool: ToolSpec{Name: ToolContent, Description: "Emit the SMS body, email subject and email body.", Schema: contentSchema()}, User: brief}
		start := time.Now()
		var last time.Duration
		deltas, arrivals := 0, 0
		resp, err := m.stream(context.Background(), strict(con), ToolContent, func(string) {
			now := time.Since(start)
			if deltas == 0 || now-last >= 20*time.Millisecond {
				arrivals++
			}
			deltas, last = deltas+1, now
		})
		if err != nil {
			t.Errorf("%s content strict: %v", model, err)
			continue
		}
		t.Logf("%s content strict: stop=%s deltas=%d arrivals=%d usage=%+v input=%s", model, resp.Stop, deltas, arrivals, resp.Usage, resp.ToolInput)
	}
}

package llm

import (
	"context"
	"errors"
	"testing"
	"time"

	"smartcampaign/internal/config"
)

func TestNew_MockModeNeedsNoKeyOrNetwork(t *testing.T) {
	svc, err := New(config.LLM{Mode: "mock", Model: "claude-sonnet-5-5"}, &MemoryRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.model.(demoModel); !ok {
		t.Fatalf("model = %T, want the demo model", svc.model)
	}
	out, err := svc.Segment(context.Background(), "", sampleBrief, segCatalog)
	if err != nil || len(out.RuleJSON) == 0 {
		t.Fatalf("demo segment: %+v, %v", out, err)
	}
	var final bool
	for e := range svc.StreamContent(context.Background(), creq()) {
		final = e.Kind == EventFinal
	}
	if !final {
		t.Fatal("the demo content must reach a final event")
	}
}

func TestNew_AnthropicModeBuildsRealTransport(t *testing.T) {
	cfg := config.LLM{Mode: "anthropic", APIKey: "k", Model: "claude-sonnet-5-5", MaxTokens: 100, Effort: "low", ToolChoice: "forced", Timeout: time.Second}
	svc, err := New(cfg, &MemoryRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := svc.model.(*AnthropicModel)
	if !ok || m.o.Model != cfg.Model || m.o.MaxTokens != 100 || m.o.Effort != "low" || m.o.ToolChoice != "forced" || m.o.Timeout != time.Second {
		t.Fatalf("model = %#v", svc.model)
	}
	if svc.cfg.Model != cfg.Model {
		t.Fatalf("service config = %+v", svc.cfg)
	}
}

func TestNew_RejectsUnknownModeAndBadAnthropicConfig(t *testing.T) {
	if _, err := New(config.LLM{Mode: "gpt"}, &MemoryRecorder{}); !errors.Is(err, ErrConfig) {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(config.LLM{Mode: "anthropic"}, &MemoryRecorder{}); !errors.Is(err, ErrConfig) {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(config.LLM{Mode: "mock"}, nil); !errors.Is(err, ErrConfig) {
		t.Fatalf("a nil recorder must be refused: %v", err)
	}
}

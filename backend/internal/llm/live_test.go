//go:build live

// Run by hand with a real key; `make test` never passes -tags live:
//
//	ANTHROPIC_API_KEY=... LLM_MODE=anthropic go test -tags live -run Live -v ./internal/llm
//
// It asserts invariants only (the answer passed Parse/Validate/CheckCatalog and
// the copy is within limits), never exact wording, so a model update cannot
// make it flaky for the wrong reason.
package llm_test

import (
	"context"
	"os"
	"testing"

	"smartcampaign/internal/config"
	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

const liveBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

func liveService(t *testing.T) (*llm.Service, *llm.MemoryRecorder) {
	t.Helper()
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Skip("ANTHROPIC_API_KEY is not set")
	}
	t.Setenv("LLM_MODE", "anthropic")
	cfg, err := config.LoadLLM()
	if err != nil {
		t.Fatal(err)
	}
	rec := &llm.MemoryRecorder{}
	svc, err := llm.New(cfg, rec)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("config: %v", cfg)
	return svc, rec
}

func TestLive_SegmentAndContent(t *testing.T) {
	svc, rec := liveService(t)
	cat := segment.Catalog{
		Cities:     []string{"Adana", "Ankara", "Istanbul", "Izmir"},
		Languages:  []string{"en", "tr"},
		Categories: []string{"electronics", "fashion"},
	}
	ctx := context.Background()
	out, err := svc.Segment(ctx, "", liveBrief, cat)
	if err != nil {
		t.Fatalf("Segment: %v", err)
	}
	t.Logf("rule (repaired=%v): %s", out.Repaired, out.RuleJSON)

	req := llm.ContentRequest{Brief: liveBrief, Audience: llm.Audience{Size: 1200, RuleJSON: out.RuleJSON}, Worst: content.WorstCase{MaxFirstNameRunes: 20}}
	var final *content.Validated
	for ev := range svc.StreamContent(ctx, req) {
		if ev.Kind == llm.EventError {
			t.Fatalf("content: %v", ev.Err)
		}
		if ev.Kind == llm.EventFinal {
			final = ev.Final
		}
	}
	if final == nil {
		t.Fatal("no final event")
	}
	r, err := final.Render(map[string]string{"first_name": "Ayşe"})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	t.Logf("sms: %s\nsubject: %s", r.SMSBody, r.EmailSubject)

	// A second identical segment call should read the cached static prompt.
	if _, err := svc.Segment(ctx, "", liveBrief, cat); err != nil {
		t.Fatal(err)
	}
	for i, rc := range rec.Records() {
		t.Logf("call %d: kind=%s stop=%s in=%d out=%d cache_read=%d cache_write=%d latency=%s",
			i+1, rc.Kind, rc.Stop, rc.Usage.Input, rc.Usage.Output, rc.Usage.CacheRead, rc.Usage.CacheCreation, rc.Latency)
	}
}

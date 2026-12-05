//go:build live

package llm_test

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
)

// Measures when previews arrive: copy that "streams" must reach the caller in
// pieces while the model writes, not in one burst at the end.
//
//	ANTHROPIC_API_KEY=... go test -count=1 -tags live -run Live_StreamTiming -v ./internal/llm
func TestLive_StreamTiming(t *testing.T) {
	svc, rec := liveService(t)
	req := llm.ContentRequest{
		Brief:    liveBrief,
		Audience: llm.Audience{Size: 1200, RuleJSON: []byte(`{"field":"city","op":"eq","value":"Istanbul"}`)},
		Worst:    content.WorstCase{MaxFirstNameRunes: 20},
	}
	for run := 1; run <= 3; run++ {
		start := time.Now()
		var offsets []time.Duration
		var runes []int
		for ev := range svc.StreamContent(context.Background(), req) {
			switch ev.Kind {
			case llm.EventError:
				t.Fatalf("run %d: %v", run, ev.Err)
			case llm.EventRetry:
				t.Logf("run %d: retry at %s", run, time.Since(start).Round(time.Millisecond))
			case llm.EventPreview:
				p := ev.Partial
				offsets = append(offsets, time.Since(start))
				runes = append(runes, utf8.RuneCountInString(p.SMSBody+p.EmailSubject+p.EmailBody))
			}
		}
		total := time.Since(start)
		if len(offsets) == 0 {
			t.Fatalf("run %d: no preview", run)
		}
		ms := make([]int64, len(offsets))
		for i, o := range offsets {
			ms[i] = o.Milliseconds()
		}
		t.Logf("run %d: previews=%d first=%dms last=%dms spread=%dms total=%dms", run, len(ms), ms[0], ms[len(ms)-1], ms[len(ms)-1]-ms[0], total.Milliseconds())
		t.Logf("run %d: offsets_ms=%v", run, ms)
		t.Logf("run %d: runes=%v", run, runes)
	}
	for i, r := range rec.Records() {
		t.Logf("call %d: stop=%s in=%d out=%d cache_read=%d cache_write=%d", i+1, r.Stop, r.Usage.Input, r.Usage.Output, r.Usage.CacheRead, r.Usage.CacheCreation)
	}
}

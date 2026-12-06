package llm

import (
	"context"
	"errors"
	"testing"
)

func newDemoSvc() (*Service, *MemoryRecorder) {
	r := &MemoryRecorder{}
	return NewService(NewDemoModel(), r, Config{Model: "demo"}), r
}

// The demo model has one declared exception to "ignores the brief": a brief
// about viewed products, which the rule language cannot express (README, ADR-0009).
// It lets someone without an API key see the unsupported-brief screen.
func TestDemoModel_ProductViewBriefIsUnsupported(t *testing.T) {
	for _, brief := range []string{
		"Send a discount to users who viewed a product in the last week but did not buy.",
		"Geçen hafta bir ürünü görüntüleyen ama almayan kullanıcılara indirim gönder.",
		"EVERYONE WHO VIEWED THE SHOES PAGE",
	} {
		svc, rec := newDemoSvc()
		out, err := svc.Segment(context.Background(), "c", brief, segCatalog)
		var u *UnsupportedError
		if !errors.As(err, &u) || u.Reason == "" || u.Repaired || out.RuleJSON != nil {
			t.Fatalf("brief %q: err=%v rule=%s", brief, err, out.RuleJSON)
		}
		if len(rec.Records()) != 1 {
			t.Fatalf("brief %q: %d audit rows, want 1", brief, len(rec.Records()))
		}
	}
}

func TestDemoModel_OtherBriefsKeepTheSampleSegment(t *testing.T) {
	for _, brief := range []string{sampleBrief, "A preview of the new collection for everyone in Ankara."} {
		svc, _ := newDemoSvc()
		out, err := svc.Segment(context.Background(), "c", brief, segCatalog)
		if err != nil || out.RuleJSON == nil {
			t.Fatalf("brief %q: err=%v rule=%s", brief, err, out.RuleJSON)
		}
	}
}

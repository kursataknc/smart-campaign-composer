package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"smartcampaign/internal/segment"
)

func unsupported(reason string) string {
	return `{"unsupported":{"reason":` + string(mustJSON(reason)) + `}}`
}

func TestSegment_UnsupportedIsAnswerNotRepair(t *testing.T) {
	svc, m, rec := newSvc(toolStep(unsupported("  Age is not stored.  ")))
	out, err := svc.Segment(context.Background(), "c", "18-25", segCatalog)
	var u *UnsupportedError
	if !errors.As(err, &u) || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if u.Reason != "Age is not stored." || out.RuleJSON != nil || len(m.Requests()) != 1 {
		t.Fatalf("reason=%q rule=%s calls=%d", u.Reason, out.RuleJSON, len(m.Requests()))
	}
	// The reason is model text: an error value ends up in logs.
	if strings.Contains(err.Error(), "Age") {
		t.Fatalf("the error text must not carry the reason: %q", err)
	}
	if r := rec.Records(); len(r) != 1 || len(r[0].ValidationErrors) != 0 || !strings.Contains(r[0].RawResponse, "Age") {
		t.Fatalf("audit = %+v", r)
	}
}

// A rule and "unsupported" exclude each other, and there is no partial rule.
func TestSegment_UnsupportedWithARuleIsInvalid(t *testing.T) {
	both := `{"field":"city","op":"eq","value":"Istanbul","unsupported":{"reason":"age is missing"}}`
	svc, m, rec := newSvc(toolStep(both), toolStep(both))
	out, err := svc.Segment(context.Background(), "c", "b", segCatalog)
	if !errors.Is(err, ErrInvalidOutput) || errors.Is(err, ErrUnsupported) || out.RuleJSON != nil {
		t.Fatalf("rule=%s err=%v", out.RuleJSON, err)
	}
	if len(m.Requests()) != 2 || !strings.Contains(strings.Join(rec.Records()[0].ValidationErrors, " "), "never both") {
		t.Fatalf("calls=%d errors=%v", len(m.Requests()), rec.Records()[0].ValidationErrors)
	}
}

// The finding this exists for: told only "must be one of added, removed", the
// model turned an honest attempt into a different audience.
func TestSegment_InvalidThenUnsupportedOnRepair(t *testing.T) {
	viewed := `{"exists":{"relation":"cart_events","within_days":7,"where":[{"field":"event_type","op":"eq","value":"viewed"}]}}`
	svc, m, _ := newSvc(toolStep(viewed), toolStep(unsupported("Product views are not recorded.")))
	_, err := svc.Segment(context.Background(), "c", "b", segCatalog)
	if !errors.Is(err, ErrUnsupported) || errors.Is(err, ErrInvalidOutput) || len(m.Requests()) != 2 {
		t.Fatalf("calls=%d err=%v", len(m.Requests()), err)
	}
	user := m.Requests()[1].User
	for _, want := range []string{`{"unsupported":{"reason"`, "do not change which audience"} {
		if !strings.Contains(user, want) {
			t.Errorf("repair prompt lacks %q:\n%s", want, user)
		}
	}
}

func TestRepairPrompt_ContentIsNotOfferedUnsupported(t *testing.T) {
	r := repairRequest(Request{Kind: KindContent, Tool: ToolSpec{Name: ToolContent}}, Prior{Errors: []string{"x"}})
	if strings.Contains(r.User, "unsupported") {
		t.Fatal(r.User)
	}
}

func TestSegment_UnsupportedReasonIsBounded(t *testing.T) {
	bad := map[string]string{
		"empty":            unsupported(""),
		"blank":            unsupported("   "),
		"201 code points":  unsupported(strings.Repeat("ş", 201)),
		"newline":          unsupported("a\nb"),
		"escape character": unsupported("a\x1bb"),
		"bidi override":    unsupported("a\u202eb"),
		"bidi isolate":     unsupported("a\u2066b"),
		"zero width space": unsupported("a\u200bb"),
		"byte order mark":  unsupported("\ufeffa"),
		"line separator":   unsupported("a\u2028b"),
		// Invisible but not in category Cf.
		"grapheme joiner":    unsupported("a\u034fb"),
		"variation selector": unsupported("a\ufe0fb"),
		"hangul filler only": unsupported("\u3164"),
		"braille blank only": unsupported("\u2800"),
		"punctuation only":   unsupported("..."),
		"not a string":       `{"unsupported":{"reason":5}}`,
		"missing reason":     `{"unsupported":{}}`,
		"extra key":          `{"unsupported":{"reason":"a","url":"x"}}`,
		"not an object":      `{"unsupported":"a"}`,
		"null":               `{"unsupported":null}`,
		"text after object":  unsupported("a") + `{}`,
	}
	for name, raw := range bad {
		svc, m, _ := newSvc(toolStep(raw), toolStep(raw))
		_, err := svc.Segment(context.Background(), "c", "b", segCatalog)
		if !errors.Is(err, ErrInvalidOutput) || errors.Is(err, ErrUnsupported) || len(m.Requests()) != 2 {
			t.Errorf("%s: calls=%d err=%v", name, len(m.Requests()), err)
		}
	}
	// 200 code points of two bytes each is at the limit, not over it.
	svc, _, _ := newSvc(toolStep(unsupported(strings.Repeat("ş", 200))))
	if _, err := svc.Segment(context.Background(), "c", "b", segCatalog); !errors.Is(err, ErrUnsupported) {
		t.Errorf("200 code points: %v", err)
	}
}

func TestSegmentToolSchema_UnsupportedAtTheRootOnly(t *testing.T) {
	s := segmentToolSchema()
	if _, ok := s["properties"].(map[string]any)["unsupported"]; !ok {
		t.Fatal("the tool must offer unsupported")
	}
	nested := s["$defs"].(map[string]any)["rule"].(map[string]any)["properties"].(map[string]any)
	if _, ok := nested["unsupported"]; ok {
		t.Fatal("a nested rule must not offer unsupported")
	}
	if _, ok := segment.JSONSchema()["properties"].(map[string]any)["unsupported"]; ok {
		t.Fatal("the rule language itself has no unsupported")
	}
	if _, err := segment.Parse([]byte(unsupported("a"))); err == nil {
		t.Fatal("the parser must never accept it as a rule")
	}
	svc, m, _ := newSvc(toolStep(validRule))
	if _, err := svc.Segment(context.Background(), "c", "b", segCatalog); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Requests()[0].Tool.Schema["properties"].(map[string]any)["unsupported"]; !ok {
		t.Fatal("the request must carry the extended schema")
	}
}

func TestSegmentPrompt_NoApproximating(t *testing.T) {
	all := segmentSystem + catalogSystem(segCatalog)
	for _, banned := range []string{"closest listed value"} {
		if strings.Contains(all, banned) {
			t.Errorf("prompt still says %q", banned)
		}
	}
	for _, want := range []string{`{"unsupported":{"reason":`, "do not return a partial rule", "İstanbul means Istanbul", "365"} {
		if !strings.Contains(all, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if segment.MaxWithinDays != 365 {
		t.Error("the prompt states the window limit; update it")
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

package llm

import (
	"context"
	"strings"
)

// demoUnsupported is the demo model's answer to a brief about viewed products.
// The rule language has no product views (ADR-0004, ADR-0009), so a real model
// declines such a brief; the demo does the same, which lets anyone without an API
// key see the unsupported-brief screen. The words are matched in the lower-cased
// brief; any other brief gets the sample segment.
const demoUnsupported = `{"unsupported":{"reason":"Product views are not stored, so an audience cannot be built from who viewed a product."}}`

var demoUnsupportedWords = []string{"viewed", "görüntüle"}

func demoDeclines(brief string) bool {
	brief = strings.ToLower(brief)
	for _, w := range demoUnsupportedWords {
		if strings.Contains(brief, w) {
			return true
		}
	}
	return false
}

// demoSegment is the sample brief's audience: Istanbul users who added to the
// cart in the last 30 days and did not order in that window (ADR-0004).
const demoSegment = `{"and":[{"field":"city","op":"eq","value":"Istanbul"},` +
	`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}},` +
	`{"not_exists":{"relation":"orders","within_days":30}}]}`

const demoContent = `{"sms_body":"Merhaba {{first_name}}, sepetinde unuttuğun ürünler seni bekliyor! %30 indirim bugün geçerli.",` +
	`"email_subject":"Sepetindekiler için %30 indirim seni bekliyor",` +
	`"email_body":"Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Bugüne özel %30 indirimle tamamla!"}`

type demoModel struct{}

// NewDemoModel is the model behind LLM_MODE=mock: it ignores the brief (one
// exception: demoUnsupportedWords) and otherwise always answers with a valid
// sample segment and valid Turkish copy, so the whole stack runs without an API
// key. It is not an eval fixture.
func NewDemoModel() Model { return demoModel{} }

func (demoModel) Call(ctx context.Context, req Request, onDelta func(string)) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	out := demoSegment
	switch {
	case req.Kind == KindContent:
		out = demoContent
	case demoDeclines(req.User):
		out = demoUnsupported
	}
	if onDelta != nil {
		r := []rune(out)
		for i := 0; i < len(r); i += 24 {
			onDelta(string(r[i:min(i+24, len(r))]))
		}
	}
	return Response{ToolInput: out, Stop: StopToolUse, Model: "demo"}, nil
}

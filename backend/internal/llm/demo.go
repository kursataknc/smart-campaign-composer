package llm

import "context"

// demoSegment is the sample brief's audience: Istanbul users who added to the
// cart in the last 30 days and did not order in that window (ADR-0004).
const demoSegment = `{"and":[{"field":"city","op":"eq","value":"Istanbul"},` +
	`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}},` +
	`{"not_exists":{"relation":"orders","within_days":30}}]}`

const demoContent = `{"sms_body":"Merhaba {{first_name}}, sepetinde unuttuğun ürünler seni bekliyor! %30 indirim bugün geçerli.",` +
	`"email_subject":"Sepetindekiler için %30 indirim seni bekliyor",` +
	`"email_body":"Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Bugüne özel %30 indirimle tamamla!"}`

type demoModel struct{}

// NewDemoModel is the model behind LLM_MODE=mock: it ignores the brief and
// always answers with a valid sample segment and valid Turkish copy, so the
// whole stack runs without an API key. It is not an eval fixture.
func NewDemoModel() Model { return demoModel{} }

func (demoModel) Call(ctx context.Context, req Request, onDelta func(string)) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	out := demoSegment
	if req.Kind == KindContent {
		out = demoContent
	}
	if onDelta != nil {
		r := []rune(out)
		for i := 0; i < len(r); i += 24 {
			onDelta(string(r[i:min(i+24, len(r))]))
		}
	}
	return Response{ToolInput: out, Stop: StopToolUse, Model: "demo"}, nil
}

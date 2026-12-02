package llm

import (
	"context"
	"testing"
)

// The same scenarios run through the scripted fake and through the real
// transport (over httptest). Everything the service looks at must come out
// identical, so a test that passes against the fake says something about the
// real client.
func TestContract_FakeAndAnthropicAgree(t *testing.T) {
	for _, sc := range []struct {
		name       string
		apiStop    string
		tool       string
		raw        string // tool input text as the model produced it
		want       StopReason
		wantInput  string
		streamOnly bool // cannot be expressed as a non-streamed response (malformed or cut JSON)
	}{
		{name: "tool call", apiStop: "tool_use", tool: ToolSegment, raw: `{"field":"city","op":"eq","value":"Istanbul"}`, want: StopToolUse},
		{name: "no tool call", apiStop: "end_turn", want: StopEnd},
		{name: "max tokens with a complete-looking input", apiStop: "max_tokens", tool: ToolSegment, raw: `{"field":"city","op":"eq","value":"Istanbul"}`, want: StopMaxTokens},
		{name: "refusal", apiStop: "refusal", want: StopRefusal},
		{name: "max tokens cut inside a string", apiStop: "max_tokens", tool: ToolSegment, raw: `{"field":"city","op":"eq","value":"Ist`, want: StopMaxTokens, streamOnly: true},
		{name: "malformed tool text", apiStop: "tool_use", tool: ToolSegment, raw: `{"field":`, want: StopToolUse, streamOnly: true},
	} {
		for _, streaming := range []bool{false, true} {
			if sc.streamOnly && !streaming {
				continue
			}
			name := sc.name + map[bool]string{false: " / call", true: " / stream"}[streaming]
			t.Run(name, func(t *testing.T) {
				var onDelta func(string)
				if streaming {
					onDelta = func(string) {}
				}
				fake := NewFakeModel(Step{Resp: Response{ToolInput: sc.raw, Stop: sc.want}})
				fr, ferr := fake.Call(context.Background(), sampleReq(), onDelta)

				var srvFn = serveJSON(msgJSON(sc.apiStop, sc.tool, orEmpty(sc.raw)))
				if streaming {
					var deltas []string
					if sc.raw != "" {
						deltas = chunks(sc.raw, 7)
					}
					srvFn = serveSSE(sse(sc.tool, deltas, sc.apiStop))
				}
				srv, _ := server(t, srvFn)
				rr, rerr := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), onDelta)

				if ferr != nil || rerr != nil {
					t.Fatalf("fake err %v, real err %v", ferr, rerr)
				}
				if fr.Stop != rr.Stop || fr.ToolInput != rr.ToolInput {
					t.Fatalf("fake = (%q, %q), real = (%q, %q)", fr.Stop, fr.ToolInput, rr.Stop, rr.ToolInput)
				}
			})
		}
	}
}

func orEmpty(s string) string {
	if s == "" {
		return "{}"
	}
	return s
}

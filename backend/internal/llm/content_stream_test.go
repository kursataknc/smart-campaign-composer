package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"smartcampaign/internal/content"
)

// With eager input streaming the API does not check the tool input, so these
// run what it may now send through the real transport and the service.
func TestStreamContent_UnvalidatedToolInputStaysSafe(t *testing.T) {
	const good = `{"sms_body":"Selam {{first_name}}","email_subject":"Sepetin","email_body":"Merhaba {{first_name}}"}`
	type reply struct {
		deltas []string
		stop   string
	}
	ok := reply{[]string{good}, "tool_use"}
	badQuote := reply{[]string{`{"sms_body":"Say "hi`, `" now","email_subject":"s","email_body":"b"}`}, "tool_use"}
	number := reply{[]string{`{"sms_body":5,"email_subject":"s","email_body":"b"}`}, "tool_use"}
	for _, tc := range []struct {
		name    string
		replies []reply
		wantErr error // nil means a final event
		calls   int32
	}{
		{"cut inside a string at max_tokens", []reply{{[]string{`{"sms_body":"Sel`}, "max_tokens"}}, ErrTruncated, 1},
		{"complete-looking input at max_tokens", []reply{{[]string{good}, "max_tokens"}}, ErrTruncated, 1},
		{"refusal mid-input", []reply{{[]string{`{"sms_body":"Sel`}, "refusal"}}, ErrRefused, 1},
		{"malformed JSON then good", []reply{badQuote, ok}, nil, 2},
		{"malformed JSON twice", []reply{badQuote, badQuote}, ErrInvalidOutput, 2},
		{"cut but not at max_tokens, twice", []reply{{[]string{`{"sms_body":"Sel`}, "tool_use"}, {[]string{`{"sms_body":"Sel`}, "tool_use"}}, ErrInvalidOutput, 2},
		{"non-string field then good", []reply{number, ok}, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			srv, _ := server(t, func(w http.ResponseWriter, _ *http.Request) {
				r := tc.replies[min(int(n.Add(1)), len(tc.replies))-1]
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, sse(ToolContent, r.deltas, r.stop))
			})
			svc := NewService(newModel(t, srv, AnthropicOptions{}), &MemoryRecorder{}, Config{Model: "claude-test-1"})
			var final *content.Validated
			var got error
			for ev := range svc.StreamContent(context.Background(), ContentRequest{Brief: "b", Worst: content.WorstCase{MaxFirstNameRunes: 10}}) {
				switch ev.Kind {
				case EventFinal:
					final = ev.Final
				case EventError:
					got = ev.Err
				}
			}
			if !errors.Is(got, tc.wantErr) {
				t.Fatalf("err = %v, want %v", got, tc.wantErr)
			}
			if (final != nil) != (tc.wantErr == nil) {
				t.Fatalf("final = %v with err = %v", final, got)
			}
			if n.Load() != tc.calls {
				t.Fatalf("calls = %d, want %d", n.Load(), tc.calls)
			}
		})
	}
}

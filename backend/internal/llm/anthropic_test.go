package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const testKey = "sk-ant-test-secret-key"

type seen struct {
	body   map[string]any
	header http.Header
	path   string
}

// server starts a fake Messages API. h writes the response; the request it
// received is stored in *seen.
func server(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.body, s.header, s.path = nil, r.Header.Clone(), r.URL.Path
		_ = json.Unmarshal(b, &s.body)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

func msgJSON(stop, toolName, rawInput string) string {
	content := `[]`
	if toolName != "" {
		content = fmt.Sprintf(`[{"type":"tool_use","id":"toolu_1","name":%q,"input":%s}]`, toolName, rawInput)
	}
	return fmt.Sprintf(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-test-1","content":%s,"stop_reason":%q,"stop_sequence":null,`+
		`"usage":{"input_tokens":11,"output_tokens":7,"cache_creation_input_tokens":3,"cache_read_input_tokens":5}}`, content, stop)
}

func serveJSON(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

func sse(toolName string, deltas []string, stop string) string {
	var b strings.Builder
	ev := func(name, data string) { fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", name, data) }
	ev("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test-1","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":11,"output_tokens":1,"cache_creation_input_tokens":3,"cache_read_input_tokens":5}}}`)
	if toolName != "" {
		ev("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":%q,"input":{}}}`, toolName))
		for _, d := range deltas {
			q, _ := json.Marshal(d)
			ev("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, q))
		}
		ev("content_block_stop", `{"type":"content_block_stop","index":0}`)
	}
	ev("message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":7}}`, stop))
	ev("message_stop", `{"type":"message_stop"}`)
	return b.String()
}

func serveSSE(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}
}

func newModel(t *testing.T, srv *httptest.Server, o AnthropicOptions) *AnthropicModel {
	t.Helper()
	if o.Model == "" {
		o.Model = "claude-test-1"
	}
	if o.MaxTokens == 0 {
		o.MaxTokens = 4096
	}
	m, err := NewAnthropicModel(testKey, o, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sampleReq() Request {
	return Request{
		Kind:   KindSegment,
		System: []string{"static prompt", "catalog block"},
		Tool:   ToolSpec{Name: ToolSegment, Description: "d", Schema: map[string]any{"type": "object", "properties": map[string]any{}}},
		User:   "Brief (JSON string): \"x\"",
	}
}

func TestAnthropic_RequestShape(t *testing.T) {
	srv, got := server(t, serveJSON(msgJSON("tool_use", ToolSegment, `{"a":1}`)))
	m := newModel(t, srv, AnthropicOptions{Effort: "medium", ToolChoice: "auto"})
	if _, err := m.Call(context.Background(), sampleReq(), nil); err != nil {
		t.Fatal(err)
	}
	b := got.body
	if got.path != "/v1/messages" || b["model"] != "claude-test-1" || b["max_tokens"] != float64(4096) {
		t.Fatalf("path=%s model=%v max_tokens=%v", got.path, b["model"], b["max_tokens"])
	}
	for _, k := range []string{"temperature", "top_p", "top_k", "thinking"} {
		if _, ok := b[k]; ok {
			t.Errorf("request must not send %q", k)
		}
	}
	if s, _ := b["stream"].(bool); s {
		t.Errorf("Call without a delta callback must not stream")
	}
	tools := b["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != ToolSegment {
		t.Fatalf("tools = %v", tools)
	}
	if tc := b["tool_choice"].(map[string]any); tc["type"] != "auto" {
		t.Fatalf("tool_choice = %v", tc)
	}
	sys := b["system"].([]any)
	if len(sys) != 2 {
		t.Fatalf("system = %v", sys)
	}
	if _, ok := sys[0].(map[string]any)["cache_control"]; ok {
		t.Errorf("only the last system block carries the cache breakpoint")
	}
	if cc, _ := sys[1].(map[string]any)["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Errorf("last system block must carry cache_control, got %v", sys[1])
	}
	if oc := b["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Errorf("output_config = %v", oc)
	}
	msgs := b["messages"].([]any)
	m0 := msgs[0].(map[string]any)
	if len(msgs) != 1 || m0["role"] != "user" || !strings.Contains(fmt.Sprint(m0["content"]), "Brief (JSON string)") {
		t.Fatalf("messages = %v", msgs)
	}
	// The v2 SDK authenticates with a bearer header (checked in its source).
	if got.header.Get("Authorization") != "Bearer "+testKey {
		t.Errorf("authorization header = %q", got.header.Get("Authorization"))
	}
}

func TestAnthropic_NoEffortWhenUnsetAndForcedToolChoice(t *testing.T) {
	srv, got := server(t, serveJSON(msgJSON("tool_use", ToolSegment, `{}`)))
	m := newModel(t, srv, AnthropicOptions{ToolChoice: "forced"})
	if _, err := m.Call(context.Background(), sampleReq(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.body["output_config"]; ok {
		t.Errorf("output_config must be omitted when no effort is configured: %v", got.body["output_config"])
	}
	tc := got.body["tool_choice"].(map[string]any)
	if tc["type"] != "tool" || tc["name"] != ToolSegment {
		t.Fatalf("tool_choice = %v", tc)
	}
}

func TestAnthropic_StreamingRequestAndDeltas(t *testing.T) {
	deltas := []string{`{"sms_`, `body":"Mer`, `haba"}`}
	srv, got := server(t, serveSSE(sse(ToolSegment, deltas, "tool_use")))
	m := newModel(t, srv, AnthropicOptions{})
	var seenDeltas []string
	resp, err := m.Call(context.Background(), sampleReq(), func(d string) { seenDeltas = append(seenDeltas, d) })
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := got.body["stream"].(bool); !s {
		t.Errorf("a delta callback must switch the request to streaming")
	}
	if strings.Join(seenDeltas, "|") != strings.Join(deltas, "|") {
		t.Fatalf("deltas = %v", seenDeltas)
	}
	if resp.ToolInput != `{"sms_body":"Merhaba"}` || resp.Stop != StopToolUse {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.Usage.Input != 11 || resp.Usage.CacheRead != 5 || resp.Usage.CacheCreation != 3 || resp.Usage.Output != 7 || resp.Model != "claude-test-1" {
		t.Fatalf("usage/model = %+v", resp)
	}
}

func TestAnthropic_StreamedTruncationKeepsRawPartialText(t *testing.T) {
	srv, _ := server(t, serveSSE(sse(ToolSegment, []string{`{"sms_body":"Mer`}, "max_tokens")))
	m := newModel(t, srv, AnthropicOptions{})
	resp, err := m.Call(context.Background(), sampleReq(), func(string) {})
	if err != nil || resp.Stop != StopMaxTokens || resp.ToolInput != `{"sms_body":"Mer` {
		t.Fatalf("resp = %+v, %v", resp, err)
	}
}

func TestAnthropic_StreamedToolCallWithoutInputIsEmptyObject(t *testing.T) {
	srv, _ := server(t, serveSSE(sse(ToolSegment, nil, "tool_use")))
	m := newModel(t, srv, AnthropicOptions{})
	resp, err := m.Call(context.Background(), sampleReq(), func(string) {})
	if err != nil || resp.ToolInput != "{}" {
		t.Fatalf("resp = %+v, %v", resp, err)
	}
}

func TestAnthropic_MapsStopReasonsAndUsage(t *testing.T) {
	for _, tc := range []struct {
		api  string
		tool string
		want StopReason
	}{
		{"tool_use", ToolSegment, StopToolUse},
		{"end_turn", "", StopEnd},
		{"max_tokens", ToolSegment, StopMaxTokens},
		{"refusal", "", StopRefusal},
		{"pause_turn", "", StopOther},
		{"model_context_window_exceeded", "", StopOther},
	} {
		t.Run(tc.api, func(t *testing.T) {
			srv, _ := server(t, serveJSON(msgJSON(tc.api, tc.tool, `{"a":1}`)))
			resp, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Stop != tc.want {
				t.Fatalf("Stop = %q, want %q", resp.Stop, tc.want)
			}
			if (tc.tool != "") != (resp.ToolInput != "") {
				t.Fatalf("ToolInput = %q for tool %q", resp.ToolInput, tc.tool)
			}
			if resp.Usage != (Usage{Input: 11, Output: 7, CacheRead: 5, CacheCreation: 3}) || resp.Model != "claude-test-1" {
				t.Fatalf("usage/model = %+v", resp)
			}
		})
	}
}

func TestAnthropic_IgnoresOtherToolsAndTextBlocks(t *testing.T) {
	body := `{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"hi"},` +
		`{"type":"tool_use","id":"t0","name":"other","input":{"x":1}},{"type":"tool_use","id":"t1","name":"emit_segment","input":{"ok":true}}],` +
		`"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`
	srv, _ := server(t, serveJSON(body))
	resp, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), nil)
	if err != nil || resp.ToolInput != `{"ok":true}` {
		t.Fatalf("resp = %+v, %v", resp, err)
	}
}

func TestAnthropic_ProviderErrors(t *testing.T) {
	for _, status := range []int{400, 401, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv, _ := server(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("request-id", "req_abc123")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"nope"}}`)
			})
			_, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), nil)
			if !errors.Is(err, ErrProvider) || errors.Is(err, ErrConfig) {
				t.Fatalf("err = %v", err)
			}
			for _, want := range []string{fmt.Sprint(status), "req_abc123"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the API key leaked into the error: %v", err)
			}
		})
	}
}

func TestAnthropic_ForcedRejectedIsConfigurationError(t *testing.T) {
	reject := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"tool_choice: type \"tool\" and \"any\" are not supported for this model."}}`)
	}
	srv, _ := server(t, reject)
	_, err := newModel(t, srv, AnthropicOptions{ToolChoice: "forced"}).Call(context.Background(), sampleReq(), nil)
	if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "LLM_TOOL_CHOICE=auto") {
		t.Fatalf("err = %v", err)
	}
	_, err = newModel(t, srv, AnthropicOptions{ToolChoice: "auto"}).Call(context.Background(), sampleReq(), nil)
	if errors.Is(err, ErrConfig) || !errors.Is(err, ErrProvider) {
		t.Fatalf("with auto this 400 is an ordinary provider error: %v", err)
	}
}

func TestAnthropic_StreamError(t *testing.T) {
	body := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"busy\"}}\n\n"
	srv, _ := server(t, serveSSE(body))
	_, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), func(string) {})
	if !errors.Is(err, ErrProvider) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropic_ContextCancelledIsNotWrapped(t *testing.T) {
	srv, _ := server(t, serveJSON(msgJSON("tool_use", ToolSegment, `{}`)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newModel(t, srv, AnthropicOptions{}).Call(ctx, sampleReq(), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewAnthropicModel_Validates(t *testing.T) {
	ok := AnthropicOptions{Model: "m", MaxTokens: 10}
	for name, tc := range map[string]struct {
		key string
		o   AnthropicOptions
	}{
		"empty key":        {"", ok},
		"blank key":        {"  ", ok},
		"empty model":      {"k", AnthropicOptions{MaxTokens: 10}},
		"zero max tokens":  {"k", AnthropicOptions{Model: "m"}},
		"bad tool choice":  {"k", AnthropicOptions{Model: "m", MaxTokens: 10, ToolChoice: "any"}},
		"bad effort":       {"k", AnthropicOptions{Model: "m", MaxTokens: 10, Effort: "extreme"}},
		"negative timeout": {"k", AnthropicOptions{Model: "m", MaxTokens: 10, Timeout: -1}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewAnthropicModel(tc.key, tc.o); !errors.Is(err, ErrConfig) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if _, err := NewAnthropicModel("k", AnthropicOptions{Model: "m", MaxTokens: 10, Effort: "high", ToolChoice: "forced"}); err != nil {
		t.Fatalf("valid options: %v", err)
	}
}

func TestNewAnthropicModel_ErrorsNeverContainTheKey(t *testing.T) {
	_, err := NewAnthropicModel(testKey, AnthropicOptions{Model: "", MaxTokens: 10})
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Fatalf("err = %v", err)
	}
}

// The production constructor must not let the SDK retry behind the service's
// back: one model call is one HTTP request and one audit row.
func TestNewAnthropicModel_DoesNotRetryOnServerErrors(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(529)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`))
	}))
	defer srv.Close()
	m, err := NewAnthropicModel(testKey, AnthropicOptions{Model: "claude-test-1", MaxTokens: 100}, option.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Call(context.Background(), sampleReq(), nil); err == nil {
		t.Fatal("want an error")
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("HTTP requests = %d, want exactly 1", n)
	}
}

// Without eager_input_streaming the API holds each tool-input parameter until
// it is complete, so the copy would appear field by field instead of as it is
// written. The field means nothing on a request that does not stream.
func TestAnthropic_EagerInputStreamingOnlyWhenStreaming(t *testing.T) {
	tool := func(body map[string]any) map[string]any { return body["tools"].([]any)[0].(map[string]any) }

	srv, got := server(t, serveSSE(sse(ToolContent, []string{`{}`}, "tool_use")))
	req := sampleReq()
	req.Tool.Name = ToolContent
	if _, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), req, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if v, _ := tool(got.body)["eager_input_streaming"].(bool); !v {
		t.Errorf("streaming request: tool = %v, want eager_input_streaming true", tool(got.body))
	}

	srv, got = server(t, serveJSON(msgJSON("tool_use", ToolSegment, `{}`)))
	if _, err := newModel(t, srv, AnthropicOptions{}).Call(context.Background(), sampleReq(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := tool(got.body)["eager_input_streaming"]; ok {
		t.Errorf("non-streaming request must not send eager_input_streaming: %v", tool(got.body))
	}
}

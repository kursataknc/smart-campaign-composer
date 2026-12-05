package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// AnthropicOptions configures the real transport. Every field comes from the
// environment through config.LLM.
type AnthropicOptions struct {
	Model     string
	MaxTokens int
	// Effort is "", "low", "medium", "high", "xhigh" or "max". "" omits it and
	// the model's default applies. There is deliberately no temperature: the
	// API stopped accepting sampling parameters (ADR-0005).
	Effort string
	// ToolChoice is "auto" (default) or "forced". Forced sends
	// tool_choice {type: tool}, which some models reject with a 400.
	ToolChoice string
	// Timeout bounds one request; 0 keeps the SDK default.
	Timeout time.Duration
}

// AnthropicModel is the Model backed by the Anthropic Messages API.
type AnthropicModel struct {
	client anthropic.Client
	o      AnthropicOptions
}

var validEfforts = map[string]anthropic.OutputConfigEffort{
	"low": anthropic.OutputConfigEffortLow, "medium": anthropic.OutputConfigEffortMedium,
	"high": anthropic.OutputConfigEffortHigh, "xhigh": anthropic.OutputConfigEffortXhigh,
	"max": "max",
}

// NewAnthropicModel builds the transport. apiKey comes from ANTHROPIC_API_KEY
// (read by config, never logged). Extra request options exist for tests
// (base URL, retries).
func NewAnthropicModel(apiKey string, o AnthropicOptions, ro ...option.RequestOption) (*AnthropicModel, error) {
	cfgErr := func(format string, a ...any) error { return fmt.Errorf("%w: %s", ErrConfig, fmt.Sprintf(format, a...)) }
	switch {
	case strings.TrimSpace(apiKey) == "":
		return nil, cfgErr("ANTHROPIC_API_KEY is empty")
	case strings.TrimSpace(o.Model) == "":
		return nil, cfgErr("LLM_MODEL is empty")
	case o.MaxTokens <= 0:
		return nil, cfgErr("LLM_MAX_TOKENS must be positive")
	case o.Timeout < 0:
		return nil, cfgErr("LLM_TIMEOUT_SECONDS must not be negative")
	}
	if o.ToolChoice == "" {
		o.ToolChoice = "auto"
	}
	if o.ToolChoice != "auto" && o.ToolChoice != "forced" {
		return nil, cfgErr("LLM_TOOL_CHOICE must be auto or forced")
	}
	if _, ok := validEfforts[o.Effort]; !ok && o.Effort != "" {
		return nil, cfgErr("LLM_EFFORT must be one of low, medium, high, xhigh, max")
	}
	// WithMaxRetries(0): the service owns the retry policy (one repair call) and
	// writes one audit row per call. SDK retries on 429/5xx/timeouts would make
	// extra, unaudited, billable requests.
	opts := []option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(0)}
	if o.Timeout > 0 {
		opts = append(opts, option.WithRequestTimeout(o.Timeout))
	}
	opts = append(opts, ro...)
	return &AnthropicModel{client: anthropic.NewClient(opts...), o: o}, nil
}

func (m *AnthropicModel) params(req Request) anthropic.MessageNewParams {
	system := make([]anthropic.TextBlockParam, len(req.System))
	for i, s := range req.System {
		system[i] = anthropic.TextBlockParam{Text: s}
	}
	if n := len(system); n > 0 {
		// One breakpoint on the last system block caches tools + system, the
		// static part of every call. The brief comes after it.
		system[n-1].CacheControl = anthropic.NewCacheControlEphemeralParam()
	}
	tool := anthropic.ToolParam{
		Name:        req.Tool.Name,
		Description: anthropic.String(req.Tool.Description),
		InputSchema: inputSchema(req.Tool.Schema),
	}
	choice := anthropic.ToolChoiceUnionParam{OfAuto: &anthropic.ToolChoiceAutoParam{}}
	if m.o.ToolChoice == "forced" {
		choice = anthropic.ToolChoiceUnionParam{OfTool: &anthropic.ToolChoiceToolParam{Name: req.Tool.Name}}
	}
	p := anthropic.MessageNewParams{
		Model:      anthropic.Model(m.o.Model),
		MaxTokens:  int64(m.o.MaxTokens),
		System:     system,
		Tools:      []anthropic.ToolUnionParam{{OfTool: &tool}},
		ToolChoice: choice,
		Messages:   []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(req.User))},
	}
	if m.o.Effort != "" {
		p.OutputConfig = anthropic.OutputConfigParam{Effort: validEfforts[m.o.Effort]}
	}
	return p
}

// inputSchema splits a JSON Schema into the SDK's typed fields; everything
// else ($defs, additionalProperties, description) rides along as extra fields.
func inputSchema(s map[string]any) anthropic.ToolInputSchemaParam {
	out := anthropic.ToolInputSchemaParam{Properties: s["properties"], ExtraFields: map[string]any{}}
	switch r := s["required"].(type) {
	case []string:
		out.Required = r
	case []any:
		for _, v := range r {
			if str, ok := v.(string); ok {
				out.Required = append(out.Required, str)
			}
		}
	}
	for k, v := range s {
		switch k {
		case "type", "properties", "required", "$schema":
		default:
			out.ExtraFields[k] = v
		}
	}
	return out
}

// Call implements Model. With onDelta == nil it makes one plain request;
// otherwise it streams and forwards each piece of the tool input JSON.
func (m *AnthropicModel) Call(ctx context.Context, req Request, onDelta func(string)) (Response, error) {
	start := time.Now()
	params := m.params(req)
	var resp Response
	var err error
	if onDelta == nil {
		resp, err = m.plain(ctx, params, req.Tool.Name)
	} else {
		resp, err = m.stream(ctx, params, req.Tool.Name, onDelta)
	}
	if err != nil {
		return Response{}, m.wrap(ctx, err)
	}
	resp.Latency = time.Since(start)
	return resp, nil
}

func (m *AnthropicModel) plain(ctx context.Context, params anthropic.MessageNewParams, tool string) (Response, error) {
	msg, err := m.client.Messages.New(ctx, params)
	if err != nil {
		return Response{}, err
	}
	r := summarize(msg)
	for _, block := range msg.Content {
		if tu, ok := block.AsAny().(anthropic.ToolUseBlock); ok && tu.Name == tool {
			r.ToolInput = string(tu.Input)
			break
		}
	}
	return r, nil
}

func (m *AnthropicModel) stream(ctx context.Context, params anthropic.MessageNewParams, tool string, onDelta func(string)) (Response, error) {
	// Without this the API holds each tool-input parameter until it is whole, so
	// the copy would appear field by field. The price is that it no longer
	// checks the JSON: what arrives may be cut off or malformed. We already keep
	// the raw text and let the stop reason and the strict decoder judge it.
	for _, t := range params.Tools {
		if t.OfTool != nil {
			t.OfTool.EagerInputStreaming = anthropic.Bool(true)
		}
	}
	st := m.client.Messages.NewStreaming(ctx, params)
	defer st.Close()
	var msg anthropic.Message
	var raw strings.Builder
	toolIdx, sawTool := int64(-1), false
	for st.Next() {
		ev := st.Current()
		if err := msg.Accumulate(ev); err != nil {
			return Response{}, fmt.Errorf("accumulate stream: %w", err)
		}
		switch e := ev.AsAny().(type) {
		case anthropic.ContentBlockStartEvent:
			if !sawTool && e.ContentBlock.Type == "tool_use" && e.ContentBlock.Name == tool {
				toolIdx, sawTool = e.Index, true
			}
		case anthropic.ContentBlockDeltaEvent:
			if d, ok := e.Delta.AsAny().(anthropic.InputJSONDelta); ok && sawTool && e.Index == toolIdx {
				raw.WriteString(d.PartialJSON)
				onDelta(d.PartialJSON)
			}
		}
	}
	if err := st.Err(); err != nil {
		return Response{}, err
	}
	r := summarize(&msg)
	switch {
	case raw.Len() > 0:
		r.ToolInput = raw.String()
	case sawTool:
		r.ToolInput = "{}" // a tool call with no arguments
	}
	return r, nil
}

func summarize(msg *anthropic.Message) Response {
	return Response{
		Stop:  mapStop(msg.StopReason),
		Model: string(msg.Model),
		Usage: Usage{
			Input:         int(msg.Usage.InputTokens),
			Output:        int(msg.Usage.OutputTokens),
			CacheRead:     int(msg.Usage.CacheReadInputTokens),
			CacheCreation: int(msg.Usage.CacheCreationInputTokens),
		},
	}
}

func mapStop(s anthropic.StopReason) StopReason {
	switch s {
	case anthropic.StopReasonToolUse:
		return StopToolUse
	case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence:
		return StopEnd
	case anthropic.StopReasonMaxTokens:
		return StopMaxTokens
	case anthropic.StopReasonRefusal:
		return StopRefusal
	default:
		return StopOther
	}
}

// wrap turns SDK and transport errors into ErrProvider (or ErrConfig for a
// forced tool choice the model refuses). Context errors pass through. The
// text carries status and request id only: never the key, never the prompt.
func (m *AnthropicModel) wrap(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		msg, _ := cutRunes(ae.Message, 300)
		if m.o.ToolChoice == "forced" && ae.StatusCode == 400 && strings.Contains(ae.Message, "tool_choice") && strings.Contains(ae.Message, "not supported") {
			return fmt.Errorf("%w: model %q does not accept forced tool use; set LLM_TOOL_CHOICE=auto (provider said: %s)", ErrConfig, m.o.Model, msg)
		}
		return fmt.Errorf("%w: anthropic status %d (request %s): %s", ErrProvider, ae.StatusCode, ae.RequestID, msg)
	}
	text, _ := cutRunes(err.Error(), 300)
	return fmt.Errorf("%w: %s", ErrProvider, text)
}

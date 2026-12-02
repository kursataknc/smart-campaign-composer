// Package llm turns a brief into a validated segment rule and validated
// campaign copy. The model is an untrusted transport (Model); Service owns all
// policy: parse, validate, repair once, stop reasons, audit records.
package llm

import (
	"context"
	"errors"
	"time"
)

// Kind says which job a call does; it is also the llm_calls.kind value.
type Kind string

const (
	KindSegment Kind = "segment"
	KindContent Kind = "content"
)

// ToolSpec is the single tool offered to the model.
type ToolSpec struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Prior is the one repair attempt's feedback: what the model said and why it
// was rejected.
type Prior struct {
	ToolInput string
	Errors    []string
}

// Request is one model call. System blocks are sent in order; the transport
// puts the prompt-cache breakpoint on the last one. User is already built by
// the service (the brief is JSON-quoted there). Prior is set only on the repair call.
type Request struct {
	Kind   Kind
	System []string
	Tool   ToolSpec
	User   string
	Prior  *Prior
}

// StopReason is the normalized reason a model call ended.
type StopReason string

const (
	StopToolUse   StopReason = "tool_use"
	StopEnd       StopReason = "end_turn"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
	StopOther     StopReason = "other"
)

// Usage is token accounting for one call.
type Usage struct {
	Input, Output, CacheRead, CacheCreation int
}

// Response is what a transport returns. ToolInput is the raw text of the tool
// call's JSON input, "" when the model made none. It is untrusted.
type Response struct {
	ToolInput string
	Stop      StopReason
	Usage     Usage
	Model     string
	Latency   time.Duration
}

// Model is the transport seam. onDelta, when not nil, receives the tool input
// JSON as it streams in; implementations must still return the full Response.
type Model interface {
	Call(ctx context.Context, req Request, onDelta func(partialJSON string)) (Response, error)
}

// Errors the service returns. All are visible to the user; none is retried
// silently.
var (
	ErrRefused       = errors.New("the model declined this request")
	ErrTruncated     = errors.New("the model's answer was cut off (max tokens)")
	ErrInvalidOutput = errors.New("the model's answer was invalid after one repair attempt")
	ErrBriefTooLong  = errors.New("the brief is too long")
	ErrProvider      = errors.New("the model provider failed")
	ErrConfig        = errors.New("invalid LLM configuration")
)

// CallRecord is one row of the audit trail (llm_calls).
type CallRecord struct {
	CampaignID       string // "" when the call belongs to no campaign
	Kind             Kind
	Model            string
	RawResponse      string // the tool input exactly as received, may be malformed
	Stop             StopReason
	ValidationErrors []string
	Repaired         bool // true on the repair call's record
	Usage            Usage
	Latency          time.Duration
}

// Recorder stores audit records.
type Recorder interface {
	Record(ctx context.Context, rec CallRecord) error
}

// ErrBriefEmpty is returned for a blank brief; no model call is made.
var ErrBriefEmpty = errors.New("the brief is empty")

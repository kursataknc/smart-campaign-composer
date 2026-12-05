package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"smartcampaign/internal/segment"
)

// Config names the model for audit records when a transport does not report one.
type Config struct {
	Model string
}

// Service owns all policy over a Model: prompts, validation, the single
// repair attempt, stop reasons and audit records.
type Service struct {
	model Model
	rec   Recorder
	cfg   Config
}

// NewService wires a model and a recorder.
func NewService(m Model, r Recorder, cfg Config) *Service {
	return &Service{model: m, rec: r, cfg: cfg}
}

// SegmentOutcome is a validated rule. RuleJSON is encoded from the parsed
// tree (segment.Marshal), never copied from the model's text.
type SegmentOutcome struct {
	Rule     segment.Node
	RuleJSON []byte
	Repaired bool
}

// Segment turns a brief into a validated rule, or into an UnsupportedError
// when the model says no rule fits: at most two model calls.
func (s *Service) Segment(ctx context.Context, campaignID, brief string, cat segment.Catalog) (SegmentOutcome, error) {
	if err := checkBrief(brief); err != nil {
		return SegmentOutcome{}, err
	}
	req := Request{
		Kind:   KindSegment,
		System: []string{segmentSystem, catalogSystem(cat)},
		Tool: ToolSpec{
			Name:        ToolSegment,
			Description: "Emit the audience segment rule for the brief.",
			Schema:      segmentToolSchema(),
		},
		User: briefUser(brief),
	}
	var node segment.Node
	var reason string
	validate := func(raw string) []string {
		if r, claimed, problems := parseUnsupported(raw); claimed {
			reason = r
			return problems
		}
		n, err := segment.Parse([]byte(raw))
		if err == nil {
			err = errors.Join(segment.Validate(n), segment.CheckCatalog(n, cat))
		}
		if err != nil {
			return feedbackLines(err)
		}
		node = n
		return nil
	}
	_, repaired, err := s.run(ctx, campaignID, req, nil, nil, validate)
	if err != nil {
		return SegmentOutcome{}, err
	}
	if reason != "" {
		return SegmentOutcome{}, &UnsupportedError{Reason: reason, Repaired: repaired}
	}
	b, err := segment.Marshal(node)
	if err != nil { // unreachable: node passed Validate
		return SegmentOutcome{}, fmt.Errorf("llm: encode validated rule: %w", err)
	}
	return SegmentOutcome{Rule: node, RuleJSON: b, Repaired: repaired}, nil
}

// run makes the first call and, if its answer is unusable, exactly one repair
// call. validate returns the problems with a raw tool input, nil when it is
// good (and may keep the parsed value). onRetry fires before the repair call.
// A refusal, a cut-off answer or a provider failure ends the run at once.
func (s *Service) run(ctx context.Context, campaignID string, req Request, onDelta func(string), onRetry func(), validate func(raw string) []string) (string, bool, error) {
	raw, errs, err := s.attempt(ctx, campaignID, req, onDelta, false, validate)
	if err != nil || len(errs) == 0 {
		return raw, false, err
	}
	if onRetry != nil {
		onRetry()
	}
	if err := ctx.Err(); err != nil { // the consumer left: do not start another call
		return "", true, err
	}
	repair := repairRequest(req, Prior{ToolInput: raw, Errors: errs})
	raw, errs, err = s.attempt(ctx, campaignID, repair, onDelta, true, validate)
	if err != nil {
		return "", true, err
	}
	if len(errs) > 0 {
		return "", true, fmt.Errorf("%w: %s", ErrInvalidOutput, strings.Join(errs, "; "))
	}
	return raw, true, nil
}

// attempt is one model call plus its audit record. It returns the raw tool
// input and the problems with it, or a terminal error.
func (s *Service) attempt(ctx context.Context, campaignID string, req Request, onDelta func(string), repaired bool, validate func(string) []string) (string, []string, error) {
	start := time.Now()
	resp, err := s.model.Call(ctx, req, onDelta)
	rec := CallRecord{CampaignID: campaignID, Kind: req.Kind, Model: s.cfg.Model, Repaired: repaired}
	if err != nil {
		rec.Latency = time.Since(start)
		rec.ValidationErrors = []string{"model call failed: " + err.Error()}
		if rerr := s.record(ctx, rec); rerr != nil {
			return "", nil, recordErr(rerr)
		}
		if ctx.Err() != nil || errors.Is(err, ErrProvider) || errors.Is(err, ErrConfig) {
			return "", nil, err
		}
		return "", nil, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	if resp.Model != "" {
		rec.Model = resp.Model
	}
	rec.RawResponse, rec.Stop, rec.Usage, rec.Latency = resp.ToolInput, resp.Stop, resp.Usage, resp.Latency
	if rec.Latency == 0 {
		rec.Latency = time.Since(start)
	}

	var terminal error
	var errs []string
	switch resp.Stop {
	case StopRefusal:
		terminal, errs = ErrRefused, []string{"the model refused"}
	case StopMaxTokens, StopOther:
		terminal, errs = ErrTruncated, []string{"the answer ended early (" + string(resp.Stop) + ")"}
	default:
		if strings.TrimSpace(resp.ToolInput) == "" {
			errs = []string{"you must answer by calling the tool " + req.Tool.Name}
		} else {
			errs = validate(resp.ToolInput)
		}
	}
	rec.ValidationErrors = errs
	if rerr := s.record(ctx, rec); rerr != nil {
		return "", nil, recordErr(rerr)
	}
	if terminal != nil {
		return "", nil, terminal
	}
	return resp.ToolInput, errs, nil
}

func recordErr(err error) error { return fmt.Errorf("llm: audit record failed: %w", err) }

// record writes the audit row even when ctx was cancelled (a client that
// disconnects mid-stream must not erase the record of a call we paid for).
func (s *Service) record(ctx context.Context, rec CallRecord) error {
	return s.rec.Record(context.WithoutCancel(ctx), rec)
}

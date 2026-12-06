//go:build live

// The billed evaluation. Run through `make eval-live`; make test and CI never
// pass -tags live. It records what the model did and grades it; it only fails
// when the run itself cannot be trusted.
//
//	EVAL_MODELS    comma separated, default haiku then sonnet (cheap one first)
//	EVAL_RUNS      runs per brief, default 3
//	EVAL_MAX_USD   cap for this invocation, default 3
//	EVAL_HOLDOUT   "" skips the held-out briefs, "only" runs just those
//	EVAL_OUT       result file, required
//	EVAL_COMMIT    recorded in the result file
package llm_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/config"
	"smartcampaign/internal/content"
	"smartcampaign/internal/evalrun"
	"smartcampaign/internal/llm"
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// selected keeps the held-out briefs apart: they are run once, by themselves,
// after the prompt is final.
func selected(c evalrun.Case, holdoutOnly bool) bool {
	return c.Holdout == holdoutOnly
}

func calls(t *testing.T, model string, recs []llm.CallRecord, b *evalrun.Budget) []evalrun.CallResult {
	t.Helper()
	out := []evalrun.CallResult{}
	for i, r := range recs {
		usd, err := evalrun.Cost(model, r.Usage)
		if err != nil {
			t.Fatal(err)
		}
		b.Spent += usd
		out = append(out, evalrun.CallResult{
			Kind: string(r.Kind), FirstAttempt: i == 0, Valid: len(r.ValidationErrors) == 0, Stop: string(r.Stop),
			Errors: r.ValidationErrors, Usage: r.Usage, LatencyMS: r.Latency.Milliseconds(), USD: usd, ToolInput: r.RawResponse,
		})
	}
	return out
}

func TestLive_Eval(t *testing.T) {
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Skip("ANTHROPIC_API_KEY is not set")
	}
	out := os.Getenv("EVAL_OUT")
	if out == "" {
		t.Fatal("EVAL_OUT is required")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatalf("%s exists: results are not overwritten", out)
	}
	runs, err := strconv.Atoi(envOr("EVAL_RUNS", "3"))
	if err != nil || runs < 1 {
		t.Fatal("EVAL_RUNS must be a positive number")
	}
	max, err := strconv.ParseFloat(envOr("EVAL_MAX_USD", "3"), 64)
	if err != nil || max <= 0 {
		t.Fatal("EVAL_MAX_USD must be a positive number")
	}
	cat, cases, err := evalrun.LoadCases("../../testdata/eval/briefs.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LLM_MODE", "anthropic")
	cfg, err := config.LoadLLM()
	if err != nil {
		t.Fatal(err)
	}
	budget := &evalrun.Budget{Max: max}
	report := &evalrun.Report{
		Date: time.Now().Format("2006-01-02"), Commit: os.Getenv("EVAL_COMMIT"),
		Effort: cfg.Effort, MaxTokens: cfg.MaxTokens, Runs: runs,
	}
	save := func() {
		report.SpentUSD = budget.Spent
		if err := report.Write(out); err != nil {
			t.Fatal(err)
		}
	}
	infraInARow := 0
	add := func(r evalrun.CaseResult) {
		report.Results = append(report.Results, r)
		if r.Grade == "infra" {
			infraInARow++
		} else {
			infraInARow = 0
		}
		save()
		t.Logf("%s run %d %s %s: %s (spent $%.4f)", r.Model, r.Run, r.Case, r.Stage, r.Grade, budget.Spent)
	}

	holdoutOnly, err := evalrun.ParseHoldout(os.Getenv("EVAL_HOLDOUT"))
	if err != nil {
		t.Fatal(err) // before any call: the run is billed
	}
	for _, model := range strings.Split(envOr("EVAL_MODELS", "claude-haiku-5-5,claude-sonnet-5-5"), ",") {
		for run := 1; run <= runs; run++ {
			for _, c := range cases {
				if !selected(c, holdoutOnly) {
					continue
				}
				// Segment and content, each with its one repair.
				if !budget.Allows(model, 4, cfg.MaxTokens) {
					report.StopReason = "budget: the next case could pass the cap"
					save()
					t.Fatal(report.StopReason)
				}
				if infraInARow >= 3 {
					report.StopReason = "three provider failures in a row"
					save()
					t.Fatal(report.StopReason)
				}
				mc := cfg
				mc.Model = model
				base := evalrun.CaseResult{Case: c.ID, Group: c.Group, Holdout: c.Holdout, Model: model, Run: run}
				rec := &llm.MemoryRecorder{}
				svc, err := llm.New(mc, rec)
				if err != nil {
					t.Fatal(err)
				}

				seg, serr := svc.Segment(context.Background(), "", c.Brief, cat)
				r := base
				r.Stage, r.Repaired = "segment", len(rec.Records()) > 1
				if serr != nil {
					r.Grade, r.Error = evalrun.Grade(c.Expect, nil, serr), serr.Error()
				} else {
					r.Grade, r.Rule = evalrun.Grade(c.Expect, &seg.Rule, nil), seg.RuleJSON
				}
				r.Calls = calls(t, model, rec.Records(), budget)
				add(r)
				if !c.Content || serr != nil {
					continue
				}

				done := len(rec.Records())
				req := llm.ContentRequest{Brief: c.Brief, Audience: llm.Audience{Size: 1200, RuleJSON: seg.RuleJSON}, Worst: content.WorstCase{MaxFirstNameRunes: 20}}
				r = base
				r.Stage, r.Grade = "content", "unexpected_error"
				for ev := range svc.StreamContent(context.Background(), req) {
					switch ev.Kind {
					case llm.EventPreview:
						r.Previews++
					case llm.EventFinal:
						r.Grade = "ok"
						r.Content = map[string]string{"sms_body": ev.Partial.SMSBody, "email_subject": ev.Partial.EmailSubject, "email_body": ev.Partial.EmailBody}
					case llm.EventError:
						r.Grade, r.Error = evalrun.Grade(evalrun.Expect{Outcome: "rule_or_error"}, nil, ev.Err), ev.Err.Error()
					}
				}
				after := rec.Records()[done:]
				r.Repaired = len(after) > 1
				r.Calls = calls(t, model, after, budget)
				add(r)
			}
		}
	}
	report.Complete = true
	save()
	for _, s := range report.Summary {
		t.Logf("%+v", s)
	}
	t.Logf("spent $%.4f, wrote %s", budget.Spent, out)
}

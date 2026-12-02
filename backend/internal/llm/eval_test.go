package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

// minFixtures guards against the eval set silently shrinking (a failed glob or
// a deleted file would otherwise make the test pass on nothing).
const minFixtures = 19

type fixture struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Brief   string `json:"brief"`
	Catalog *struct {
		Cities, Languages, Categories []string
	} `json:"catalog"`
	Worst struct {
		MaxFirstNameRunes int `json:"max_first_name_runes"`
	} `json:"worst"`
	Steps []struct {
		Stop      string          `json:"stop"`
		ToolInput json.RawMessage `json:"tool_input"`
	} `json:"steps"`
	Expect struct {
		Outcome  string              `json:"outcome"`
		ErrorIs  string              `json:"error_is"`
		Calls    int                 `json:"calls"`
		Repaired bool                `json:"repaired"`
		Rule     json.RawMessage     `json:"rule"`
		Final    map[string]string   `json:"final"`
		Mentions []string            `json:"mentions"`
		Contains map[string][]string `json:"request_user_contains"`
		Excludes map[string][]string `json:"request_user_excludes"`
	} `json:"expect"`
}

var sentinels = map[string]error{
	"ErrInvalidOutput": llm.ErrInvalidOutput, "ErrTruncated": llm.ErrTruncated, "ErrRefused": llm.ErrRefused,
	"ErrBriefTooLong": llm.ErrBriefTooLong, "ErrProvider": llm.ErrProvider,
}

var stops = map[string]llm.StopReason{
	"tool_use": llm.StopToolUse, "end_turn": llm.StopEnd, "max_tokens": llm.StopMaxTokens, "refusal": llm.StopRefusal,
}

// rawText returns the model text a fixture step stands for: a JSON string is
// taken literally (so malformed text can be written), anything else is the
// compact JSON itself.
func rawText(t *testing.T, m json.RawMessage) string {
	t.Helper()
	m = bytes.TrimSpace(m)
	if len(m) == 0 {
		return ""
	}
	if m[0] == '"' {
		var s string
		if err := json.Unmarshal(m, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, m); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func chunk(s string, n int) []string {
	var out []string
	r := []rune(s)
	for i := 0; i < len(r); i += n {
		out = append(out, string(r[i:min(i+n, len(r))]))
	}
	return out
}

func TestEval_Fixtures(t *testing.T) {
	files, err := filepath.Glob("../../testdata/llm/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < minFixtures {
		t.Fatalf("found %d fixtures, want at least %d", len(files), minFixtures)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var fx fixture
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fx); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Run(strings.TrimSuffix(filepath.Base(f), ".json"), func(t *testing.T) { runFixture(t, fx) })
	}
}

func runFixture(t *testing.T, fx fixture) {
	if fx.Expect.Outcome != "ok" && fx.Expect.Outcome != "error" {
		t.Fatalf("fixture needs expect.outcome ok|error, got %q", fx.Expect.Outcome)
	}
	if fx.Expect.Calls == 0 {
		t.Fatalf("fixture needs expect.calls")
	}
	cat := segment.Catalog{Cities: []string{"Ankara", "Istanbul", "Izmir"}, Languages: []string{"en", "tr"}, Categories: []string{"electronics", "shoes"}}
	if fx.Catalog != nil {
		cat = segment.Catalog{Cities: fx.Catalog.Cities, Languages: fx.Catalog.Languages, Categories: fx.Catalog.Categories}
	}
	var steps []llm.Step
	for _, s := range fx.Steps {
		stop, ok := stops[s.Stop]
		if !ok {
			t.Fatalf("unknown stop %q", s.Stop)
		}
		in := rawText(t, s.ToolInput)
		steps = append(steps, llm.Step{Resp: llm.Response{ToolInput: in, Stop: stop, Model: "fixture"}, Deltas: chunk(in, 16)})
	}
	model := llm.NewFakeModel(steps...)
	rec := &llm.MemoryRecorder{}
	svc := llm.NewService(model, rec, llm.Config{Model: "fixture"})

	var gotErr error
	var repaired bool
	switch fx.Kind {
	case "segment":
		out, err := svc.Segment(context.Background(), "", fx.Brief, cat)
		gotErr, repaired = err, out.Repaired
		if err == nil {
			wantRule := rawText(t, fx.Expect.Rule)
			var a, b any
			if err := json.Unmarshal(out.RuleJSON, &a); err != nil {
				t.Fatalf("RuleJSON is not JSON: %s", out.RuleJSON)
			}
			_ = json.Unmarshal([]byte(wantRule), &b)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("rule = %s, want %s", out.RuleJSON, wantRule)
			}
			if _, perr := segment.Parse(out.RuleJSON); perr != nil {
				t.Fatalf("the returned rule must parse: %v", perr)
			}
		}
	case "content":
		req := llm.ContentRequest{Brief: fx.Brief, Audience: llm.Audience{Size: 100}, Worst: content.WorstCase{MaxFirstNameRunes: fx.Worst.MaxFirstNameRunes}}
		var last llm.ContentEvent
		finals := 0
		for ev := range svc.StreamContent(context.Background(), req) {
			if last.Kind == llm.EventFinal || last.Kind == llm.EventError {
				t.Fatalf("event %q after a terminal event", ev.Kind)
			}
			if ev.Kind == llm.EventFinal {
				finals++
			}
			last = ev
		}
		if last.Kind == llm.EventError {
			gotErr = last.Err
			if finals != 0 {
				t.Fatalf("an errored stream must not contain a final event")
			}
		} else if last.Kind != llm.EventFinal || last.Final == nil {
			t.Fatalf("stream ended with %q", last.Kind)
		} else {
			repaired = last.Repaired
			c := last.Final.Content()
			got := map[string]string{"sms_body": c.SMSBody, "email_subject": c.EmailSubject, "email_body": c.EmailBody}
			if !reflect.DeepEqual(got, fx.Expect.Final) {
				t.Fatalf("final = %v, want %v", got, fx.Expect.Final)
			}
		}
	default:
		t.Fatalf("unknown kind %q", fx.Kind)
	}

	if fx.Expect.Outcome == "ok" && gotErr != nil {
		t.Fatalf("want ok, got error: %v", gotErr)
	}
	if fx.Expect.Outcome == "error" {
		if gotErr == nil {
			t.Fatalf("want an error, got success")
		}
		want, ok := sentinels[fx.Expect.ErrorIs]
		if !ok {
			t.Fatalf("fixture error_is %q is not a known sentinel", fx.Expect.ErrorIs)
		}
		if !errors.Is(gotErr, want) {
			t.Fatalf("error = %v, want %s", gotErr, fx.Expect.ErrorIs)
		}
		for _, m := range fx.Expect.Mentions {
			if !strings.Contains(gotErr.Error(), m) {
				t.Errorf("error %q does not mention %q", gotErr, m)
			}
		}
	}
	reqs := model.Requests()
	if len(reqs) != fx.Expect.Calls || len(rec.Records()) != fx.Expect.Calls {
		t.Fatalf("model calls = %d, records = %d, want %d", len(reqs), len(rec.Records()), fx.Expect.Calls)
	}
	if fx.Expect.Outcome == "ok" && repaired != fx.Expect.Repaired {
		t.Fatalf("repaired = %v, want %v", repaired, fx.Expect.Repaired)
	}
	check := func(m map[string][]string, wantIn bool) {
		for k, subs := range m {
			n, err := strconv.Atoi(k)
			if err != nil || n < 1 || n > len(reqs) {
				t.Fatalf("request index %q out of range", k)
			}
			for _, s := range subs {
				if strings.Contains(reqs[n-1].User, s) != wantIn {
					t.Errorf("request %d user text: contains(%q) = %v, want %v\n%s", n, s, !wantIn, wantIn, reqs[n-1].User)
				}
			}
		}
	}
	check(fx.Expect.Contains, true)
	check(fx.Expect.Excludes, false)
	for _, r := range reqs {
		if strings.Contains(strings.Join(r.System, "\n"), fx.Brief) && fx.Brief != "" {
			t.Errorf("the brief must never appear in the system prompt")
		}
	}
	_ = fmt.Sprint
}

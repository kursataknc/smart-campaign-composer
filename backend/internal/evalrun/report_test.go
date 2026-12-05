package evalrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSummarize_infraExcludedFromValidity(t *testing.T) {
	call := func(first bool, usd float64) CallResult {
		return CallResult{FirstAttempt: first, Valid: first, USD: usd}
	}
	r := Report{Results: []CaseResult{
		{Model: "m", Stage: "segment", Grade: "ok", Calls: []CallResult{call(true, 1)}},
		{Model: "m", Stage: "segment", Grade: "wrong_rule", Repaired: true, Calls: []CallResult{{FirstAttempt: true, USD: 1}, {Valid: true, USD: 1}}},
		{Model: "m", Stage: "segment", Grade: "visible_error", Repaired: true, Calls: []CallResult{{FirstAttempt: true, USD: 1}, {USD: 1}}},
		{Model: "m", Stage: "segment", Grade: "infra", Calls: []CallResult{{FirstAttempt: true, USD: 0}}},
		{Model: "m", Stage: "content", Grade: "ok", Calls: []CallResult{call(true, 2)}},
	}}
	want := []Summary{
		{Model: "m", Stage: "content", Cases: 1, OK: 1, FirstValid: 1, USD: 2},
		{Model: "m", Stage: "segment", Cases: 3, OK: 1, FirstValid: 1, Repaired: 2, VisibleError: 1, WrongRule: 1, Infra: 1, USD: 5},
	}
	if got := r.Summarize(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestReportWrite_partialIsMarkedIncomplete(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.json")
	r := Report{Results: []CaseResult{{Case: "a", Grade: "ok"}}}
	if err := r.Write(p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["complete"] != false || len(got["results"].([]any)) != 1 || got["summary"] == nil {
		t.Fatalf("file = %s", data)
	}
	if left, _ := filepath.Glob(p + ".tmp*"); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestSummarize_everyGradeLandsInABucket(t *testing.T) {
	r := Report{Results: []CaseResult{{Model: "m", Stage: "segment", Grade: "unsupported"}}}
	if got := r.Summarize(); len(got) != 1 || got[0].Unsupported != 1 || got[0].Cases != 1 {
		t.Fatalf("%+v", got)
	}
	r.Results[0].Grade = "typo"
	if err := r.Write(filepath.Join(t.TempDir(), "r.json")); err == nil {
		t.Fatal("an unknown grade would vanish from every bucket; Write must refuse")
	}
}

// API error text names the request and the account, and result files are
// committed without being edited by hand.
func TestReportWrite_redactsAccountIdentifiers(t *testing.T) {
	const leak = "POST: 529 (Request-ID: req_011AbCdEfGhIjKlMnOpQrStU) (Workspace-ID: wrkspc_01AbCdEfGhIjKlMnOpQrStUv)"
	p := filepath.Join(t.TempDir(), "r.json")
	r := Report{StopReason: leak, Results: []CaseResult{{Case: "a", Grade: "infra", Error: leak, Calls: []CallResult{{Errors: []string{leak}}}}}}
	if err := r.Write(p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(data); strings.Contains(s, "req_011") || strings.Contains(s, "wrkspc_01") || !strings.Contains(s, "529") {
		t.Fatalf("%s", s)
	}
}

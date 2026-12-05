package evalrun

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"

	"smartcampaign/internal/llm"
)

// CallResult is one billed model call.
type CallResult struct {
	Kind         string    `json:"kind"`
	FirstAttempt bool      `json:"first_attempt"`
	Valid        bool      `json:"valid"`
	Stop         string    `json:"stop"`
	Errors       []string  `json:"errors,omitempty"`
	Usage        llm.Usage `json:"usage"`
	LatencyMS    int64     `json:"latency_ms"`
	USD          float64   `json:"usd"`
	ToolInput    string    `json:"tool_input"`
}

// CaseResult is one stage ("segment" or "content") of one run of one brief.
type CaseResult struct {
	Case     string            `json:"case"`
	Group    string            `json:"group"`
	Holdout  bool              `json:"holdout,omitempty"`
	Model    string            `json:"model"`
	Run      int               `json:"run"`
	Stage    string            `json:"stage"`
	Grade    string            `json:"grade"`
	Error    string            `json:"error,omitempty"`
	Repaired bool              `json:"repaired"`
	Rule     json.RawMessage   `json:"rule,omitempty"`
	Content  map[string]string `json:"content,omitempty"`
	Previews int               `json:"previews,omitempty"`
	Calls    []CallResult      `json:"calls"`
}

// Report is the committed result file.
type Report struct {
	Date       string       `json:"date"`
	Commit     string       `json:"commit"`
	Effort     string       `json:"effort"`
	MaxTokens  int          `json:"max_tokens"`
	Runs       int          `json:"runs"`
	Complete   bool         `json:"complete"`
	StopReason string       `json:"stop_reason,omitempty"`
	SpentUSD   float64      `json:"spent_usd"`
	Summary    []Summary    `json:"summary"`
	Results    []CaseResult `json:"results"`
}

// accountID matches the ids scripts/scrub-sessions.sh flags.
var accountID = regexp.MustCompile(`(wrkspc|req)_[0-9][A-Za-z0-9]{15,}`)

// grades is every value CaseResult.Grade may have.
var grades = []string{"ok", "unsupported", "visible_error", "wrong_rule", "unexpected_error", "infra"}

// Summary counts one model and stage. Infra results are outside every other
// count except cost: a 429 says nothing about the model.
type Summary struct {
	Model        string  `json:"model"`
	Stage        string  `json:"stage"`
	Cases        int     `json:"cases"`
	OK           int     `json:"ok"`
	FirstValid   int     `json:"first_valid"`
	Repaired     int     `json:"repaired"`
	Unsupported  int     `json:"unsupported"`
	VisibleError int     `json:"visible_error"`
	WrongRule    int     `json:"wrong_rule"`
	Unexpected   int     `json:"unexpected_error"`
	Infra        int     `json:"infra"`
	USD          float64 `json:"usd"`
}

// Summarize returns the counts, sorted by model and stage.
func (r *Report) Summarize() []Summary {
	by := map[[2]string]*Summary{}
	for _, c := range r.Results {
		k := [2]string{c.Model, c.Stage}
		s := by[k]
		if s == nil {
			s = &Summary{Model: c.Model, Stage: c.Stage}
			by[k] = s
		}
		for _, call := range c.Calls {
			s.USD += call.USD
		}
		if c.Grade == "infra" {
			s.Infra++
			continue
		}
		s.Cases++
		if len(c.Calls) > 0 && c.Calls[0].Valid {
			s.FirstValid++
		}
		if c.Repaired {
			s.Repaired++
		}
		switch c.Grade {
		case "ok":
			s.OK++
		case "unsupported":
			s.Unsupported++
		case "visible_error":
			s.VisibleError++
		case "wrong_rule":
			s.WrongRule++
		case "unexpected_error":
			s.Unexpected++
		}
	}
	out := make([]Summary, 0, len(by))
	for _, s := range by {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Summary) int { return cmp.Or(cmp.Compare(a.Model, b.Model), cmp.Compare(a.Stage, b.Stage)) })
	return out
}

// Write saves the report with its summary, through a temporary file, so a
// killed run leaves the last complete state.
func (r *Report) Write(path string) error {
	for _, c := range r.Results {
		if !slices.Contains(grades, c.Grade) {
			return fmt.Errorf("evalrun: case %s has unknown grade %q", c.Case, c.Grade)
		}
	}
	r.Summary = r.Summarize()
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("evalrun: encode report: %w", err)
	}
	// Provider error text names the request and the account.
	data = accountID.ReplaceAll(data, []byte("${1}_redacted"))
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("evalrun: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("evalrun: %w", err)
	}
	return nil
}

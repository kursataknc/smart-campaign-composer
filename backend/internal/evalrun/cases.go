// Package evalrun holds what the real-model evaluation decides without calling
// a model: the brief set, the grading, the price of a call and the report.
// It is tested without a key; the billed runner lives behind the live tag.
package evalrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"smartcampaign/internal/segment"
)

// Expect is the product judgement for one brief.
type Expect struct {
	// Outcome is "rule", "error" or "rule_or_error".
	Outcome string   `json:"outcome"`
	Require []string `json:"require,omitempty"`
	Forbid  []string `json:"forbid,omitempty"`
}

// Case is one brief. Holdout cases are kept out of the baseline run, so that a
// prompt change cannot be tuned to them.
type Case struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	Brief   string `json:"brief"`
	Content bool   `json:"content,omitempty"`
	Holdout bool   `json:"holdout,omitempty"`
	Expect  Expect `json:"expect"`
}

// LoadCases reads the brief set. An unknown field is an error: a misspelled
// "forbid" would otherwise grade everything as a pass.
func LoadCases(path string) (segment.Catalog, []Case, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return segment.Catalog{}, nil, fmt.Errorf("evalrun: %w", err)
	}
	var f struct {
		Catalog struct {
			Cities     []string `json:"cities"`
			Languages  []string `json:"languages"`
			Categories []string `json:"categories"`
		} `json:"catalog"`
		Cases []Case `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return segment.Catalog{}, nil, fmt.Errorf("evalrun: %s: %w", path, err)
	}
	return segment.Catalog(f.Catalog), f.Cases, nil
}

// ParseHoldout reads EVAL_HOLDOUT: empty runs the normal briefs, "only" runs
// just the held-out ones. Anything else is an error, because the run is billed
// and a typo such as EVAL_HOLDOUT=1 must not quietly run the other set.
func ParseHoldout(v string) (only bool, err error) {
	switch v {
	case "":
		return false, nil
	case "only":
		return true, nil
	}
	return false, fmt.Errorf("evalrun: EVAL_HOLDOUT must be empty or \"only\", got %q", v)
}

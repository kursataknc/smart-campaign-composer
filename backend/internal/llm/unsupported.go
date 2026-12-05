package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"smartcampaign/internal/segment"
)

// MaxReasonRunes bounds the model's explanation of an unsupported brief.
const MaxReasonRunes = 200

// ErrUnsupported means the model said the brief asks for an audience the rule
// language cannot express. It is an answer, not a failure of the model.
var ErrUnsupported = errors.New("the brief asks for something the audience rule cannot express")

// UnsupportedError carries the model's explanation. The explanation is model
// text, so Error() leaves it out: errors end up in logs, the reason does not.
type UnsupportedError struct {
	Reason   string
	Repaired bool
}

func (e *UnsupportedError) Error() string { return ErrUnsupported.Error() }

// Is makes errors.Is(err, ErrUnsupported) work.
func (e *UnsupportedError) Is(target error) bool { return target == ErrUnsupported }

// segmentToolSchema is the rule schema plus, at the root only, the way to say
// that no rule fits. segment.Parse knows nothing about it and rejects the key,
// so it can never be stored or compiled.
func segmentToolSchema() map[string]any {
	s := segment.JSONSchema()
	props := maps.Clone(s["properties"].(map[string]any))
	props["unsupported"] = map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"reason"},
		"description":          "Use instead of a rule, never together with one, when any part of the brief's audience cannot be expressed.",
		"properties": map[string]any{
			"reason": map[string]any{"type": "string", "maxLength": MaxReasonRunes},
		},
	}
	s["properties"] = props
	s["description"] = "Exactly one of: and, or, not, a condition (field+op+value), exists, not_exists, or unsupported."
	return s
}

// parseUnsupported reads a tool input that may be an "unsupported" answer.
// claimed says the input has that key; then problems lists what is wrong with
// it, and a nil list means reason is usable. Nothing is cut or cleaned beyond
// surrounding spaces.
func parseUnsupported(raw string) (reason string, claimed bool, problems []string) {
	var top map[string]json.RawMessage
	if len(raw) > segment.MaxInputBytes || json.Unmarshal([]byte(raw), &top) != nil {
		return "", false, nil // the rule parser reports it
	}
	body, ok := top["unsupported"]
	if !ok {
		return "", false, nil
	}
	bad := func(format string, a ...any) (string, bool, []string) {
		return "", true, []string{fmt.Sprintf(format, a...)}
	}
	if len(top) != 1 {
		return bad("answer either a rule or unsupported, never both and never a partial rule")
	}
	var fields map[string]json.RawMessage
	var s *string
	if json.Unmarshal(body, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["reason"], &s) != nil || s == nil {
		return bad(`unsupported must be an object with exactly one string field, "reason"`)
	}
	// Control, format (bidi, zero width) and line separator characters would
	// let the text show differently from what it says.
	if strings.ContainsFunc(*s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp,
			unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
	}) {
		return bad("reason must be one line of plain text without control or invisible characters")
	}
	reason = strings.TrimSpace(*s)
	if n := utf8.RuneCountInString(reason); n == 0 || n > MaxReasonRunes {
		return bad("reason must be 1 to %d characters", MaxReasonRunes)
	}
	if !strings.ContainsFunc(reason, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return bad("reason must be a sentence")
	}
	return reason, true, nil
}

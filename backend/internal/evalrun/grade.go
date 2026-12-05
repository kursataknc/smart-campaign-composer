package evalrun

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

// Features describes a rule as a sorted set of facts, so that two ways of
// writing the same audience compare equal: neq and not both give "not/...",
// and a negated exists is a not_exists.
func Features(n segment.Node) []string {
	set := map[string]bool{}
	walk(n, false, set)
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

func walk(n segment.Node, negated bool, set map[string]bool) {
	for _, c := range n.And {
		walk(c, negated, set)
	}
	if len(n.Or) > 0 {
		set["or"] = true
		for _, c := range n.Or {
			walk(c, negated, set)
		}
	}
	if n.Not != nil {
		walk(*n.Not, !negated, set)
	}
	if n.Field != "" {
		cond(n.Cond, negated, set)
	}
	relation(n.Exists, negated, set)
	relation(n.NotExists, !negated, set)
}

func relation(r *segment.Relation, absent bool, set map[string]bool) {
	if r == nil {
		return
	}
	kind := "exists:"
	if absent {
		kind = "not_exists:"
	}
	set[kind+r.Relation] = true
	set[fmt.Sprintf("within:%s=%d", r.Relation, r.WithinDays)] = true
	for _, w := range r.Where {
		cond(w, false, set)
	}
}

func cond(c segment.Cond, negated bool, set map[string]bool) {
	name := c.Field
	switch c.Op {
	case "eq", "in":
	case "neq":
		negated = !negated
	default:
		name += "." + c.Op
	}
	prefix := ""
	if negated {
		prefix = "not/"
	}
	values, ok := c.Value.([]any)
	if !ok {
		values = []any{c.Value}
	}
	for _, v := range values {
		set[fmt.Sprintf("%s%s=%v", prefix, name, v)] = true
	}
}

// Grade judges one segment answer. A valid rule is not enough: it has to be
// the audience the brief asked for.
func Grade(e Expect, rule *segment.Node, runErr error) string {
	if runErr != nil {
		switch {
		case errors.Is(runErr, llm.ErrProvider), errors.Is(runErr, llm.ErrConfig),
			errors.Is(runErr, context.Canceled), errors.Is(runErr, context.DeadlineExceeded):
			return "infra"
		}
		if errors.Is(runErr, llm.ErrUnsupported) {
			if e.Outcome == "rule" {
				return "unexpected_error" // a false refusal
			}
			return "unsupported"
		}
		// Only the model failing visibly counts; anything else is our bug.
		visible := errors.Is(runErr, llm.ErrInvalidOutput) || errors.Is(runErr, llm.ErrRefused) || errors.Is(runErr, llm.ErrTruncated)
		if visible && e.Outcome != "rule" {
			return "visible_error"
		}
		return "unexpected_error"
	}
	if rule == nil || e.Outcome == "error" {
		return "wrong_rule"
	}
	have := Features(*rule)
	matches := func(pattern string) bool {
		prefix, wildcard := strings.CutSuffix(pattern, "*")
		return slices.ContainsFunc(have, func(f string) bool {
			return f == pattern || (wildcard && strings.HasPrefix(f, prefix))
		})
	}
	for _, p := range e.Require {
		if !matches(p) {
			return "wrong_rule"
		}
	}
	if slices.ContainsFunc(e.Forbid, matches) {
		return "wrong_rule"
	}
	return "ok"
}

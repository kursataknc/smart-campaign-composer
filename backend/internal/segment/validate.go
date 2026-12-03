package segment

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

const maxReportedErrors = 20

// Validate checks a parsed tree against the allowlist table and the limits.
// It returns every problem it finds (up to a cap), each with a path such as
// "and[1].exists.within_days", wrapped in ErrInvalidSegment, so the caller can
// hand the list back to the model for one repair attempt. The walk stops
// descending once the node limit is exceeded, so cost is bounded by the limits
// and not by the size of the tree it is given.
func Validate(n Node) error {
	v := &validator{}
	v.node(n, "", 1)
	return errors.Join(v.errs...)
}

type validator struct {
	nodes int
	errs  []error
	stop  bool
}

func (v *validator) fail(path, format string, args ...any) {
	if v.stop {
		return
	}
	if len(v.errs) >= maxReportedErrors {
		v.errs = append(v.errs, invalid("too many errors, stopped checking"))
		v.stop = true
		return
	}
	v.errs = append(v.errs, invalid("%s: %s", pathOrRoot(path), fmt.Sprintf(format, args...)))
}

func pathOrRoot(p string) string {
	if p == "" {
		return "rule"
	}
	return p
}

func join(path, part string) string {
	if path == "" {
		return part
	}
	return path + "." + part
}

// count registers one node; false means the node budget is spent.
func (v *validator) count(path string) bool {
	v.nodes++
	if v.nodes > MaxNodes {
		v.fail(path, "more than %d nodes", MaxNodes)
		v.stop = true
		return false
	}
	return true
}

func condSet(c Cond) bool { return c.Field != "" || c.Op != "" || c.Value != nil }

func (v *validator) node(n Node, path string, depth int) {
	if v.stop || !v.count(path) {
		return
	}
	if depth > MaxDepth {
		v.fail(path, "nested deeper than %d levels", MaxDepth)
		return
	}

	kinds := 0
	for _, set := range []bool{n.And != nil, n.Or != nil, n.Not != nil, condSet(n.Cond), n.Exists != nil, n.NotExists != nil} {
		if set {
			kinds++
		}
	}
	if kinds != 1 {
		v.fail(path, "a node needs exactly one of and, or, not, field/op/value, exists, not_exists (found %d)", kinds)
		return
	}

	switch {
	case n.And != nil:
		v.list(n.And, join(path, "and"), depth)
	case n.Or != nil:
		v.list(n.Or, join(path, "or"), depth)
	case n.Not != nil:
		v.node(*n.Not, join(path, "not"), depth+1)
	case condSet(n.Cond):
		v.cond(n.Cond, userFields, path)
	case n.Exists != nil:
		v.relation(*n.Exists, join(path, "exists"), depth)
	case n.NotExists != nil:
		v.relation(*n.NotExists, join(path, "not_exists"), depth)
	}
}

func (v *validator) list(children []Node, path string, depth int) {
	if len(children) == 0 {
		v.fail(path, "must not be empty")
		return
	}
	for i, c := range children {
		if v.stop {
			return
		}
		v.node(c, fmt.Sprintf("%s[%d]", path, i), depth+1)
	}
}

func (v *validator) relation(r Relation, path string, depth int) {
	spec, ok := relations[r.Relation]
	if !ok {
		v.fail(join(path, "relation"), "unknown relation %s", echo(r.Relation))
	}
	if r.WithinDays < 1 || r.WithinDays > MaxWithinDays {
		v.fail(join(path, "within_days"), "must be between 1 and %d", MaxWithinDays)
	}
	where := r.Where
	if len(where) > MaxWhere {
		v.fail(join(path, "where"), "at most %d entries", MaxWhere)
		where = where[:MaxWhere]
	}
	for i, c := range where {
		wp := fmt.Sprintf("%s[%d]", join(path, "where"), i)
		if v.stop || !v.count(wp) {
			return
		}
		if depth+1 > MaxDepth {
			v.fail(wp, "nested deeper than %d levels", MaxDepth)
			continue
		}
		if !ok {
			continue // unknown relation: nothing to check the fields against
		}
		v.cond(c, spec.Fields, wp)
	}
}

func (v *validator) cond(c Cond, fields map[string]fieldSpec, path string) {
	if c.Field == "" {
		v.fail(join(path, "field"), "required")
		return
	}
	spec, ok := fields[c.Field]
	if !ok {
		v.fail(join(path, "field"), "unknown field %s", echo(c.Field))
		return
	}
	if c.Op == "" {
		v.fail(join(path, "op"), "required")
		return
	}
	if !hasOp(spec.Ops, c.Op) {
		v.fail(join(path, "op"), "operator %s is not allowed for field %s", echo(c.Op), c.Field)
		return
	}
	if c.Value == nil {
		v.fail(join(path, "value"), "required and must not be null")
		return
	}
	vp := join(path, "value")
	if c.Op == "in" {
		list, ok := c.Value.([]any)
		if !ok {
			v.fail(vp, "must be a list for operator in")
			return
		}
		if len(list) < 1 || len(list) > MaxInValues {
			v.fail(vp, "list must have 1 to %d entries", MaxInValues)
			return
		}
		for i, e := range list {
			if msg := checkScalar(spec, e); msg != "" {
				v.fail(fmt.Sprintf("%s[%d]", vp, i), "%s", msg)
				return
			}
		}
		return
	}
	if msg := checkScalar(spec, c.Value); msg != "" {
		v.fail(vp, "%s", msg)
	}
}

// checkScalar returns "" when e is a legal single value for spec.
func checkScalar(spec fieldSpec, e any) string {
	switch spec.Type {
	case typeNumber:
		f, ok := e.(float64)
		if !ok {
			return "must be a number"
		}
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > MaxNumber {
			return fmt.Sprintf("number must be finite and at most %g in magnitude", MaxNumber)
		}
	case typeEnum:
		s, ok := e.(string)
		if !ok {
			return "must be a string"
		}
		for _, m := range spec.Enum {
			if s == m {
				return ""
			}
		}
		return fmt.Sprintf("must be one of %s", strings.Join(spec.Enum, ", "))
	default:
		s, ok := e.(string)
		if !ok {
			return "must be a string"
		}
		if utf8.RuneCountInString(s) > MaxStringRunes {
			return fmt.Sprintf("longer than %d characters", MaxStringRunes)
		}
		if strings.ContainsRune(s, 0) {
			return "must not contain NUL"
		}
	}
	return ""
}

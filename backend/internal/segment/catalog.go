package segment

import (
	"errors"
	"fmt"
	"strings"
)

// Catalog lists the values that actually exist in the database for the string
// fields the DSL compares exactly. Matching is exact on purpose (ADR-0004), so
// a rule naming "İstanbul" when the data says "Istanbul" would select nobody
// without any error. CheckCatalog turns that into a visible validation error.
type Catalog struct {
	Cities, Languages, Categories []string
}

// maxAllowedListed bounds how many catalog values an error lists, so the text
// fed back to the model stays small however large the catalog grows.
const maxAllowedListed = 20

// CheckCatalog reports every top-level city/language condition and every
// cart-event category condition whose value is not in the catalog. It expects
// a tree that already passed Validate. An empty catalog list rejects every
// value: a misconfigured catalog fails loudly instead of allowing anything.
func CheckCatalog(n Node, c Catalog) error {
	cc := &catalogCheck{cat: c}
	cc.node(n, "")
	return errors.Join(cc.errs...)
}

type catalogCheck struct {
	cat  Catalog
	errs []error
}

func (cc *catalogCheck) node(n Node, path string) {
	if len(cc.errs) >= maxReportedErrors {
		return
	}
	for i, ch := range n.And {
		cc.node(ch, join(path, fmt.Sprintf("and[%d]", i)))
	}
	for i, ch := range n.Or {
		cc.node(ch, join(path, fmt.Sprintf("or[%d]", i)))
	}
	if n.Not != nil {
		cc.node(*n.Not, join(path, "not"))
	}
	switch n.Field {
	case "city":
		cc.values(pathOrRoot(path), "city", n.Value, cc.cat.Cities)
	case "language":
		cc.values(pathOrRoot(path), "language", n.Value, cc.cat.Languages)
	}
	for _, rel := range []struct {
		key string
		r   *Relation
	}{{"exists", n.Exists}, {"not_exists", n.NotExists}} {
		if rel.r == nil {
			continue
		}
		for i, w := range rel.r.Where {
			if w.Field == "category" {
				p := join(join(path, rel.key), fmt.Sprintf("where[%d]", i))
				cc.values(p, "category", w.Value, cc.cat.Categories)
			}
		}
	}
}

func (cc *catalogCheck) values(path, kind string, v any, allowed []string) {
	var vals []string
	switch x := v.(type) {
	case string:
		vals = []string{x}
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				vals = append(vals, s)
			}
		}
	}
	for _, s := range vals {
		if contains(allowed, s) || len(cc.errs) >= maxReportedErrors {
			continue
		}
		cc.errs = append(cc.errs, invalid("%s: value %s is not a known %s; allowed: %s",
			path, echo(s), kind, listAllowed(allowed)))
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func listAllowed(allowed []string) string {
	if len(allowed) == 0 {
		return "(none configured)"
	}
	shown := allowed
	if len(shown) > maxAllowedListed {
		shown = shown[:maxAllowedListed]
	}
	out := strings.Join(shown, ", ")
	if len(allowed) > maxAllowedListed {
		out += fmt.Sprintf(", … (%d more)", len(allowed)-maxAllowedListed)
	}
	return out
}

// AudienceWarnings returns the warnings that go next to an audience size.
// An empty audience is a valid result of a valid rule, so it is a warning and
// not an error; the API shows it to the user and approval is not offered
// silently (ADR-0005).
func AudienceWarnings(size int) []string {
	if size == 0 {
		return []string{"empty_audience"}
	}
	return nil
}

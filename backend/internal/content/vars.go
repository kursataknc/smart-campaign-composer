// Package content owns the {{variable}} syntax of campaign copy, the length
// limits (measured in runes, CLAUDE.md hard rule 4) and rendering per
// recipient. Nothing here ever truncates text: a limit violation is an error.
package content

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Sentinel errors. Length problems wrap both ErrInvalidContent and ErrOverLimit.
var (
	ErrInvalidContent = errors.New("invalid campaign content")
	ErrOverLimit      = errors.New("content over limit")
	ErrNotValidated   = errors.New("content was not validated")
)

// KnownVars is every variable a template may use.
var KnownVars = []string{"first_name"}

// Fallbacks is the value used when a recipient's value is empty or blank.
// Müşterimiz ("our customer") reads acceptably after "Merhaba" in Turkish.
var Fallbacks = map[string]string{"first_name": "Müşterimiz"}

func known(name string) bool {
	for _, k := range KnownVars {
		if k == name {
			return true
		}
	}
	return false
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidContent, fmt.Sprintf(format, args...))
}

// quote cuts untrusted template text to 40 runes for error messages.
func quote(s string) string {
	r := []rune(s)
	if len(r) > 40 {
		return fmt.Sprintf("%q…", string(r[:40]))
	}
	return fmt.Sprintf("%q", s)
}

// expand scans tmpl once, left to right, copying literal text and replacing
// each {{ name }} with resolve(name). Replacement text is never rescanned, so
// a value that itself contains "{{first_name}}" stays literal. Unknown names,
// an unclosed "{{", an empty "{{}}" and a stray "}}" are errors.
func expand(tmpl string, resolve func(name string) string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(tmpl); {
		rest := tmpl[i:]
		open := strings.Index(rest, "{{")
		closeIdx := strings.Index(rest, "}}")
		if closeIdx >= 0 && (open < 0 || closeIdx < open) {
			return "", invalid("unexpected %q in %s", "}}", quote(tmpl))
		}
		if open < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:open])
		afterOpen := rest[open+2:]
		end := strings.Index(afterOpen, "}}")
		if end < 0 {
			return "", invalid("unclosed %q in %s", "{{", quote(tmpl))
		}
		name := strings.TrimSpace(afterOpen[:end])
		if name == "" {
			return "", invalid("empty placeholder in %s", quote(tmpl))
		}
		if !known(name) {
			return "", invalid("unknown variable %s (known: %s)", quote(name), strings.Join(KnownVars, ", "))
		}
		out.WriteString(resolve(name))
		i += open + 2 + end + 2
	}
	return out.String(), nil
}

// Variables returns the distinct variable names used by tmpl in order of first
// use, or an error when the template is malformed or names an unknown variable.
func Variables(tmpl string) ([]string, error) {
	var names []string
	seen := map[string]bool{}
	_, err := expand(tmpl, func(name string) string {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		return ""
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// Sanitize makes a user-data value safe to place in a message: every control
// character (CR, LF, tab, NUL, ...) becomes a space, then the ends are trimmed.
// A subject must never gain a line break from a name.
func Sanitize(value string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value))
}

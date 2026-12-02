package content

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits are in runes, measured after variables are rendered. EmailBodyMaxRunes
// is a sanity bound of this project, not a case requirement.
const (
	SMSMaxRunes       = 160
	SubjectMaxRunes   = 80
	EmailBodyMaxRunes = 5000
)

// Content is the copy as a model or a human wrote it: templates with
// {{variables}}, not yet checked.
type Content struct {
	SMSBody, EmailSubject, EmailBody string
}

// WorstCase carries what validation needs to know about the audience: the
// longest first name in runes (SQL max(char_length(first_name))). No names
// are involved, so no user data reaches this package or the model.
type WorstCase struct {
	MaxFirstNameRunes int
}

// Validated is Content that passed Validate. Only Validate can build one, so
// "approved content" in later phases is a type, not a convention. The zero
// value is not valid.
type Validated struct {
	c     Content
	worst WorstCase
	ok    bool
}

// Rendered is the text for one recipient.
type Rendered struct {
	SMSBody, EmailSubject, EmailBody string
}

type field struct {
	name  string
	text  string
	limit int
	// multiline allows newline, CR and tab (the email body only).
	multiline bool
}

func (c Content) fields() []field {
	return []field{
		{"sms_body", c.SMSBody, SMSMaxRunes, false},
		{"email_subject", c.EmailSubject, SubjectMaxRunes, false},
		{"email_body", c.EmailBody, EmailBodyMaxRunes, true},
	}
}

// worstValue is a stand-in as long as the longest value any variable can take.
func worstValue(name string, w WorstCase) string {
	n := utf8.RuneCountInString(Fallbacks[name])
	if name == "first_name" && w.MaxFirstNameRunes > n {
		n = w.MaxFirstNameRunes
	}
	return strings.Repeat("x", n)
}

// badControl reports the first control character in a template. Newline, CR
// and tab are allowed only where multiline is true (the email body); Unicode
// line and paragraph separators are never allowed. A subject or SMS with a
// line break could inject headers or split a message.
func badControl(text string, multiline bool) (rune, bool) {
	for _, r := range text {
		if multiline && (r == '\n' || r == '\r' || r == '\t') {
			continue
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return r, true
		}
	}
	return 0, false
}

// Validate checks every field: not blank, well-formed with known variables,
// and within its limit when each variable takes its worst-case length. It
// reports all problems at once so one repair attempt can fix them together.
func Validate(c Content, w WorstCase) (Validated, error) {
	var errs []error
	for _, f := range c.fields() {
		if strings.TrimSpace(f.text) == "" {
			errs = append(errs, invalid("%s is empty", f.name))
			continue
		}
		if bad, ok := badControl(f.text, f.multiline); ok {
			errs = append(errs, invalid("%s contains a control or line-separator character (%U), which is not allowed", f.name, bad))
			continue
		}
		out, err := expand(f.text, func(name string) string { return worstValue(name, w) })
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.name, err))
			continue
		}
		if n := utf8.RuneCountInString(out); n > f.limit {
			errs = append(errs, fmt.Errorf("%w: %w: %s is %d runes with the longest first name, limit is %d",
				ErrInvalidContent, ErrOverLimit, f.name, n, f.limit))
		}
	}
	if len(errs) > 0 {
		return Validated{}, errors.Join(errs...)
	}
	return Validated{c: c, worst: w, ok: true}, nil
}

// Content returns the validated templates.
func (v Validated) Content() Content { return v.c }

// Render fills the templates for one recipient. Values are sanitized, an empty
// value becomes the documented fallback, and the result is measured again: if
// it is over a limit the answer is ErrOverLimit and no text, never a cut.
func (v Validated) Render(vars map[string]string) (Rendered, error) {
	if !v.ok {
		return Rendered{}, ErrNotValidated
	}
	resolve := func(name string) string {
		if s := Sanitize(vars[name]); s != "" {
			return s
		}
		return Fallbacks[name]
	}
	var out [3]string
	for i, f := range v.c.fields() {
		s, err := expand(f.text, resolve)
		if err != nil {
			return Rendered{}, err
		}
		if n := utf8.RuneCountInString(s); n > f.limit {
			return Rendered{}, fmt.Errorf("%w: %s is %d runes after rendering, limit is %d", ErrOverLimit, f.name, n, f.limit)
		}
		out[i] = s
	}
	return Rendered{SMSBody: out[0], EmailSubject: out[1], EmailBody: out[2]}, nil
}

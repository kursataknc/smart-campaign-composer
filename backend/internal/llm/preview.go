package llm

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// PartialContent is the best-effort text seen so far in a streaming content
// answer. It is a preview only: nothing in it has been validated.
type PartialContent struct {
	SMSBody, EmailSubject, EmailBody string
}

// PreviewDecoder reads the tool input JSON as it streams and returns the text
// of the three content fields decoded so far. It re-reads the whole buffer on
// every Feed (inputs are a few KB), so it keeps no state that a split escape
// sequence or surrogate pair could corrupt: an unfinished escape is simply
// not shown yet. It never decides validity and never panics on garbage.
type PreviewDecoder struct {
	buf strings.Builder
}

// Feed appends a delta and returns the cumulative partial content.
func (d *PreviewDecoder) Feed(delta string) PartialContent {
	d.buf.WriteString(delta)
	return parsePartial(d.buf.String())
}

func skipWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\r' || s[i] == '\t') {
		i++
	}
	return i
}

func parsePartial(s string) (p PartialContent) {
	i := skipWS(s, 0)
	if i >= len(s) || s[i] != '{' {
		return
	}
	i++
	for {
		i = skipWS(s, i)
		for i < len(s) && s[i] == ',' {
			i = skipWS(s, i+1)
		}
		if i >= len(s) || s[i] != '"' {
			return
		}
		key, ni, done := scanString(s, i)
		if !done {
			return
		}
		i = skipWS(s, ni)
		if i >= len(s) || s[i] != ':' {
			return
		}
		i = skipWS(s, i+1)
		if i >= len(s) {
			return
		}
		if s[i] == '"' {
			val, ni, done := scanString(s, i)
			switch key {
			case "sms_body":
				p.SMSBody = val
			case "email_subject":
				p.EmailSubject = val
			case "email_body":
				p.EmailBody = val
			}
			if !done {
				return
			}
			i = ni
			continue
		}
		ni, ok := skipValue(s, i)
		if !ok {
			return
		}
		i = ni
	}
}

// skipValue returns the index of the ',' or '}' that ends the non-string
// value starting at i, or false when the value is not finished yet.
func skipValue(s string, i int) (int, bool) {
	depth, inStr := 0, false
	for j := i; j < len(s); j++ {
		c := s[j]
		if inStr {
			if c == '\\' {
				j++
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return j, true
			}
			depth--
		case ',':
			if depth == 0 {
				return j, true
			}
		}
	}
	return len(s), false
}

// scanString decodes the JSON string that starts at s[i] == '"'. It returns
// the text decoded so far, the index after the closing quote, and whether the
// closing quote was seen. A trailing incomplete escape is held back.
func scanString(s string, i int) (string, int, bool) {
	var out strings.Builder
	for j := i + 1; j < len(s); {
		c := s[j]
		switch {
		case c == '"':
			return out.String(), j + 1, true
		case c != '\\':
			r, w := utf8.DecodeRuneInString(s[j:])
			out.WriteRune(r)
			j += w
		default:
			if j+1 >= len(s) {
				return out.String(), len(s), false
			}
			switch e := s[j+1]; e {
			case 'u':
				r, n, ok := unicodeEscape(s[j:])
				if !ok {
					return out.String(), len(s), false
				}
				out.WriteRune(r)
				j += n
			case 'b':
				out.WriteByte('\b')
				j += 2
			case 'f':
				out.WriteByte('\f')
				j += 2
			case 'n':
				out.WriteByte('\n')
				j += 2
			case 'r':
				out.WriteByte('\r')
				j += 2
			case 't':
				out.WriteByte('\t')
				j += 2
			default: // \" \\ \/ and anything unexpected: the escaped byte itself
				r, w := utf8.DecodeRuneInString(s[j+1:])
				out.WriteRune(r)
				j += 1 + w
			}
		}
	}
	return out.String(), len(s), false
}

// unicodeEscape decodes the \uXXXX (or surrogate pair) at the start of s. ok is
// false when more bytes are needed to decide.
func unicodeEscape(s string) (rune, int, bool) {
	if len(s) < 6 {
		return 0, 0, false
	}
	v, err := strconv.ParseUint(s[2:6], 16, 32)
	if err != nil {
		return utf8.RuneError, 2, true
	}
	r := rune(v)
	if !utf16.IsSurrogate(r) {
		return r, 6, true
	}
	if r >= 0xDC00 { // a lone low surrogate
		return utf8.RuneError, 6, true
	}
	rest := s[6:]
	if len(rest) < 6 && (rest == "" || rest[0] == '\\') {
		return 0, 0, false // the low half may still arrive
	}
	if len(rest) >= 6 && rest[0] == '\\' && rest[1] == 'u' {
		if lo, err := strconv.ParseUint(rest[2:6], 16, 32); err == nil {
			if pr := utf16.DecodeRune(r, rune(lo)); pr != utf8.RuneError {
				return pr, 12, true
			}
		}
	}
	return utf8.RuneError, 6, true
}

package content

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func lit(n int) string { return strings.Repeat("a", n) }

func TestVariables_Valid(t *testing.T) {
	got, err := variables("Hi {{first_name}}, {{ first_name }} again")
	if err != nil || !reflect.DeepEqual(got, []string{"first_name"}) {
		t.Fatalf("Variables = %v, %v", got, err)
	}
	got, err = variables("no placeholders { single } braces")
	if err != nil || len(got) != 0 {
		t.Fatalf("Variables = %v, %v", got, err)
	}
}

func TestVariables_UnknownIsError(t *testing.T) {
	_, err := variables("Hi {{surname}}")
	if !errors.Is(err, ErrInvalidContent) || !strings.Contains(err.Error(), "surname") {
		t.Fatalf("err = %v", err)
	}
}

func TestVariables_Malformed(t *testing.T) {
	for _, in := range []string{"{{first_name", "first_name}}", "{{}}", "{{ }}", "{{ {{first_name}} }}", "{{{first_name}}}", "{{first_name}}}}"} {
		if _, err := variables(in); !errors.Is(err, ErrInvalidContent) {
			t.Errorf("variables(%q) err = %v, want ErrInvalidContent", in, err)
		}
	}
}

func valid() Content {
	return Content{SMSBody: "Merhaba {{first_name}}, %30 indirim!", EmailSubject: "İndirim sizi bekliyor", EmailBody: "Selam {{first_name}}, sepetiniz sizi bekliyor."}
}

func TestValidate_OK(t *testing.T) {
	v, err := Validate(valid(), WorstCase{MaxFirstNameRunes: 20})
	if err != nil {
		t.Fatal(err)
	}
	if v.Content() != valid() {
		t.Fatalf("Content() = %+v", v.Content())
	}
}

func TestValidate_SMSLimitRunesNotBytes(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{
		"160 two-byte runes":            {strings.Repeat("ş", 160), true},
		"161 two-byte runes":            {strings.Repeat("ş", 161), false},
		"160 emoji":                     {strings.Repeat("😀", 160), true},
		"161 emoji":                     {strings.Repeat("😀", 161), false},
		"160 dotted I":                  {strings.Repeat("İ", 160), true},
		"combining counts as two runes": {strings.Repeat("é", 81), false}, // 162 runes: runes, not graphemes
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			c.SMSBody = tc.body
			_, err := Validate(c, WorstCase{})
			if tc.ok && err != nil {
				t.Fatalf("err = %v", err)
			}
			if !tc.ok && !(errors.Is(err, ErrOverLimit) && errors.Is(err, ErrInvalidContent)) {
				t.Fatalf("err = %v, want ErrOverLimit and ErrInvalidContent", err)
			}
		})
	}
}

func TestValidate_WorstCaseUsesLongestNameAndFallback(t *testing.T) {
	// Fallback "Müşterimiz" is 10 runes, so the worst case is max(name, 10).
	for name, tc := range map[string]struct {
		literal  int
		maxName  int
		wantOver bool
	}{
		"fallback bigger than name fits":  {150, 0, false}, // 150+10 = 160
		"fallback bigger than name fails": {151, 0, true},  // 161
		"long name fits":                  {145, 15, false},
		"long name fails":                 {145, 16, true},
		"short name still pays fallback":  {151, 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			c.SMSBody = lit(tc.literal) + "{{first_name}}"
			_, err := Validate(c, WorstCase{MaxFirstNameRunes: tc.maxName})
			if got := errors.Is(err, ErrOverLimit); got != tc.wantOver {
				t.Fatalf("over limit = %v (err %v), want %v", got, err, tc.wantOver)
			}
		})
	}
}

func TestValidate_SubjectLimit80(t *testing.T) {
	c := valid()
	c.EmailSubject = lit(80)
	if _, err := Validate(c, WorstCase{}); err != nil {
		t.Fatalf("80 runes: %v", err)
	}
	c.EmailSubject = lit(81)
	if _, err := Validate(c, WorstCase{}); !errors.Is(err, ErrOverLimit) {
		t.Fatalf("81 runes: %v", err)
	}
	c.EmailSubject = lit(75) + "{{first_name}}" // worst case 85
	if _, err := Validate(c, WorstCase{MaxFirstNameRunes: 10}); !errors.Is(err, ErrOverLimit) {
		t.Fatalf("worst case subject: %v", err)
	}
}

func TestValidate_EmailBodyLimit(t *testing.T) {
	c := valid()
	c.EmailBody = lit(EmailBodyMaxRunes + 1)
	if _, err := Validate(c, WorstCase{}); !errors.Is(err, ErrOverLimit) {
		t.Fatalf("err = %v", err)
	}
}

func TestValidate_EmptyAndUnknownAndAllProblemsReported(t *testing.T) {
	_, err := Validate(Content{SMSBody: " ", EmailSubject: "{{surname}}", EmailBody: lit(EmailBodyMaxRunes + 1)}, WorstCase{})
	if !errors.Is(err, ErrInvalidContent) || !errors.Is(err, ErrOverLimit) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"sms_body", "email_subject", "email_body", "surname"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestRender_Substitutes(t *testing.T) {
	v, _ := Validate(valid(), WorstCase{MaxFirstNameRunes: 20})
	r, err := v.Render(map[string]string{"first_name": "Ayşe"})
	if err != nil {
		t.Fatal(err)
	}
	if r.SMSBody != "Merhaba Ayşe, %30 indirim!" || r.EmailBody != "Selam Ayşe, sepetiniz sizi bekliyor." || r.EmailSubject != "İndirim sizi bekliyor" {
		t.Fatalf("rendered %+v", r)
	}
}

func TestRender_FallbackWhenEmptyOrBlank(t *testing.T) {
	v, _ := Validate(valid(), WorstCase{MaxFirstNameRunes: 20})
	for _, name := range []string{"", "   ", "\r\n\t", "\x00"} {
		r, err := v.Render(map[string]string{"first_name": name})
		if err != nil || !strings.Contains(r.SMSBody, "Merhaba Müşterimiz,") {
			t.Fatalf("first_name %q -> %+v, %v", name, r, err)
		}
	}
	r, err := v.Render(nil) // variable missing from the map entirely
	if err != nil || !strings.Contains(r.SMSBody, "Müşterimiz") {
		t.Fatalf("missing key -> %+v, %v", r, err)
	}
}

func TestRender_SanitizesControlChars(t *testing.T) {
	c := valid()
	c.EmailSubject = "Merhaba {{first_name}}"
	v, err := Validate(c, WorstCase{MaxFirstNameRunes: 30})
	if err != nil {
		t.Fatal(err)
	}
	r, err := v.Render(map[string]string{"first_name": "Ali\r\nBcc: x@evil"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(r.EmailSubject, "\r\n") || r.EmailSubject != "Merhaba Ali  Bcc: x@evil" {
		t.Fatalf("subject = %q", r.EmailSubject)
	}
}

func TestRender_NoReexpansion(t *testing.T) {
	v, _ := Validate(valid(), WorstCase{MaxFirstNameRunes: 20})
	r, err := v.Render(map[string]string{"first_name": "{{first_name}}"})
	if err != nil || !strings.Contains(r.SMSBody, "Merhaba {{first_name}},") {
		t.Fatalf("rendered %+v, %v", r, err)
	}
}

func TestRender_OverLimitIsErrorNotTruncated(t *testing.T) {
	c := valid()
	c.SMSBody = lit(145) + "{{first_name}}"
	v, err := Validate(c, WorstCase{MaxFirstNameRunes: 5}) // worst case is 10 (fallback): 155
	if err != nil {
		t.Fatal(err)
	}
	r, err := v.Render(map[string]string{"first_name": strings.Repeat("Ö", 30)}) // 175 runes
	if !errors.Is(err, ErrOverLimit) {
		t.Fatalf("err = %v", err)
	}
	if r != (Rendered{}) {
		t.Fatalf("partial output returned: %+v", r)
	}
}

func TestValidated_ZeroValueRefusesRender(t *testing.T) {
	var v Validated
	if _, err := v.Render(map[string]string{"first_name": "x"}); !errors.Is(err, ErrNotValidated) {
		t.Fatalf("err = %v", err)
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"  Ayşe ": "Ayşe", "a\tb": "a b", "a\u0085b": "a b", "\x7f": "", "İpek": "İpek",
	} {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidate_RejectsControlCharsInTemplates(t *testing.T) {
	w := WorstCase{MaxFirstNameRunes: 5}
	ok := Content{SMSBody: "Merhaba {{first_name}}", EmailSubject: "Indirim", EmailBody: "Satir 1\nSatir 2\r\n\tSatir 3"}
	if _, err := Validate(ok, w); err != nil {
		t.Fatalf("newlines and tabs are fine in the email body: %v", err)
	}
	for name, c := range map[string]Content{
		"subject CRLF":  {SMSBody: "a", EmailSubject: "Indirim\r\nBcc: victim@example.com", EmailBody: "b"},
		"subject LF":    {SMSBody: "a", EmailSubject: "x\ny", EmailBody: "b"},
		"sms NUL":       {SMSBody: "a\x00b", EmailSubject: "s", EmailBody: "b"},
		"sms newline":   {SMSBody: "a\nb", EmailSubject: "s", EmailBody: "b"},
		"body NUL":      {SMSBody: "a", EmailSubject: "s", EmailBody: "b\x00"},
		"body escape":   {SMSBody: "a", EmailSubject: "s", EmailBody: "b\x1b[31m"},
		"subject U2028": {SMSBody: "a", EmailSubject: "x y", EmailBody: "b"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Validate(c, w); !errors.Is(err, ErrInvalidContent) {
				t.Fatalf("err = %v, want ErrInvalidContent", err)
			}
		})
	}
}

// variables returns the distinct variable names used by tmpl in order of first
// use, or an error when the template is malformed or names an unknown variable.
func variables(tmpl string) ([]string, error) {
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

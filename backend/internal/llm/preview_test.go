package llm

import (
	"math/rand"
	"strings"
	"testing"
)

func feedAll(t *testing.T, chunks ...string) PartialContent {
	t.Helper()
	var d PreviewDecoder
	var p PartialContent
	for _, c := range chunks {
		p = d.Feed(c)
	}
	return p
}

func TestPreview_CumulativeText(t *testing.T) {
	var d PreviewDecoder
	steps := []struct {
		delta string
		want  PartialContent
	}{
		{`{"sms_body":"Mer`, PartialContent{SMSBody: "Mer"}},
		{`haba {{first_name}}","email_sub`, PartialContent{SMSBody: "Merhaba {{first_name}}"}},
		{`ject":"Konu","email_body":"Gö`, PartialContent{SMSBody: "Merhaba {{first_name}}", EmailSubject: "Konu", EmailBody: "Gö"}},
		{`vde"}`, PartialContent{SMSBody: "Merhaba {{first_name}}", EmailSubject: "Konu", EmailBody: "Göv" + "de"}},
	}
	for i, s := range steps {
		if got := d.Feed(s.delta); got != s.want {
			t.Fatalf("step %d: got %+v want %+v", i, got, s.want)
		}
	}
}

func TestPreview_SplitsMidEscape(t *testing.T) {
	got := feedAll(t, `{"sms_body":"a\`, `u00`, `fcb\`, `nc"}`)
	if got.SMSBody != "aüb\nc" {
		t.Fatalf("got %q", got.SMSBody)
	}
	// An unfinished escape is held back, not shown as garbage.
	if p := feedAll(t, `{"sms_body":"ab\u00`); p.SMSBody != "ab" {
		t.Fatalf("partial escape leaked: %q", p.SMSBody)
	}
	if p := feedAll(t, `{"sms_body":"ab\`); p.SMSBody != "ab" {
		t.Fatalf("dangling backslash leaked: %q", p.SMSBody)
	}
}

func TestPreview_SurrogatePairSplit(t *testing.T) {
	if p := feedAll(t, `{"sms_body":"x\ud83d`); p.SMSBody != "x" {
		t.Fatalf("lone high surrogate must be held back: %q", p.SMSBody)
	}
	if p := feedAll(t, `{"sms_body":"x\ud83d`, `\ude00y"}`); p.SMSBody != "x😀y" {
		t.Fatalf("pair across chunks: %q", p.SMSBody)
	}
}

func TestPreview_IgnoresUnknownKeysAndNeverPanics(t *testing.T) {
	in := `{"x":{"a":["}",{"b":"\"}"}]},"n":-1.5e3,"t":true,"sms_body":"ok","z":null,"email_subject":"s"}`
	p := feedAll(t, in)
	if p.SMSBody != "ok" || p.EmailSubject != "s" || p.EmailBody != "" {
		t.Fatalf("got %+v", p)
	}
	rng := rand.New(rand.NewSource(7))
	alphabet := []byte(`{}[]",:ģabcdef ` + "\n\x00\xff")
	for i := 0; i < 2000; i++ {
		var d PreviewDecoder
		for j := 0; j < 1+rng.Intn(6); j++ {
			b := make([]byte, rng.Intn(12))
			for k := range b {
				b[k] = alphabet[rng.Intn(len(alphabet))]
			}
			_ = d.Feed(string(b))
		}
	}
}

func FuzzPreview(f *testing.F) {
	f.Add(`{"sms_body":"aü","email_subject":"x`)
	f.Add(`{"email_body":"😀"}`)
	f.Fuzz(func(t *testing.T, s string) {
		var d PreviewDecoder
		mid := len(s) / 2
		_ = d.Feed(s[:mid])
		p := d.Feed(s[mid:])
		_ = strings.ToValidUTF8(p.SMSBody, "")
	})
}

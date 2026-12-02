package segment

import (
	"errors"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/clock"
)

var (
	testNow    = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	consentSQL = `) AND EXISTS (SELECT 1 FROM channel_consents c WHERE c.user_id = u.id AND c.channel = $1::channel AND c.status = 'granted'::consent_status) ORDER BY u.id`
	selectHead = `SELECT u.id FROM users u WHERE (`
)

func compileJSON(t *testing.T, js string, ch Channel) Compiled {
	t.Helper()
	out, err := Compile(mustParse(t, js), ch, clock.NewFake(testNow))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return out
}

func TestCompile_goldenSQL(t *testing.T) {
	d30 := testNow.Add(-30 * 24 * time.Hour)
	d90 := testNow.Add(-90 * 24 * time.Hour)
	sampleTree := `(u.city = $2 AND EXISTS (SELECT 1 FROM cart_events r WHERE r.user_id = u.id AND r.occurred_at >= $3 AND r.occurred_at <= $4 AND r.event_type = $5::cart_event_type) AND NOT EXISTS (SELECT 1 FROM orders r WHERE r.user_id = u.id AND r.placed_at >= $6 AND r.placed_at <= $7))`

	cases := []struct {
		name     string
		js       string
		ch       Channel
		wantTree string
		wantArgs []any
	}{
		{"sample brief sms", sampleRule, ChannelSMS, sampleTree,
			[]any{"sms", "Istanbul", d30, testNow, "added", d30, testNow}},
		{"sample brief email", sampleRule, ChannelEmail, sampleTree,
			[]any{"email", "Istanbul", d30, testNow, "added", d30, testNow}},
		{"or and not", `{"or":[{"not":{"field":"city","op":"eq","value":"Ankara"}},{"field":"language","op":"neq","value":"en"}]}`, ChannelSMS,
			`((NOT (u.city = $2)) OR u.language <> $3)`,
			[]any{"sms", "Ankara", "en"}},
		{"in list and orders total", `{"and":[{"field":"city","op":"in","value":["Izmir","Bursa"]},{"exists":{"relation":"orders","within_days":90,"where":[{"field":"total","op":"gte","value":100}]}}]}`, ChannelEmail,
			`(u.city = ANY($2::text[]) AND EXISTS (SELECT 1 FROM orders r WHERE r.user_id = u.id AND r.placed_at >= $3 AND r.placed_at <= $4 AND r.total >= $5::numeric))`,
			[]any{"email", []string{"Izmir", "Bursa"}, d90, testNow, float64(100)}},
		{"single condition", `{"field":"city","op":"eq","value":"Istanbul"}`, ChannelSMS,
			`u.city = $2`, []any{"sms", "Istanbul"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileJSON(t, c.js, c.ch)
			wantSQL := selectHead + c.wantTree + consentSQL
			if got.SQL != wantSQL {
				t.Errorf("SQL mismatch\n got: %s\nwant: %s", got.SQL, wantSQL)
			}
			if !reflect.DeepEqual(got.Args, c.wantArgs) {
				t.Errorf("Args mismatch\n got: %#v\nwant: %#v", got.Args, c.wantArgs)
			}
		})
	}
}

func TestCompile_consentWrapsWholeTree(t *testing.T) {
	rules := map[string]string{
		"or":        `{"or":[{"field":"city","op":"eq","value":"a"},{"field":"city","op":"eq","value":"b"}]}`,
		"not":       `{"not":{"field":"city","op":"eq","value":"a"}}`,
		"everyone":  `{"or":[{"field":"language","op":"eq","value":"tr"},{"field":"language","op":"neq","value":"tr"}]}`,
		"not_exist": `{"not_exists":{"relation":"orders","within_days":30}}`,
		"nested":    `{"not":{"or":[{"not":{"field":"city","op":"eq","value":"a"}},{"field":"language","op":"eq","value":"en"}]}}`,
	}
	for name, js := range rules {
		for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
			t.Run(name+"/"+string(ch), func(t *testing.T) {
				sql := compileJSON(t, js, ch).SQL
				if !strings.HasPrefix(sql, selectHead) || !strings.HasSuffix(sql, consentSQL) {
					t.Fatalf("consent filter is not a top-level AND around the tree:\n%s", sql)
				}
				if n := strings.Count(sql, "channel_consents"); n != 1 {
					t.Fatalf("channel_consents appears %d times, want 1", n)
				}
				tree := sql[len(selectHead) : len(sql)-len(consentSQL)]
				depth := 0
				for i, r := range tree {
					switch r {
					case '(':
						depth++
					case ')':
						depth--
						if depth < 0 {
							t.Fatalf("tree closes the consent group early at byte %d:\n%s", i, sql)
						}
					}
				}
				if depth != 0 {
					t.Fatalf("tree has unbalanced parentheses:\n%s", sql)
				}
			})
		}
	}
}

func TestCompile_unknownChannel(t *testing.T) {
	n := mustParse(t, sampleRule)
	for _, ch := range []Channel{"", "push", "SMS", "sms'; --", "sms ", "email\x00"} {
		out, err := Compile(n, ch, clock.NewFake(testNow))
		if !errors.Is(err, ErrUnknownChannel) {
			t.Errorf("channel %q: err = %v, want ErrUnknownChannel", ch, err)
		}
		if out.SQL != "" || out.Args != nil {
			t.Errorf("channel %q produced output %#v", ch, out)
		}
	}
}

func TestCompile_invalidTreeProducesNoSQL(t *testing.T) {
	for _, n := range []Node{
		{},
		{Cond: Cond{Field: "email", Op: "eq", Value: "a"}},
		{Exists: &Relation{Relation: "orders", WithinDays: 0}},
	} {
		out, err := Compile(n, ChannelSMS, clock.NewFake(testNow))
		if !errors.Is(err, ErrInvalidSegment) {
			t.Errorf("err = %v, want ErrInvalidSegment", err)
		}
		if out.SQL != "" || out.Args != nil {
			t.Errorf("invalid tree produced output %#v", out)
		}
	}
}

var (
	paramRe = regexp.MustCompile(`\$(\d+)`)
	wordRe  = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_.]*`)
	// every word the compiler may ever emit; derived by hand from the grammar
	// plus the allowlist table, never from user input.
	fixedWords = func() map[string]bool {
		w := map[string]bool{}
		for _, s := range strings.Fields(`SELECT FROM WHERE AND OR NOT EXISTS ANY ORDER BY
			u.id users u channel_consents c c.user_id u.id c.channel c.status granted
			channel consent_status text numeric cart_event_type r r.user_id`) {
			w[s] = true
		}
		for f, spec := range userFields {
			w["u."+spec.Column] = true
			_ = f
		}
		for _, rel := range relations {
			w[rel.Table] = true
			w["r."+rel.TimeColumn] = true
			for _, spec := range rel.Fields {
				w["r."+spec.Column] = true
			}
		}
		return w
	}()
)

// assertFixedGrammar proves the SQL contains nothing but fixed words, $n
// placeholders and punctuation: no user value can be hiding in it.
func assertFixedGrammar(t *testing.T, out Compiled) {
	t.Helper()
	sql := out.SQL
	if n := strings.Count(sql, "'"); n != 2 {
		t.Errorf("SQL has %d single quotes, want 2 (only 'granted'):\n%s", n, sql)
	}
	// $n placeholders: each of 1..len(Args) used exactly once.
	seen := map[string]int{}
	for _, m := range paramRe.FindAllStringSubmatch(sql, -1) {
		seen[m[1]]++
	}
	var idx []string
	for k := range seen {
		idx = append(idx, k)
	}
	sort.Strings(idx)
	if len(seen) != len(out.Args) {
		t.Errorf("SQL uses %d distinct placeholders %v for %d args:\n%s", len(seen), idx, len(out.Args), sql)
	}
	for i := 1; i <= len(out.Args); i++ {
		if seen[itoa(i)] != 1 {
			t.Errorf("placeholder $%d used %d times, want 1:\n%s", i, seen[itoa(i)], sql)
		}
	}
	rest := strings.ReplaceAll(paramRe.ReplaceAllString(sql, ""), "SELECT 1", "SELECT")
	for _, w := range wordRe.FindAllString(rest, -1) {
		if !fixedWords[w] {
			t.Errorf("SQL contains word %q that is not part of the fixed grammar:\n%s", w, sql)
		}
	}
	rest = wordRe.ReplaceAllString(rest, "")
	if strings.Trim(rest, " ()=<>,'[]:") != "" {
		t.Errorf("SQL contains unexpected characters %q:\n%s", rest, sql)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestCompile_noUserTextInSQL(t *testing.T) {
	valid := 0
	for _, c := range injectionCorpus {
		if !c.WantValid {
			continue
		}
		valid++
		t.Run(c.Name, func(t *testing.T) {
			for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
				assertFixedGrammar(t, compileJSON(t, c.JSON, ch))
			}
		})
	}
	if valid < 40 {
		t.Fatalf("corpus has only %d valid cases", valid)
	}
}

func TestCompile_corpusInvalidNeverCompiles(t *testing.T) {
	for _, c := range injectionCorpus {
		if c.WantValid {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			n, err := Parse([]byte(c.JSON))
			if err == nil {
				out, cerr := Compile(n, ChannelSMS, clock.NewFake(testNow))
				if cerr == nil || out.SQL != "" {
					t.Fatalf("hostile rule compiled: %s", out.SQL)
				}
			}
		})
	}
}

type countingClock struct {
	clock.Clock
	n int
}

func (c *countingClock) Now() time.Time { c.n++; return c.Clock.Now() }

func TestCompile_callsClockOnce(t *testing.T) {
	cc := &countingClock{Clock: clock.NewFake(testNow)}
	if _, err := Compile(mustParse(t, sampleRule), ChannelSMS, cc); err != nil {
		t.Fatal(err)
	}
	if cc.n != 1 {
		t.Fatalf("clock read %d times, want 1 (both bounds must share one instant)", cc.n)
	}
}

func TestCompile_deterministic(t *testing.T) {
	a := compileJSON(t, sampleRule, ChannelSMS)
	b := compileJSON(t, sampleRule, ChannelSMS)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same input produced different output")
	}
}

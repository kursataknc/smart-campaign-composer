package segment

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var testCatalog = Catalog{
	Cities:     []string{"Ankara", "Istanbul", "Izmir"},
	Languages:  []string{"en", "tr"},
	Categories: []string{"shoes", "tech"},
}

func TestCheckCatalog(t *testing.T) {
	cases := []struct {
		name    string
		rule    string
		cat     Catalog
		wantErr []string // substrings; nil means the rule must pass
	}{
		{"exact spelling passes", `{"field":"city","op":"eq","value":"Istanbul"}`, testCatalog, nil},
		{"dotted I is rejected and Istanbul is offered", `{"field":"city","op":"eq","value":"İstanbul"}`, testCatalog,
			[]string{"rule", "İstanbul", "not a known city", "Istanbul"}},
		{"lower case is rejected", `{"field":"city","op":"eq","value":"istanbul"}`, testCatalog, []string{"istanbul", "not a known city"}},
		{"in list names the bad entry", `{"field":"city","op":"in","value":["Ankara","Bursa"]}`, testCatalog, []string{"Bursa"}},
		{"neq is checked too", `{"field":"city","op":"neq","value":"Nowhere"}`, testCatalog, []string{"Nowhere"}},
		{"language is checked", `{"field":"language","op":"eq","value":"Turkish"}`, testCatalog, []string{"Turkish", "not a known language", "tr"}},
		{"category inside where is checked", `{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"category","op":"eq","value":"toys"}]}}`, testCatalog,
			[]string{"exists.where[0]", "toys", "not a known category"}},
		{"known category passes", `{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"category","op":"in","value":["shoes","tech"]}]}}`, testCatalog, nil},
		{"event_type and numbers are not catalog fields", `{"not_exists":{"relation":"orders","within_days":30,"where":[{"field":"total","op":"gt","value":5}]}}`, testCatalog, nil},
		{"nested path is reported", `{"and":[{"field":"city","op":"eq","value":"Istanbul"},{"or":[{"field":"city","op":"eq","value":"Gotham"}]}]}`, testCatalog,
			[]string{"and[1].or[0]", "Gotham"}},
		{"empty catalog rejects every value", `{"field":"city","op":"eq","value":"Istanbul"}`, Catalog{}, []string{"Istanbul", "not a known city"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckCatalog(mustParse(t, c.rule), c.cat)
			if c.wantErr == nil {
				if err != nil {
					t.Fatalf("CheckCatalog = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidSegment) {
				t.Fatalf("CheckCatalog = %v, want ErrInvalidSegment", err)
			}
			for _, s := range c.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q lacks %q", err, s)
				}
			}
		})
	}
}

func TestCheckCatalog_ReportsEveryProblemAndBoundsTheList(t *testing.T) {
	err := CheckCatalog(mustParse(t, `{"or":[{"field":"city","op":"eq","value":"A1"},{"field":"language","op":"eq","value":"xx"}]}`), testCatalog)
	if err == nil || !strings.Contains(err.Error(), "A1") || !strings.Contains(err.Error(), "xx") {
		t.Fatalf("both problems should be reported, got %v", err)
	}
	many := make([]string, 50)
	for i := range many {
		many[i] = "City" + string(rune('A'+i%26)) + string(rune('a'+i/26))
	}
	err = CheckCatalog(mustParse(t, `{"field":"city","op":"eq","value":"nope"}`), Catalog{Cities: many})
	if err == nil || strings.Count(err.Error(), "City") > 20 {
		t.Fatalf("allowed list should be capped at 20 entries, got %v", err)
	}
}

func TestCheckCatalog_CutsLongValues(t *testing.T) {
	long := strings.Repeat("x", 60)
	err := CheckCatalog(mustParse(t, `{"field":"city","op":"eq","value":"`+long+`"}`), testCatalog)
	if err == nil || strings.Contains(err.Error(), long) {
		t.Fatalf("long value must be cut in the error, got %v", err)
	}
}

func TestAudienceWarnings(t *testing.T) {
	if got := AudienceWarnings(0); !reflect.DeepEqual(got, []string{"empty_audience"}) {
		t.Fatalf("AudienceWarnings(0) = %v", got)
	}
	for _, n := range []int{1, 5000} {
		if got := AudienceWarnings(n); got != nil {
			t.Fatalf("AudienceWarnings(%d) = %v, want nil", n, got)
		}
	}
}

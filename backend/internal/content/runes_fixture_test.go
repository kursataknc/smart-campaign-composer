package content

import (
	"encoding/json"
	"os"
	"testing"
	"unicode/utf8"
)

// The browser counts limits as Unicode code points (Array.from(s).length).
// frontend/src/lib/runes.test.ts reads the same fixture; this test pins the
// expected numbers to what the backend measures (utf8.RuneCountInString, as in
// limits.go), so the two counters cannot drift apart.
func TestRuneFixtureMatchesBackendCount(t *testing.T) {
	b, err := os.ReadFile("../../testdata/runes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string `json:"name"`
		Text  string `json:"text"`
		Runes int    `json:"runes"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("fixture has only %d cases", len(cases))
	}
	for _, c := range cases {
		if got := utf8.RuneCountInString(c.Text); got != c.Runes {
			t.Errorf("%s: backend counts %d runes, fixture says %d", c.Name, got, c.Runes)
		}
	}
}

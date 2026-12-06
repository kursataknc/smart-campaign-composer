package evalrun

import "testing"

func TestParseHoldout(t *testing.T) {
	for in, want := range map[string]bool{"": false, "only": true} {
		got, err := ParseHoldout(in)
		if err != nil || got != want {
			t.Errorf("ParseHoldout(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	// A value that is neither empty nor "only" used to run the normal set
	// without a word; a billed run must not guess what was meant.
	for _, in := range []string{"1", "true", "ONLY", " only", "yes", "all"} {
		if _, err := ParseHoldout(in); err == nil {
			t.Errorf("ParseHoldout(%q) accepted", in)
		}
	}
}

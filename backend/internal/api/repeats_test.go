package api_test

import (
	"strings"
	"testing"
)

// The notice is counts only, keyed to a revision, and a draft-only read.
func TestRepeatsEndpoint(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule), toolStep(goodContent), toolStep(sampleRule), toolStep(goodContent))
	f.seedSample(t)
	a := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	if _, evs := f.stream(t, a); len(evs) == 0 {
		t.Fatal("no content events")
	}
	if r := f.postJSON(t, "/campaigns/"+a+"/approve", `{"revision":1}`); r.Status != 200 {
		t.Fatalf("approve: %d %s", r.Status, r.Raw)
	}
	b := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	f.stream(t, b)

	r := f.do(t, "GET", "/campaigns/"+b+"/repeats?revision=1", "", "")
	if r.Status != 200 || get(r.JSON, "revision") != 1.0 || get(r.JSON, "sms") != 2.0 || get(r.JSON, "email") != 1.0 || get(r.JSON, "total") != 2.0 ||
		get(r.JSON, "contacted_sms") != 2.0 || get(r.JSON, "contacted_email") != 1.0 || get(r.JSON, "contacted_total") != 2.0 {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if n := strings.Count(r.Raw, ":"); n != 7 {
		t.Errorf("only the revision and the two tiers of counts may be returned, got %s", r.Raw)
	}
	for _, c := range []struct {
		path   string
		status int
		code   string
	}{
		{"/campaigns/" + b + "/repeats?revision=2", 409, "content_changed"},
		{"/campaigns/" + a + "/repeats?revision=1", 409, "invalid_state"},
		{"/campaigns/" + b + "/repeats", 400, "invalid_request"},
		{"/campaigns/" + b + "/repeats?revision=x", 400, "invalid_request"},
		{"/campaigns/" + b + "/repeats?revision=0", 400, "invalid_request"},
		{"/campaigns/nope/repeats?revision=1", 404, ""},
	} {
		got := f.do(t, "GET", c.path, "", "")
		if got.Status != c.status || (c.code != "" && get(got.JSON, "error", "code") != c.code) {
			t.Errorf("%s: %d %s", c.path, got.Status, got.Raw)
		}
	}
}

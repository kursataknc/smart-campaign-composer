package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestListCampaignsEndpoint(t *testing.T) {
	f := newFixture(t)
	empty := f.do(t, "GET", "/campaigns", "", "")
	if empty.Status != 200 || strings.TrimSpace(empty.Raw) != `{"campaigns":[],"next_before":null}` {
		t.Fatalf("empty = %d %s", empty.Status, empty.Raw)
	}
	for i := 0; i < 21; i++ {
		if _, err := f.pool.Exec(context.Background(), `INSERT INTO campaigns (brief, llm_model) VALUES ($1, 'm')`, fmt.Sprint("b", i)); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]int{"": 20, "?limit=100": 21, "?limit=1": 1} {
		r := f.do(t, "GET", "/campaigns"+query, "", "")
		items, _ := get(r.JSON, "campaigns").([]any)
		if r.Status != 200 || len(items) != want {
			t.Errorf("%q: %d, %d items, want %d", query, r.Status, len(items), want)
		}
	}
	page := f.do(t, "GET", "/campaigns", "", "")
	next, _ := get(page.JSON, "next_before").(string)
	rest := f.do(t, "GET", "/campaigns?before="+next, "", "")
	if items, _ := get(rest.JSON, "campaigns").([]any); len(items) != 1 || get(rest.JSON, "next_before") != nil {
		t.Errorf("second page = %s", rest.Raw)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=x", "?limit=", "?limit=1&limit=2", "?before=nope", "?before=", "?offset=1"} {
		r := f.do(t, "GET", "/campaigns"+query, "", "")
		if r.Status != 400 || get(r.JSON, "error", "code") != "invalid_request" {
			t.Errorf("%q: %d %s", query, r.Status, r.Raw)
		}
	}
}

func TestListCampaigns_NoContactDataInTheBody(t *testing.T) {
	f := newFixture(t, toolStep(sampleRule), toolStep(goodContent))
	f.seedSample(t)
	id, _ := get(f.postJSON(t, "/campaigns", briefJSON(sampleBrief)).JSON, "id").(string)
	f.do(t, "POST", "/campaigns/"+id+"/content/stream", "", "")
	if a := f.postJSON(t, "/campaigns/"+id+"/approve", `{"revision":1}`); a.Status != 200 {
		t.Fatalf("approve: %s", a.Raw)
	}
	r := f.do(t, "GET", "/campaigns", "", "")
	if r.Status != 200 || !strings.Contains(r.Raw, id) {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	for _, secret := range []string{"u1@example.test", "u2@example.test", "+905500000001", "+905500000002", "Ayşe", "Mehmet"} {
		if strings.Contains(r.Raw, secret) {
			t.Errorf("the list carries %q: %s", secret, r.Raw)
		}
	}
}

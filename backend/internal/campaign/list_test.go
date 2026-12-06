package campaign

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// listed inserts a campaign with an explicit created_at (the column defaults to
// the database's now()).
func listed(t *testing.T, e *env, n int, at time.Time) string {
	t.Helper()
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO campaigns (id, brief, llm_model, created_at) VALUES ($1::uuid, $2, 'm', $3)`,
		id, fmt.Sprintf("brief %d", n), at); err != nil {
		t.Fatal(err)
	}
	return id
}

func briefs(items []ListItem) (out []string) {
	for _, i := range items {
		out = append(out, i.Brief)
	}
	return out
}

func TestList_NewestFirstAndPagesCoverEveryRowOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	listed(t, e, 1, testNow)
	listed(t, e, 2, testNow.Add(time.Minute)) // 2 and 3 share a timestamp: id breaks the tie
	listed(t, e, 3, testNow.Add(time.Minute))
	listed(t, e, 4, testNow.Add(2*time.Minute))

	first, next, err := e.svc.List(ctx, ListOptions{Limit: 2})
	if err != nil || next == "" {
		t.Fatalf("next=%q err=%v", next, err)
	}
	listed(t, e, 5, testNow.Add(time.Hour)) // arrives between the pages
	second, end, err := e.svc.List(ctx, ListOptions{Limit: 2, Before: next})
	if err != nil || end != "" {
		t.Fatalf("end=%q err=%v", end, err)
	}
	got := fmt.Sprint(briefs(first), briefs(second))
	if got != "[brief 4 brief 3] [brief 2 brief 1]" {
		t.Errorf("pages = %s", got)
	}
}

func TestList_CountsAndEmpty(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	items, next, err := e.svc.List(ctx, ListOptions{Limit: 20})
	if err != nil || items == nil || len(items) != 0 || next != "" {
		t.Fatalf("empty list = %#v %q %v", items, next, err)
	}
	a := campaignWithMessages(t, e, "completed", "failed", "sent", "sent", "skipped")
	b := campaignWithMessages(t, e, "sending", "queued")
	items, _, err = e.svc.List(ctx, ListOptions{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]MessageTotals{}
	for _, i := range items {
		got[i.ID] = i.Messages
	}
	if got[a] != (MessageTotals{Total: 4, Sent: 2, Failed: 1, Skipped: 1}) || got[b] != (MessageTotals{Total: 1}) {
		t.Errorf("counts = %+v", got)
	}
}

func TestList_UnknownCursorIsAnEmptyPage(t *testing.T) {
	e := newEnv(t)
	listed(t, e, 1, testNow)
	items, next, err := e.svc.List(context.Background(), ListOptions{Limit: 20, Before: "00000000-0000-4000-8000-999999999999"})
	if err != nil || len(items) != 0 || next != "" {
		t.Fatalf("%v %q %v", items, next, err)
	}
}

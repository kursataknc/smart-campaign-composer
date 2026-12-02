package campaign

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
	"smartcampaign/internal/testdb"
)

const sampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder."

func toolStep(raw string) llm.Step {
	return llm.Step{Resp: llm.Response{ToolInput: raw, Stop: llm.StopToolUse, Model: "fake-1"}}
}

type env struct {
	pool  *pgxpool.Pool
	svc   *Service
	model *llm.FakeModel
	clk   *clock.Fake
}

func newEnv(t *testing.T, steps ...llm.Step) *env {
	t.Helper()
	pool := testdb.New(t)
	model := llm.NewFakeModel(steps...)
	clk := clock.NewFake(testNow)
	svc := NewService(Deps{Pool: pool, LLM: llm.NewService(model, llm.NewPGRecorder(pool), llm.Config{Model: "fake-1"}), Clock: clk, Model: "fake-1"})
	return &env{pool: pool, svc: svc, model: model, clk: clk}
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// seedSample: two Istanbul cart users reachable (one on sms only, one on both),
// one who bought, one in Ankara.
func seedSample(t *testing.T, pool *pgxpool.Pool) {
	addUser(t, pool, userSpec{ID: 1, First: "Ayşe", SMS: "granted", Email: "revoked", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 2, First: "Mehmet", SMS: "granted", Email: "granted", CartDaysAgo: 5})
	addUser(t, pool, userSpec{ID: 3, First: "Can", SMS: "granted", Email: "granted", CartDaysAgo: 5, OrderDaysAgo: 1})
	addUser(t, pool, userSpec{ID: 4, First: "Eda", SMS: "granted", Email: "granted", CartDaysAgo: 5, City: "Ankara"})
}

func TestCreate_StoresRuleAndAudience(t *testing.T) {
	e := newEnv(t, toolStep(" "+sampleRule))
	seedSample(t, e.pool)
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != StatusDraft || c.Segment == nil {
		t.Fatalf("campaign = %+v", c)
	}
	rule, _ := segment.Parse([]byte(sampleRule))
	want, _ := segment.Marshal(rule)
	if string(c.Segment.Rule) != string(want) {
		t.Errorf("rule = %s, want canonical %s", c.Segment.Rule, want)
	}
	if got, w := c.Segment.Shown, (Counts{SMS: 2, Email: 1, Total: 2}); got != w {
		t.Errorf("shown = %+v, want %+v", got, w)
	}
	var stored string
	var size, ssms, semail, shown int
	err = e.pool.QueryRow(context.Background(), `SELECT segment_rule::text, segment_size, shown_sms, shown_email, shown_size FROM campaigns WHERE id=$1`, c.ID).
		Scan(&stored, &size, &ssms, &semail, &shown)
	if err != nil || size != 2 || ssms != 2 || semail != 1 || shown != 2 || !strings.Contains(stored, `"within_days": 30`) {
		t.Errorf("row = %q %d %d %d %d, %v", stored, size, ssms, semail, shown, err)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE campaign_id=$1 AND kind='segment'`, c.ID); n != 1 {
		t.Errorf("llm_calls linked to the campaign = %d, want 1", n)
	}
}

func TestCreate_EmptyAudienceWarns(t *testing.T) {
	e := newEnv(t, toolStep(sampleRule))
	addUser(t, e.pool, userSpec{ID: 1, SMS: "granted", Email: "granted"}) // Istanbul exists in the catalog, nobody has a cart event
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	if c.Segment.Shown.Total != 0 || len(c.Segment.Warnings) != 1 || c.Segment.Warnings[0] != "empty_audience" || c.Status != StatusDraft {
		t.Errorf("campaign = %+v", c)
	}
}

func TestCreate_BriefRejectedBeforeInsert(t *testing.T) {
	e := newEnv(t)
	for name, tc := range map[string]struct {
		brief string
		want  error
	}{
		"blank":    {"  \n ", llm.ErrBriefEmpty},
		"too long": {strings.Repeat("ş", llm.MaxBriefRunes+1), llm.ErrBriefTooLong},
		"nul":      {"a\x00b", ErrBriefInvalid},
		"escape":   {"a\x1bb", ErrBriefInvalid},
	} {
		if _, err := e.svc.Create(context.Background(), tc.brief); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM campaigns`); n != 0 {
		t.Errorf("campaigns = %d, want 0", n)
	}
	if n := len(e.model.Requests()); n != 0 {
		t.Errorf("model calls = %d, want 0", n)
	}
	if _, err := e.svc.Create(context.Background(), "satır 1\nsatır 2\tsekme"); errors.Is(err, ErrBriefInvalid) {
		t.Error("newline and tab must be allowed in a brief")
	}
}

func TestCreate_LLMFailureKeepsDraft(t *testing.T) {
	e := newEnv(t, toolStep(`{"nope":1}`), toolStep(`{"nope":2}`))
	seedSample(t, e.pool)
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if !errors.Is(err, llm.ErrInvalidOutput) {
		t.Fatalf("err = %v, want ErrInvalidOutput", err)
	}
	if c.ID == "" {
		t.Fatal("the returned campaign must carry the draft id")
	}
	if n := e.count(t, `SELECT count(*) FROM campaigns WHERE id=$1 AND status='draft' AND segment_rule IS NULL`, c.ID); n != 1 {
		t.Errorf("draft without rule = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE campaign_id=$1`, c.ID); n != 2 {
		t.Errorf("llm_calls = %d, want 2", n)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE campaign_id=$1 AND repaired`, c.ID); n != 1 {
		t.Errorf("repaired calls = %d, want 1", n)
	}
}

func TestGet_NotFound(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-uuid", "", "' OR 1=1 --"} {
		if _, err := e.svc.Get(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestGet_ReturnsDraft(t *testing.T) {
	e := newEnv(t, toolStep(sampleRule))
	seedSample(t, e.pool)
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.svc.Get(context.Background(), c.ID)
	if err != nil || g.Brief != sampleBrief || g.Status != StatusDraft || g.Model != "fake-1" || g.Segment == nil || g.Segment.Shown != c.Segment.Shown || g.Content != nil || g.Approval != nil {
		t.Errorf("Get = %+v, %v", g, err)
	}
}

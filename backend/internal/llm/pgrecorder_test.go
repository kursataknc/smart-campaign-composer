package llm_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/llm"
	"smartcampaign/internal/testdb"
)

type row struct {
	campaign             *string
	kind, model          string
	raw                  string
	errs                 string
	repaired             bool
	in, out, latency     int
	stop                 string
	cacheRead, cacheMake int
}

func lastRow(t *testing.T, pool *pgxpool.Pool) row {
	t.Helper()
	var r row
	err := pool.QueryRow(context.Background(), `SELECT campaign_id::text, kind, model, raw_response::text, validation_errors::text, repaired,
		input_tokens, output_tokens, latency_ms, stop_reason, cache_read_tokens, cache_creation_tokens
		FROM llm_calls ORDER BY id DESC LIMIT 1`).
		Scan(&r.campaign, &r.kind, &r.model, &r.raw, &r.errs, &r.repaired, &r.in, &r.out, &r.latency, &r.stop, &r.cacheRead, &r.cacheMake)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func toolInput(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT raw_response->>'tool_input' FROM llm_calls ORDER BY id DESC LIMIT 1`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPGRecorder_StoresMalformedRawText(t *testing.T) {
	pool := testdb.New(t)
	rec := llm.NewPGRecorder(pool)
	for _, raw := range []string{`{"field":`, `not json at all`, "", `{"a":"ü"}`} {
		if err := rec.Record(context.Background(), llm.CallRecord{Kind: llm.KindSegment, Model: "m", RawResponse: raw}); err != nil {
			t.Fatalf("Record(%q): %v", raw, err)
		}
		if got := toolInput(t, pool); got != raw {
			t.Fatalf("stored %q, want %q", got, raw)
		}
	}
}

func TestPGRecorder_StoresNULBytesAndInvalidUTF8WithoutFailing(t *testing.T) {
	pool := testdb.New(t)
	rec := llm.NewPGRecorder(pool)
	raw := "{\"value\":\"a\x00b\xff\"}"
	if err := rec.Record(context.Background(), llm.CallRecord{Kind: llm.KindSegment, Model: "m", RawResponse: raw}); err != nil {
		t.Fatalf("a hostile model answer must not break auditing: %v", err)
	}
	got := toolInput(t, pool)
	if strings.ContainsRune(got, 0) || !strings.Contains(got, `"value":"a`) {
		t.Fatalf("stored %q", got)
	}
	var flag bool
	if err := pool.QueryRow(context.Background(), `SELECT coalesce((raw_response->>'sanitized')::boolean, false) FROM llm_calls`).Scan(&flag); err != nil || !flag {
		t.Fatalf("a changed raw text must be flagged: %v %v", flag, err)
	}
}

func TestPGRecorder_StoresErrorsRepairedTokensLatency(t *testing.T) {
	pool := testdb.New(t)
	var campaign string
	if err := pool.QueryRow(context.Background(), `INSERT INTO campaigns(brief) VALUES ('b') RETURNING id::text`).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	rec := llm.NewPGRecorder(pool)
	err := rec.Record(context.Background(), llm.CallRecord{
		CampaignID: campaign, Kind: llm.KindContent, Model: "claude-x", RawResponse: `{"sms_body":"x"}`,
		Stop: llm.StopToolUse, ValidationErrors: []string{"sms_body: too long", `quote " and ü`}, Repaired: true,
		Usage: llm.Usage{Input: 100, Output: 20, CacheRead: 70, CacheCreation: 30}, Latency: 1234 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := lastRow(t, pool)
	var errs []string
	if err := json.Unmarshal([]byte(r.errs), &errs); err != nil || len(errs) != 2 || errs[1] != `quote " and ü` {
		t.Fatalf("validation_errors = %s (%v)", r.errs, err)
	}
	if r.campaign == nil || *r.campaign != campaign || r.kind != "content" || r.model != "claude-x" || !r.repaired ||
		r.in != 100 || r.out != 20 || r.cacheRead != 70 || r.cacheMake != 30 || r.latency != 1234 || r.stop != "tool_use" {
		t.Fatalf("row = %+v", r)
	}
}

func TestPGRecorder_NullCampaignAndEmptyErrors(t *testing.T) {
	pool := testdb.New(t)
	rec := llm.NewPGRecorder(pool)
	if err := rec.Record(context.Background(), llm.CallRecord{Kind: llm.KindSegment, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	r := lastRow(t, pool)
	if r.campaign != nil || r.errs != "[]" {
		t.Fatalf("campaign=%v errs=%s", r.campaign, r.errs)
	}
}

func TestPGRecorder_BadCampaignIDIsAnError(t *testing.T) {
	pool := testdb.New(t)
	if err := llm.NewPGRecorder(pool).Record(context.Background(), llm.CallRecord{CampaignID: "not-a-uuid", Kind: llm.KindSegment, Model: "m"}); err == nil {
		t.Fatal("want an error")
	}
}

func TestPGRecorder_UnknownKindIsAnError(t *testing.T) {
	pool := testdb.New(t)
	if err := llm.NewPGRecorder(pool).Record(context.Background(), llm.CallRecord{Kind: "other", Model: "m"}); err == nil {
		t.Fatal("the llm_calls kind check must reject it")
	}
}

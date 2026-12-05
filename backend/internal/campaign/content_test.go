package campaign

import (
	"context"
	"errors"
	"strings"
	"testing"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
)

const goodContent = `{"sms_body":"Merhaba {{first_name}}, sepetin seni bekliyor! %30 indirim.","email_subject":"{{first_name}}, %30 indirim seni bekliyor","email_body":"Merhaba {{first_name}},\n\nSepetindekiler seni bekliyor."}`

func contentStep(raw string, deltas ...string) llm.Step {
	st := toolStep(raw)
	st.Deltas = deltas
	return st
}

// draftEnv returns an env with the sample audience and a created draft whose
// first scripted answer was the rule; later steps are the given content answers.
func draftEnv(t *testing.T, steps ...llm.Step) (*env, string) {
	t.Helper()
	e := newEnv(t, append([]llm.Step{toolStep(sampleRule)}, steps...)...)
	seedSample(t, e.pool)
	c, err := e.svc.Create(context.Background(), sampleBrief)
	if err != nil {
		t.Fatal(err)
	}
	return e, c.ID
}

func drain(t *testing.T, e *env, id string) []ContentEvent {
	t.Helper()
	seq, err := e.svc.StreamContent(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var evs []ContentEvent
	for ev := range seq {
		evs = append(evs, ev)
	}
	return evs
}

func TestStream_FinalPersistsBothChannels(t *testing.T) {
	e, id := draftEnv(t, contentStep(goodContent, `{"sms_body":"Merhaba {{first`, `_name}}, sepetin","email_subject":"Kon`))
	evs := drain(t, e, id)
	if len(evs) < 2 || evs[0].Kind != llm.EventPreview {
		t.Fatalf("events = %+v", evs)
	}
	last := evs[len(evs)-1]
	if last.Kind != llm.EventFinal || last.Content == nil || last.Content.Revision != 1 || last.Content.Source != "llm" {
		t.Fatalf("last = %+v", last)
	}
	for _, ev := range evs[:len(evs)-1] {
		if ev.Kind == llm.EventFinal || ev.Content != nil {
			t.Fatalf("only the last event may be final: %+v", ev)
		}
	}
	var smsBody string
	var smsSubject *string
	var rev, worst int
	var src string
	err := e.pool.QueryRow(context.Background(), `SELECT body, subject, revision, source, (validation->>'max_first_name_runes')::int
		FROM campaign_contents WHERE campaign_id=$1::uuid AND channel='sms'`, id).Scan(&smsBody, &smsSubject, &rev, &src, &worst)
	if err != nil || smsSubject != nil || rev != 1 || src != "llm" || worst != 6 || !strings.HasPrefix(smsBody, "Merhaba {{first_name}}") {
		t.Errorf("sms row = %q %v %d %s %d, %v (worst must be the longest audience name, Mehmet = 6)", smsBody, smsSubject, rev, src, worst, err)
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid AND channel='email' AND subject LIKE '%%indirim%%' AND revision=1`, id); n != 1 {
		t.Errorf("email row count = %d, want 1", n)
	}
}

func TestStream_SecondRevision(t *testing.T) {
	e, id := draftEnv(t, contentStep(goodContent), contentStep(goodContent))
	drain(t, e, id)
	evs := drain(t, e, id)
	if got := evs[len(evs)-1].Content.Revision; got != 2 {
		t.Fatalf("revision = %d, want 2", got)
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id); n != 4 {
		t.Errorf("rows = %d, want 4 (2 revisions x 2 channels)", n)
	}
}

func TestStream_ErrorWritesNothing(t *testing.T) {
	e, id := draftEnv(t, contentStep(`{"sms_body":"x"}`), contentStep(`{"sms_body":"y"}`))
	evs := drain(t, e, id)
	last := evs[len(evs)-1]
	if last.Kind != llm.EventError || !errors.Is(last.Err, llm.ErrInvalidOutput) {
		t.Fatalf("last = %+v", last)
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents`); n != 0 {
		t.Errorf("content rows = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE campaign_id=$1::uuid AND kind='content'`, id); n != 2 {
		t.Errorf("content llm_calls = %d, want 2", n)
	}
}

func TestStream_ClientLeaves(t *testing.T) {
	e, id := draftEnv(t, contentStep(goodContent, `{"sms_body":"Merha`, `ba {{first_name}}","email_subject":"Konu`, `","email_body":"x"}`))
	seq, err := e.svc.StreamContent(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for ev := range seq {
		if ev.Kind == llm.EventPreview {
			break
		}
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents`); n != 0 {
		t.Errorf("content rows = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE kind='content'`); n > 1 {
		t.Errorf("content model calls = %d, want at most 1 (no repair after the client left)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM llm_calls WHERE repaired`); n != 0 {
		t.Errorf("repair calls = %d, want 0", n)
	}
}

func TestStream_Preconditions(t *testing.T) {
	e, id := draftEnv(t)
	if _, err := e.svc.StreamContent(context.Background(), "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET status='approved' WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StreamContent(context.Background(), id); !errors.Is(err, ErrInvalidState) {
		t.Errorf("approved campaign: %v", err)
	}
	var bare string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO campaigns (brief) VALUES ('x') RETURNING id::text`).Scan(&bare); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StreamContent(context.Background(), bare); !errors.Is(err, ErrNoSegment) {
		t.Errorf("campaign without rule: %v", err)
	}
}

func TestEdit_NewRevisionRevalidated(t *testing.T) {
	e, id := draftEnv(t, contentStep(goodContent))
	drain(t, e, id)
	ctx := context.Background()
	ok := content.Content{SMSBody: "Selam {{first_name}}!", EmailSubject: "Konu", EmailBody: "Gövde"}
	v, err := e.svc.EditContent(ctx, id, ok)
	if err != nil || v.Revision != 2 || v.Source != "human_edit" || v.SMSBody != ok.SMSBody {
		t.Fatalf("edit = %+v, %v", v, err)
	}
	rows := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id)
	for name, bad := range map[string]content.Content{
		"sms over limit":  {SMSBody: strings.Repeat("a", 161), EmailSubject: "s", EmailBody: "b"},
		"unknown var":     {SMSBody: "Hi {{last_name}}", EmailSubject: "s", EmailBody: "b"},
		"subject newline": {SMSBody: "Hi", EmailSubject: "s\r\nBcc: x", EmailBody: "b"},
		"empty body":      {SMSBody: "Hi", EmailSubject: "s", EmailBody: " "},
	} {
		if _, err := e.svc.EditContent(ctx, id, bad); !errors.Is(err, content.ErrInvalidContent) {
			t.Errorf("%s: err = %v, want ErrInvalidContent", name, err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM campaign_contents WHERE campaign_id=$1::uuid`, id); n != rows {
		t.Errorf("rejected edits wrote rows: %d -> %d", rows, n)
	}
	if _, err := e.svc.EditContent(ctx, id, content.Content{SMSBody: strings.Repeat("a", 161), EmailSubject: "s", EmailBody: "b"}); !errors.Is(err, content.ErrOverLimit) {
		t.Errorf("over limit must wrap ErrOverLimit, got %v", err)
	}
}

func TestEdit_UsesFreshWorstCase(t *testing.T) {
	e, id := draftEnv(t)
	ctx := context.Background()
	// 106 literal runes + {{first_name}}: fits for short names, not for a 70-rune name.
	c := content.Content{SMSBody: strings.Repeat("x", 106) + "{{first_name}}", EmailSubject: "s", EmailBody: "b"}
	if _, err := e.svc.EditContent(ctx, id, c); err != nil {
		t.Fatalf("short-name audience: %v", err)
	}
	addUser(t, e.pool, userSpec{ID: 9, First: strings.Repeat("n", 70), SMS: "granted", Email: "granted", CartDaysAgo: 2})
	if _, err := e.svc.EditContent(ctx, id, c); !errors.Is(err, content.ErrOverLimit) {
		t.Errorf("with a 70-rune name in the audience: err = %v, want ErrOverLimit", err)
	}
}

func TestEdit_Preconditions(t *testing.T) {
	e, id := draftEnv(t)
	c := content.Content{SMSBody: "a", EmailSubject: "s", EmailBody: "b"}
	if _, err := e.svc.EditContent(context.Background(), "nope", c); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE campaigns SET status='approved' WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditContent(context.Background(), id, c); !errors.Is(err, ErrInvalidState) {
		t.Errorf("approved: %v", err)
	}
}

// A stored revision keeps the name budget it was validated with, which is what
// approval uses; only a new revision sees today's audience.
func TestNameBudget_AudienceChangesAfterRevision(t *testing.T) {
	e, id := draftEnv(t)
	ctx := context.Background()
	long := content.Content{SMSBody: strings.Repeat("x", 106) + "{{first_name}}", EmailSubject: "s", EmailBody: "b"}
	short := content.Content{SMSBody: "Selam {{first_name}}", EmailSubject: "s", EmailBody: "b"}
	stored := func() int {
		t.Helper()
		c, err := e.svc.Get(ctx, id)
		if err != nil || c.Content == nil {
			t.Fatalf("get: %+v, %v", c, err)
		}
		return c.Content.MaxFirstNameRunes
	}
	save := func(c content.Content, want int) {
		t.Helper()
		v, err := e.svc.EditContent(ctx, id, c)
		if err != nil || v.MaxFirstNameRunes != want {
			t.Fatalf("edit: budget %d, %v; want %d", v.MaxFirstNameRunes, err, want)
		}
	}

	save(short, 6)
	addUser(t, e.pool, userSpec{ID: 9, First: strings.Repeat("n", 70), SMS: "granted", Email: "granted", CartDaysAgo: 2})
	if got := stored(); got != 6 {
		t.Errorf("after a longer name joined, the stored budget = %d, want 6", got)
	}
	if _, err := e.svc.EditContent(ctx, id, long); !errors.Is(err, content.ErrOverLimit) {
		t.Errorf("edit with the longer name = %v, want ErrOverLimit", err)
	}
	save(short, 70)

	if _, err := e.pool.Exec(ctx, `UPDATE channel_consents SET status = 'revoked' WHERE user_id = 9`); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != 70 {
		t.Errorf("after the longest name left, the stored budget = %d, want 70", got)
	}
	save(long, 6)
}

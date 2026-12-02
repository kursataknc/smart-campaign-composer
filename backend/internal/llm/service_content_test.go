package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"smartcampaign/internal/content"
)

func contentJSON(sms, subject, body string) string {
	b, _ := json.Marshal(map[string]string{"sms_body": sms, "email_subject": subject, "email_body": body})
	return string(b)
}

func chunks(s string, n int) []string {
	r := []rune(s)
	var out []string
	for i := 0; i < len(r); i += n {
		out = append(out, string(r[i:min(i+n, len(r))]))
	}
	return out
}

func contentStep(raw string) Step {
	st := toolStep(raw)
	st.Deltas = chunks(raw, 20)
	return st
}

var goodContent = contentJSON("Merhaba {{first_name}}, sepetin seni bekliyor! %30 indirim.", "Sepetin için %30 indirim", "Selam {{first_name}}, sepetindekiler seni bekliyor.")

func creq() ContentRequest {
	return ContentRequest{
		CampaignID: "c1",
		Brief:      sampleBrief,
		Audience:   Audience{Size: 321, RuleJSON: []byte(`{"field":"city","op":"eq","value":"Istanbul"}`)},
		Worst:      content.WorstCase{MaxFirstNameRunes: 12},
	}
}

func collect(seq func(func(ContentEvent) bool)) []ContentEvent {
	var evs []ContentEvent
	seq(func(e ContentEvent) bool { evs = append(evs, e); return true })
	return evs
}

func kinds(evs []ContentEvent) []EventKind {
	var k []EventKind
	for _, e := range evs {
		k = append(k, e.Kind)
	}
	return k
}

func TestStream_PreviewsThenFinalOnly(t *testing.T) {
	svc, _, _ := newSvc(contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	if len(evs) < 3 {
		t.Fatalf("events = %v", kinds(evs))
	}
	for i, e := range evs[:len(evs)-1] {
		if e.Kind != EventPreview || e.Final != nil {
			t.Fatalf("event %d = %v, only the last event may be final", i, e.Kind)
		}
	}
	last := evs[len(evs)-1]
	if last.Kind != EventFinal || last.Final == nil || last.Err != nil {
		t.Fatalf("last = %+v", last)
	}
	prev := 0
	for _, e := range evs[:len(evs)-1] {
		n := len(e.Partial.SMSBody) + len(e.Partial.EmailSubject) + len(e.Partial.EmailBody)
		if n < prev {
			t.Fatalf("previews must be cumulative")
		}
		prev = n
	}
}

func TestStream_FinalCarriesValidatedAndRenderable(t *testing.T) {
	svc, _, rec := newSvc(contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	fin := evs[len(evs)-1].Final
	r, err := fin.Render(map[string]string{"first_name": "Ayşe"})
	if err != nil || !strings.HasPrefix(r.SMSBody, "Merhaba Ayşe,") {
		t.Fatalf("render = %+v, %v", r, err)
	}
	if recs := rec.Records(); len(recs) != 1 || recs[0].Kind != KindContent || recs[0].CampaignID != "c1" {
		t.Fatalf("records = %+v", recs)
	}
}

func TestStream_OverLimitSMSRetriesOnceThenFinal(t *testing.T) {
	over := contentJSON(strings.Repeat("a", 161), "Konu", "Gövde {{first_name}}")
	svc, m, _ := newSvc(contentStep(over), contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	retries := 0
	for _, e := range evs {
		if e.Kind == EventRetry {
			retries++
		}
	}
	last := evs[len(evs)-1]
	if retries != 1 || last.Kind != EventFinal || !last.Repaired {
		t.Fatalf("kinds = %v, repaired=%v", kinds(evs), last.Repaired)
	}
	reqs := m.Requests()
	if len(reqs) != 2 || !strings.Contains(reqs[1].User, "limit is 160") {
		t.Fatalf("repair prompt = %q", reqs[1].User)
	}
}

func TestStream_RetryResetsPreview(t *testing.T) {
	over := contentJSON(strings.Repeat("a", 161), "Konu", "Gövde")
	svc, _, _ := newSvc(contentStep(over), contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	var before, after int
	seenRetry := false
	for _, e := range evs {
		switch {
		case e.Kind == EventRetry:
			seenRetry = true
		case e.Kind == EventPreview && !seenRetry:
			before = max(before, len(e.Partial.SMSBody))
		case e.Kind == EventPreview && seenRetry && after == 0:
			after = len(e.Partial.SMSBody)
		}
	}
	if !seenRetry || before < 100 || after >= before {
		t.Fatalf("after a retry the previews must restart: before=%d after=%d", before, after)
	}
}

func TestStream_OverLimitTwiceIsErrorEvent(t *testing.T) {
	over := contentJSON(strings.Repeat("a", 161), "Konu", "Gövde")
	svc, m, _ := newSvc(contentStep(over), contentStep(over), contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	last := evs[len(evs)-1]
	if last.Kind != EventError || !errors.Is(last.Err, ErrInvalidOutput) || !strings.Contains(last.Err.Error(), "limit is 160") {
		t.Fatalf("last = %+v", last)
	}
	for _, e := range evs {
		if e.Kind == EventFinal || e.Final != nil {
			t.Fatalf("a final event must never exist for rejected content")
		}
	}
	if len(m.Requests()) != 2 || m.Remaining() != 1 {
		t.Fatalf("calls = %d", len(m.Requests()))
	}
}

func TestStream_UnknownVariableIsRejected(t *testing.T) {
	bad := contentJSON("Merhaba {{surname}}", "Konu", "Gövde")
	svc, _, _ := newSvc(contentStep(bad), contentStep(bad))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	last := evs[len(evs)-1]
	if last.Kind != EventError || !strings.Contains(last.Err.Error(), "surname") {
		t.Fatalf("last = %+v", last)
	}
}

func TestStream_BadJSONShapeIsRejected(t *testing.T) {
	for name, bad := range map[string]string{
		"extra key":     `{"sms_body":"a","email_subject":"b","email_body":"c","sql":"x"}`,
		"missing key":   `{"sms_body":"a","email_subject":"b"}`,
		"wrong type":    `{"sms_body":1,"email_subject":"b","email_body":"c"}`,
		"trailing":      goodContent + ` {"x":1}`,
		"not an object": `["a"]`,
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, _ := newSvc(toolStep(bad), toolStep(bad))
			evs := collect(svc.StreamContent(context.Background(), creq()))
			if last := evs[len(evs)-1]; last.Kind != EventError || !errors.Is(last.Err, ErrInvalidOutput) {
				t.Fatalf("last = %+v", last)
			}
		})
	}
}

func TestStream_TruncatedNeverFinal(t *testing.T) {
	st := contentStep(goodContent) // complete, valid text, but the model said max_tokens
	st.Resp.Stop = StopMaxTokens
	svc, m, _ := newSvc(st, contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), creq()))
	last := evs[len(evs)-1]
	if last.Kind != EventError || !errors.Is(last.Err, ErrTruncated) || len(m.Requests()) != 1 {
		t.Fatalf("last=%+v calls=%d", last, len(m.Requests()))
	}
	for _, e := range evs {
		if e.Kind == EventFinal {
			t.Fatalf("truncated output must never become final")
		}
	}
}

func TestStream_RefusalIsError(t *testing.T) {
	svc, _, _ := newSvc(Step{Resp: Response{Stop: StopRefusal}})
	evs := collect(svc.StreamContent(context.Background(), creq()))
	if len(evs) != 1 || evs[0].Kind != EventError || !errors.Is(evs[0].Err, ErrRefused) {
		t.Fatalf("events = %+v", evs)
	}
}

func TestStream_ConsumerBreakStopsCalls(t *testing.T) {
	over := contentJSON(strings.Repeat("a", 161), "Konu", "Gövde")
	svc, m, _ := newSvc(contentStep(over), contentStep(goodContent))
	n := 0
	for range svc.StreamContent(context.Background(), creq()) {
		n++
		break
	}
	if n != 1 || len(m.Requests()) != 1 || m.Remaining() != 1 {
		t.Fatalf("events=%d calls=%d remaining=%d: no repair call may follow a consumer that left", n, len(m.Requests()), m.Remaining())
	}
}

func TestStream_ContextCancelledIsErrorEvent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc, _, _ := newSvc(contentStep(goodContent))
	evs := collect(svc.StreamContent(ctx, creq()))
	if last := evs[len(evs)-1]; last.Kind != EventError || !errors.Is(last.Err, context.Canceled) {
		t.Fatalf("events = %+v", evs)
	}
}

type ctxRecorder struct{ MemoryRecorder }

func (r *ctxRecorder) Record(ctx context.Context, rec CallRecord) error {
	if ctx.Err() != nil {
		return ctx.Err() // behaves like a database call on a cancelled context
	}
	return r.MemoryRecorder.Record(ctx, rec)
}

func TestStream_AuditSurvivesConsumerLeaving(t *testing.T) {
	rec := &ctxRecorder{}
	svc := NewService(NewFakeModel(contentStep(goodContent)), rec, Config{Model: "m"})
	for range svc.StreamContent(context.Background(), creq()) {
		break // leaves during the first preview; the call's audit record must still be written
	}
	if len(rec.Records()) != 1 {
		t.Fatalf("records = %d", len(rec.Records()))
	}
}

func TestStream_PromptStatesWorstCaseAndAudienceNotUserData(t *testing.T) {
	svc, m, _ := newSvc(contentStep(goodContent))
	collect(svc.StreamContent(context.Background(), creq()))
	r := m.Requests()[0]
	all := strings.Join(r.System, "\n") + "\n" + r.User
	for _, want := range []string{"12", "321", `"city"`, "{{first_name}}", "160", "80", ToolContent} {
		if !strings.Contains(all, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if r.Tool.Name != ToolContent || r.Tool.Schema["additionalProperties"] != false {
		t.Fatalf("tool = %+v", r.Tool)
	}
}

func TestStream_WorstCaseUsedForValidation(t *testing.T) {
	// 130 literal runes + a first name of up to 40 runes is 170 > 160.
	long := contentJSON(strings.Repeat("a", 130)+"{{first_name}}", "Konu", "Gövde")
	req := creq()
	req.Worst.MaxFirstNameRunes = 40
	svc, m, _ := newSvc(contentStep(long), contentStep(goodContent))
	evs := collect(svc.StreamContent(context.Background(), req))
	if last := evs[len(evs)-1]; last.Kind != EventFinal || len(m.Requests()) != 2 {
		t.Fatalf("kinds = %v", kinds(evs))
	}
}

func TestStream_BriefProblemsMakeNoCall(t *testing.T) {
	svc, m, _ := newSvc(contentStep(goodContent))
	req := creq()
	req.Brief = strings.Repeat("x", MaxBriefRunes+1)
	evs := collect(svc.StreamContent(context.Background(), req))
	if len(evs) != 1 || !errors.Is(evs[0].Err, ErrBriefTooLong) || len(m.Requests()) != 0 {
		t.Fatalf("events=%+v calls=%d", evs, len(m.Requests()))
	}
}

func TestService_ImplementsClient(t *testing.T) {
	var _ Client = (*Service)(nil)
}

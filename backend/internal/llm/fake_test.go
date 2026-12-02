package llm

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	"smartcampaign/internal/content"
	"smartcampaign/internal/segment"
)

func TestFakeModel_ReplaysStepsInOrderAndRecordsRequests(t *testing.T) {
	m := NewFakeModel(
		Step{Resp: Response{ToolInput: `{"a":1}`, Stop: StopToolUse}},
		Step{Resp: Response{ToolInput: `{"b":2}`, Stop: StopToolUse}},
	)
	r1, err := m.Call(context.Background(), Request{Kind: KindSegment, User: "one"}, nil)
	if err != nil || r1.ToolInput != `{"a":1}` {
		t.Fatalf("first = %+v, %v", r1, err)
	}
	r2, err := m.Call(context.Background(), Request{Kind: KindContent, User: "two", Prior: &Prior{ToolInput: "x", Errors: []string{"e"}}}, nil)
	if err != nil || r2.ToolInput != `{"b":2}` {
		t.Fatalf("second = %+v, %v", r2, err)
	}
	reqs := m.Requests()
	if len(reqs) != 2 || reqs[0].User != "one" || reqs[1].Kind != KindContent || reqs[1].Prior == nil || reqs[1].Prior.Errors[0] != "e" {
		t.Fatalf("recorded requests = %+v", reqs)
	}
	if m.Remaining() != 0 {
		t.Fatalf("Remaining = %d", m.Remaining())
	}
}

func TestFakeModel_ExhaustedScriptIsAnError(t *testing.T) {
	m := NewFakeModel()
	if _, err := m.Call(context.Background(), Request{}, nil); !errors.Is(err, ErrScriptExhausted) {
		t.Fatalf("err = %v", err)
	}
	if len(m.Requests()) != 1 {
		t.Fatalf("the unexpected call must still be recorded, got %d", len(m.Requests()))
	}
}

func TestFakeModel_StreamsDeltasToCallback(t *testing.T) {
	m := NewFakeModel(Step{Deltas: []string{`{"sms`, `_body":"x"}`}, Resp: Response{ToolInput: `{"sms_body":"x"}`, Stop: StopToolUse}})
	var got []string
	if _, err := m.Call(context.Background(), Request{}, func(d string) { got = append(got, d) }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{`{"sms`, `_body":"x"}`}) {
		t.Fatalf("deltas = %v", got)
	}
	m = NewFakeModel(Step{Deltas: []string{"zzz"}, Resp: Response{Stop: StopToolUse}})
	if _, err := m.Call(context.Background(), Request{}, nil); err != nil { // nil callback must be fine
		t.Fatal(err)
	}
}

func TestFakeModel_ReturnsScriptedError(t *testing.T) {
	boom := errors.New("boom")
	m := NewFakeModel(Step{Err: boom})
	if _, err := m.Call(context.Background(), Request{}, nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestFakeModel_HonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewFakeModel(Step{Resp: Response{Stop: StopToolUse}})
	if _, err := m.Call(ctx, Request{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if m.Remaining() != 1 {
		t.Fatalf("a cancelled call must not consume a step")
	}
}

func TestDemoModel_OutputsAreValid(t *testing.T) {
	m := NewDemoModel()
	seg, err := m.Call(context.Background(), Request{Kind: KindSegment}, nil)
	if err != nil || seg.Stop != StopToolUse {
		t.Fatalf("segment = %+v, %v", seg, err)
	}
	n, err := segment.Parse([]byte(seg.ToolInput))
	if err != nil || segment.Validate(n) != nil {
		t.Fatalf("demo segment invalid: %v / %v", err, segment.Validate(n))
	}
	if err := segment.CheckCatalog(n, segment.Catalog{Cities: []string{"Istanbul"}}); err != nil {
		t.Fatalf("demo segment must use the seed spelling Istanbul: %v", err)
	}

	var streamed string
	ct, err := m.Call(context.Background(), Request{Kind: KindContent}, func(d string) { streamed += d })
	if err != nil || ct.Stop != StopToolUse || streamed != ct.ToolInput {
		t.Fatalf("content = %+v, %v (streamed %q)", ct, err, streamed)
	}
	var c struct{ SMS, Subject, Body string }
	var raw map[string]string
	if err := json.Unmarshal([]byte(ct.ToolInput), &raw); err != nil {
		t.Fatal(err)
	}
	c.SMS, c.Subject, c.Body = raw["sms_body"], raw["email_subject"], raw["email_body"]
	if _, err := content.Validate(content.Content{SMSBody: c.SMS, EmailSubject: c.Subject, EmailBody: c.Body}, content.WorstCase{MaxFirstNameRunes: 40}); err != nil {
		t.Fatalf("demo content invalid: %v", err)
	}
}

func TestMemoryRecorder_ConcurrentRecords(t *testing.T) {
	r := &MemoryRecorder{}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Record(context.Background(), CallRecord{Kind: KindSegment})
		}()
	}
	wg.Wait()
	if len(r.Records()) != 50 {
		t.Fatalf("records = %d", len(r.Records()))
	}
}

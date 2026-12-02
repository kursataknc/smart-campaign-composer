package llm

import (
	"context"
	"errors"
	"sync"
)

// ErrScriptExhausted is returned by FakeModel when a call arrives after the
// script ran out, so a test that makes an unplanned extra model call fails.
var ErrScriptExhausted = errors.New("fake model: script exhausted")

// Step is one scripted model answer: an error, or a Response preceded by
// streamed Deltas.
type Step struct {
	Resp   Response
	Deltas []string
	Err    error
}

// FakeModel replays a script and records every request it receives.
type FakeModel struct {
	mu    sync.Mutex
	steps []Step
	reqs  []Request
}

// NewFakeModel returns a model that answers with steps in order.
func NewFakeModel(steps ...Step) *FakeModel { return &FakeModel{steps: steps} }

// Call implements Model.
func (m *FakeModel) Call(ctx context.Context, req Request, onDelta func(string)) (Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, req)
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if len(m.steps) == 0 {
		return Response{}, ErrScriptExhausted
	}
	st := m.steps[0]
	m.steps = m.steps[1:]
	if st.Err != nil {
		return Response{}, st.Err
	}
	if onDelta != nil {
		for _, d := range st.Deltas {
			onDelta(d)
		}
	}
	return st.Resp, nil
}

// Requests returns the requests received so far.
func (m *FakeModel) Requests() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Request(nil), m.reqs...)
}

// Remaining is the number of scripted steps not yet used.
func (m *FakeModel) Remaining() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.steps)
}

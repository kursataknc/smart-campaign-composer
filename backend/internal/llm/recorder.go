package llm

import (
	"context"
	"sync"
)

// MemoryRecorder keeps records in memory; it is the test and demo recorder.
type MemoryRecorder struct {
	mu   sync.Mutex
	recs []CallRecord
}

// Record implements Recorder.
func (r *MemoryRecorder) Record(_ context.Context, rec CallRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recs = append(r.recs, rec)
	return nil
}

// Records returns a copy of what was recorded.
func (r *MemoryRecorder) Records() []CallRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]CallRecord(nil), r.recs...)
}

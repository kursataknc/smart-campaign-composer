package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"smartcampaign/internal/llm"
)

// eventWriteDeadline bounds one event write so a stalled client cannot pin the
// handler; the server itself has no WriteTimeout because a stream is long.
const eventWriteDeadline = 10 * time.Second

// streamContent generates content for a draft over SSE: preview events
// (cumulative, display only), an optional retry (clear the draft), then exactly
// one final (already stored) or one error. Errors before the first byte are
// ordinary JSON responses.
func (s *Server) streamContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	fl, ok := w.(http.Flusher)
	if !ok {
		s.fail(w, r, fmt.Errorf("api: response writer cannot flush"), "")
		return
	}
	seq, err := s.svc.StreamContent(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "") // never echo a path value back
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	send := func(name string, data any) bool {
		b, err := json.Marshal(data)
		if err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteDeadline))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	for ev := range seq {
		var ok bool
		switch ev.Kind {
		case llm.EventPreview:
			ok = send("preview", map[string]string{"sms_body": ev.Partial.SMSBody, "email_subject": ev.Partial.EmailSubject, "email_body": ev.Partial.EmailBody})
		case llm.EventRetry:
			ok = send("retry", map[string]string{})
		case llm.EventFinal:
			ok = send("final", map[string]any{"content": toContentDTO(*ev.Content), "repaired": ev.Repaired})
		case llm.EventError:
			status, code := problem(ev.Err)
			if status == 0 {
				return
			}
			s.logProblem(r, ev.Err, status, code, id)
			ok = send("error", map[string]string{"code": code, "message": messages[code]})
		}
		if !ok {
			return // the client left: returning ends the sequence and the model call
		}
	}
}

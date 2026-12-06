package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"smartcampaign/internal/campaign"
)

type countsDTO struct {
	Queued  int `json:"queued"`
	Sending int `json:"sending"`
	Sent    int `json:"sent"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

type progressDTO struct {
	Status   string    `json:"status"`
	Total    int       `json:"total"`
	SMS      countsDTO `json:"sms"`
	Email    countsDTO `json:"email"`
	Warnings []string  `json:"warnings"`
}

func toProgressDTO(p campaign.Progress) progressDTO {
	c := func(s campaign.StatusCounts) countsDTO {
		return countsDTO{s.Queued, s.Sending, s.Sent, s.Failed, s.Skipped}
	}
	return progressDTO{string(p.Status), p.Total, c(p.SMS), c(p.Email), nonNil(p.Warnings)}
}

// terminal: no further snapshot will change, so the stream ends after it. A
// completed campaign can be reopened by a resend; the client then reconnects.
// A cancelled campaign is final only once its queued rows are skipped: cancel is
// two steps (ADR-0012 D6), and a snapshot between them still counts them queued.
func terminal(p campaign.Progress) bool {
	switch p.Status {
	case campaign.StatusCompleted:
		return true
	case campaign.StatusCancelled:
		return p.SMS.Queued+p.SMS.Sending+p.Email.Queued+p.Email.Sending == 0
	}
	return false
}

// events streams the live delivery status of one campaign (SSE). It reads a
// database snapshot on a ticker and sends a `status` event only when it
// changed, a comment as keep-alive while idle, and closes after the event that
// shows the campaign completed. The handler returns when the client leaves
// (request context), when a write fails, or when the process is shutting down,
// so no goroutine outlives its stream.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	fl, ok := w.(http.Flusher)
	if !ok {
		s.fail(w, r, fmt.Errorf("api: response writer cannot flush"), "")
		return
	}
	p, err := s.svc.Progress(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	write := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteDeadline))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	last := toProgressDTO(p)
	send := func(d progressDTO) bool {
		b, err := json.Marshal(d)
		if err != nil {
			return false
		}
		return write("event: status\ndata: %s\n\n", b)
	}
	if !send(last) || terminal(p) {
		return
	}
	poll := time.NewTicker(s.poll)
	defer poll.Stop()
	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdown: // a nil channel never fires
			return
		case <-beat.C:
			if !write(": keepalive\n\n") {
				return
			}
		case <-poll.C:
			p, err := s.svc.Progress(r.Context(), id)
			if err != nil {
				if r.Context().Err() == nil {
					s.log.Error("events: progress failed", "campaign", id)
				}
				return
			}
			cur := toProgressDTO(p)
			if reflect.DeepEqual(cur, last) {
				continue
			}
			last = cur
			if !send(cur) || terminal(p) {
				return
			}
		}
	}
}

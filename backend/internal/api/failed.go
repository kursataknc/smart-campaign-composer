package api

import (
	"net/http"
	"strconv"

	"smartcampaign/internal/campaign"
)

type failedMessageDTO struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Channel    string `json:"channel"`
	Tries      int    `json:"tries"`
	Outcome    string `json:"outcome"`
	HTTPStatus *int   `json:"http_status"`
	Ambiguous  bool   `json:"ambiguous"`
}

func (s *Server) failedMessages(w http.ResponseWriter, r *http.Request) {
	limit, cursor, err := pageQuery(r, "after")
	var after int64
	if err == nil && cursor != "" {
		if after, err = strconv.ParseInt(cursor, 10, 64); err != nil || after < 1 {
			err = campaign.ErrBadPage
		}
	}
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	p, err := s.svc.Failed(r.Context(), r.PathValue("id"), campaign.FailedOptions{Limit: limit, After: after})
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	out := struct {
		Total          int                `json:"total"`
		Ambiguous      int                `json:"ambiguous"`
		RetryRound     int                `json:"retry_round"`
		MaxRetryRounds int                `json:"max_retry_rounds"`
		Messages       []failedMessageDTO `json:"messages"`
		NextAfter      *int64             `json:"next_after"`
	}{Total: p.Total, Ambiguous: p.Ambiguous, RetryRound: p.RetryRound, MaxRetryRounds: p.MaxRetryRounds, Messages: make([]failedMessageDTO, 0, len(p.Messages))}
	for _, m := range p.Messages {
		d := failedMessageDTO{ID: m.ID, UserID: m.UserID, Channel: m.Channel, Tries: m.Tries, Outcome: m.Outcome, Ambiguous: m.Ambiguous}
		if m.HTTPStatus != 0 {
			status := m.HTTPStatus
			d.HTTPStatus = &status
		}
		out.Messages = append(out.Messages, d)
	}
	if p.Next != 0 {
		out.NextAfter = &p.Next
	}
	writeJSON(w, http.StatusOK, out)
}

package api

import (
	"encoding/json"
	"net/http"
	"time"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/content"
)

type audienceDTO struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
	Total int `json:"total"`
}

func audience(c campaign.Counts) audienceDTO { return audienceDTO{c.SMS, c.Email, c.Total} }

type segmentDTO struct {
	RuleJSON any         `json:"rule"`
	Audience audienceDTO `json:"audience"`
	Warnings []string    `json:"warnings"`
}

type contentDTO struct {
	Revision     int    `json:"revision"`
	Source       string `json:"source"`
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
	// MaxFirstNameRunes is the longest first name this revision was validated
	// with: a number only, so the browser can count {{first_name}} as approval
	// does. 0 means nobody was reachable.
	MaxFirstNameRunes int `json:"max_first_name_runes"`
}

type approvalDTO struct {
	ApprovedAt       time.Time   `json:"approved_at"`
	Audience         audienceDTO `json:"audience"`
	Queued           audienceDTO `json:"queued"`
	SkippedOverLimit int         `json:"skipped_over_limit"`
	Warnings         []string    `json:"warnings"`
}

type campaignDTO struct {
	ID        string       `json:"id"`
	Brief     string       `json:"brief"`
	Status    string       `json:"status"`
	Model     string       `json:"model"`
	CreatedAt time.Time    `json:"created_at"`
	Segment   *segmentDTO  `json:"segment"`
	Content   *contentDTO  `json:"content"`
	Approval  *approvalDTO `json:"approval"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func toContentDTO(v campaign.ContentView) contentDTO {
	return contentDTO{
		Revision: v.Revision, Source: v.Source,
		SMSBody: v.SMSBody, EmailSubject: v.EmailSubject, EmailBody: v.EmailBody,
		MaxFirstNameRunes: v.MaxFirstNameRunes,
	}
}

func toDTO(c campaign.Campaign) campaignDTO {
	d := campaignDTO{ID: c.ID, Brief: c.Brief, Status: string(c.Status), Model: c.Model, CreatedAt: c.CreatedAt}
	if c.Segment != nil {
		d.Segment = &segmentDTO{RuleJSON: rawJSON(c.Segment.Rule), Audience: audience(c.Segment.Shown), Warnings: nonNil(c.Segment.Warnings)}
	}
	if c.Content != nil {
		v := toContentDTO(*c.Content)
		d.Content = &v
	}
	if c.Approval != nil {
		d.Approval = &approvalDTO{c.Approval.ApprovedAt, audience(c.Approval.Approved), audience(c.Approval.Queued), c.Approval.SkippedOverLimit, nonNil(c.Approval.Warnings)}
	}
	return d
}

func (s *Server) createCampaign(w http.ResponseWriter, r *http.Request) {
	extendDeadline(w)
	var in struct {
		Brief string `json:"brief"`
	}
	if status, code := decodeJSON(w, r, &in, false); code != "" {
		writeCode(w, status, code, "")
		return
	}
	c, err := s.svc.Create(r.Context(), in.Brief)
	if err != nil {
		s.fail(w, r, err, c.ID)
		return
	}
	writeJSON(w, http.StatusCreated, toDTO(c))
}

func (s *Server) getCampaign(w http.ResponseWriter, r *http.Request) {
	c, err := s.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusOK, toDTO(c))
}

func (s *Server) editContent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SMSBody      string `json:"sms_body"`
		EmailSubject string `json:"email_subject"`
		EmailBody    string `json:"email_body"`
	}
	if status, code := decodeJSON(w, r, &in, false); code != "" {
		writeCode(w, status, code, "")
		return
	}
	v, err := s.svc.EditContent(r.Context(), r.PathValue("id"), content.Content{SMSBody: in.SMSBody, EmailSubject: in.EmailSubject, EmailBody: in.EmailBody})
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusOK, toContentDTO(v))
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision           int  `json:"revision"`
		AllowEmptyAudience bool `json:"allow_empty_audience"`
	}
	if status, code := decodeJSON(w, r, &in, true); code != "" {
		writeCode(w, status, code, "")
		return
	}
	c, err := s.svc.Approve(r.Context(), r.PathValue("id"), campaign.ApproveOptions{Revision: in.Revision, AllowEmptyAudience: in.AllowEmptyAudience})
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusOK, toDTO(c))
}

// retryFailed takes the round the sender saw and whether the sender confirmed
// that failed messages which may have been delivered are sent again. Both are
// enforced here and in the service, never only in the UI: an old tab or a
// direct call must not skip them. The body is JSON, so a cross-origin page
// needs a CORS preflight to trigger a resend.
func (s *Server) retryFailed(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Round            *int `json:"round"`
		ConfirmAmbiguous bool `json:"confirm_ambiguous"`
	}
	if status, code := decodeJSON(w, r, &in, false); code != "" {
		writeCode(w, status, code, "")
		return
	}
	if in.Round == nil || *in.Round < 0 {
		writeCode(w, http.StatusBadRequest, "invalid_request", "")
		return
	}
	n, c, err := s.svc.RetryFailed(r.Context(), r.PathValue("id"), campaign.RetryOptions{Round: *in.Round, ConfirmAmbiguous: in.ConfirmAmbiguous})
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requeued": n, "campaign": toDTO(c)})
}

func rawJSON(b []byte) any { return json.RawMessage(b) }

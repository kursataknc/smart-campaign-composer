package api

import (
	"net/http"
	"net/url"
	"strconv"

	"smartcampaign/internal/campaign"
)

// repeats reports how many people in the draft's audience would get text that
// another campaign already sent or queued for them (exact text), and how many
// have any message from another campaign (contacted). Counts only, for one
// content revision; it never blocks an approval.
func (s *Server) repeats(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, campaign.ErrBadPage, "")
		return
	}
	rev, err := strconv.Atoi(q.Get("revision"))
	if err != nil || rev < 1 || len(q) != 1 {
		s.fail(w, r, campaign.ErrBadPage, "")
		return
	}
	n, err := s.svc.Repeats(r.Context(), r.PathValue("id"), rev)
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Revision int `json:"revision"`
		SMS      int `json:"sms"`
		Email    int `json:"email"`
		Total    int `json:"total"`

		ContactedSMS   int `json:"contacted_sms"`
		ContactedEmail int `json:"contacted_email"`
		ContactedTotal int `json:"contacted_total"`
	}{n.Revision, n.SMS, n.Email, n.Total, n.ContactedSMS, n.ContactedEmail, n.ContactedTotal})
}

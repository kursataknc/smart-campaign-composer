package api

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"smartcampaign/internal/campaign"
)

// pageQuery reads ?limit= and the cursor parameter strictly: no other keys, one
// non-empty value each. limit defaults to campaign.DefaultPageSize.
func pageQuery(r *http.Request, cursor string) (limit int, value string, err error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, "", campaign.ErrBadPage
	}
	limit = campaign.DefaultPageSize
	for key, vals := range q {
		if len(vals) != 1 || vals[0] == "" {
			return 0, "", campaign.ErrBadPage
		}
		switch key {
		case "limit":
			if limit, err = strconv.Atoi(vals[0]); err != nil {
				return 0, "", campaign.ErrBadPage
			}
		case cursor:
			value = vals[0]
		default:
			return 0, "", campaign.ErrBadPage
		}
	}
	return limit, value, nil
}

type totalsDTO struct {
	Total   int `json:"total"`
	Sent    int `json:"sent"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

type listItemDTO struct {
	ID         string     `json:"id"`
	Brief      string     `json:"brief"`
	Status     string     `json:"status"`
	Model      string     `json:"model"`
	CreatedAt  time.Time  `json:"created_at"`
	ApprovedAt *time.Time `json:"approved_at"`
	SendAt     *time.Time `json:"send_at"`
	Messages   totalsDTO  `json:"messages"`
}

func (s *Server) listCampaigns(w http.ResponseWriter, r *http.Request) {
	limit, before, err := pageQuery(r, "before")
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	items, next, err := s.svc.List(r.Context(), campaign.ListOptions{Limit: limit, Before: before})
	if err != nil {
		s.fail(w, r, err, "")
		return
	}
	out := struct {
		Campaigns  []listItemDTO `json:"campaigns"`
		NextBefore *string       `json:"next_before"`
	}{Campaigns: make([]listItemDTO, 0, len(items))}
	for _, i := range items {
		out.Campaigns = append(out.Campaigns, listItemDTO{i.ID, i.Brief, string(i.Status), i.Model, i.CreatedAt.UTC(), utc(i.ApprovedAt), utc(i.SendAt),
			totalsDTO(i.Messages)})
	}
	if next != "" {
		out.NextBefore = &next
	}
	writeJSON(w, http.StatusOK, out)
}

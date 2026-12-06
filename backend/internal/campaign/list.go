package campaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrBadPage is a page request outside the limits or with a malformed cursor.
var ErrBadPage = errors.New("invalid page request")

// Page size bounds of the paged reads.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

// ListOptions page the campaign list. Before is the id of the last campaign of
// the previous page ("" for the first page).
type ListOptions struct {
	Limit  int
	Before string
}

// MessageTotals counts a campaign's messages over both channels.
type MessageTotals struct {
	Total, Sent, Failed, Skipped int
}

// ListItem is one row of the campaign list. It carries nothing about
// recipients; the brief is whole, never cut.
type ListItem struct {
	ID, Brief  string
	Status     Status
	Model      string
	CreatedAt  time.Time
	ApprovedAt *time.Time
	SendAt     *time.Time
	Messages   MessageTotals
}

// The page is cut first, so only its campaigns' messages are counted. Keyset on
// (created_at, id): campaigns created between two pages move nothing.
const listSQL = `
WITH page AS (
	SELECT id, brief, status, llm_model, created_at, approved_at, send_at FROM campaigns
	WHERE $1::uuid IS NULL OR (created_at, id) < (SELECT created_at, id FROM campaigns WHERE id = $1::uuid)
	ORDER BY created_at DESC, id DESC
	LIMIT $2
)
SELECT p.id::text, p.brief, p.status::text, coalesce(p.llm_model, ''), p.created_at, p.approved_at, p.send_at,
	count(m.id), count(m.id) FILTER (WHERE m.status = 'sent'),
	count(m.id) FILTER (WHERE m.status = 'failed'), count(m.id) FILTER (WHERE m.status = 'skipped')
FROM page p LEFT JOIN messages m ON m.campaign_id = p.id
GROUP BY p.id, p.brief, p.status, p.llm_model, p.created_at, p.approved_at, p.send_at
ORDER BY p.created_at DESC, p.id DESC`

// List returns campaigns newest first, and the cursor of the next page ("" on
// the last one). An unknown cursor gives an empty page.
func (s *Service) List(ctx context.Context, o ListOptions) ([]ListItem, string, error) {
	if o.Limit < 1 || o.Limit > MaxPageSize || (o.Before != "" && !validID(o.Before)) {
		return nil, "", ErrBadPage
	}
	var before *string
	if o.Before != "" {
		before = &o.Before
	}
	rows, err := s.d.Pool.Query(ctx, listSQL, before, o.Limit+1) // one extra row says whether more follow
	if err != nil {
		return nil, "", fmt.Errorf("campaign: list: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ListItem, error) {
		var i ListItem
		var status string
		err := r.Scan(&i.ID, &i.Brief, &status, &i.Model, &i.CreatedAt, &i.ApprovedAt, &i.SendAt,
			&i.Messages.Total, &i.Messages.Sent, &i.Messages.Failed, &i.Messages.Skipped)
		i.Status = Status(status)
		return i, err
	})
	if err != nil {
		return nil, "", fmt.Errorf("campaign: list: %w", err)
	}
	if len(items) <= o.Limit {
		if items == nil {
			items = []ListItem{}
		}
		return items, "", nil
	}
	items = items[:o.Limit]
	return items, items[o.Limit-1].ID, nil
}

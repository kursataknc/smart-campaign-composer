package campaign

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// FailedOptions page the failed messages of a campaign. After is the id of the
// last message of the previous page (0 for the first page).
type FailedOptions struct {
	Limit int
	After int64
}

// FailedMessage describes one failed message with fixed codes and numbers
// only. It deliberately has no address, name, text or last_error: last_error
// can quote the provider's answer, which may repeat the recipient's address.
type FailedMessage struct {
	ID, UserID int64
	Channel    string
	Tries      int    // attempts in the current retry round
	Outcome    string // latest message_attempts.outcome
	HTTPStatus int    // 0 when there was none
	// Ambiguous: some attempt of this message may have delivered it.
	Ambiguous bool
}

// FailedPage is one page; Total and Ambiguous cover all failed messages.
type FailedPage struct {
	Total, Ambiguous int
	Messages         []FailedMessage
	Next             int64 // 0 on the last page
}

// ambiguousSQL is true when any attempt of message m has an outcome that does
// not rule out delivery (ADR-0007 D6), not only the latest one.
const ambiguousSQL = `EXISTS (SELECT 1 FROM message_attempts a WHERE a.message_id = m.id
	AND a.outcome IN ('ambiguous', 'timeout_ambiguous', 'transport_ambiguous', 'lease_expired'))`

// Failed returns the failed messages of a campaign, oldest id first.
func (s *Service) Failed(ctx context.Context, id string, o FailedOptions) (FailedPage, error) {
	if o.Limit < 1 || o.Limit > MaxPageSize || o.After < 0 {
		return FailedPage{}, ErrBadPage
	}
	if !validID(id) {
		return FailedPage{}, ErrNotFound
	}
	var p FailedPage
	err := s.d.Pool.QueryRow(ctx, `SELECT count(m.id), count(m.id) FILTER (WHERE `+ambiguousSQL+`)
		FROM campaigns c LEFT JOIN messages m ON m.campaign_id = c.id AND m.status = 'failed'
		WHERE c.id = $1::uuid GROUP BY c.id`, id).Scan(&p.Total, &p.Ambiguous)
	if errors.Is(err, pgx.ErrNoRows) {
		return FailedPage{}, ErrNotFound
	}
	if err != nil {
		return FailedPage{}, fmt.Errorf("campaign: count failed: %w", err)
	}
	rows, err := s.d.Pool.Query(ctx, `SELECT m.id, m.user_id, m.channel::text, m.attempts - m.attempt_base,
			coalesce(last.outcome, ''), coalesce(last.http_status, 0), `+ambiguousSQL+`
		FROM messages m
		LEFT JOIN LATERAL (SELECT outcome, http_status FROM message_attempts WHERE message_id = m.id ORDER BY id DESC LIMIT 1) last ON true
		WHERE m.campaign_id = $1::uuid AND m.status = 'failed' AND m.id > $2
		ORDER BY m.id LIMIT $3`, id, o.After, o.Limit+1)
	if err != nil {
		return FailedPage{}, fmt.Errorf("campaign: failed messages: %w", err)
	}
	p.Messages, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (FailedMessage, error) {
		var m FailedMessage
		return m, r.Scan(&m.ID, &m.UserID, &m.Channel, &m.Tries, &m.Outcome, &m.HTTPStatus, &m.Ambiguous)
	})
	if err != nil {
		return FailedPage{}, fmt.Errorf("campaign: failed messages: %w", err)
	}
	if p.Messages == nil {
		p.Messages = []FailedMessage{}
	}
	if len(p.Messages) > o.Limit {
		p.Messages = p.Messages[:o.Limit]
		p.Next = p.Messages[o.Limit-1].ID
	}
	return p, nil
}

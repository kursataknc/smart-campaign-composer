package campaign

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/queue"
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
	// RetryRound is the campaign's resend round as read now; a resend must name
	// it. MaxRetryRounds is the cap (ADR-0011 update).
	RetryRound, MaxRetryRounds int
	Messages                   []FailedMessage
	Next                       int64 // 0 on the last page
}

// historySQL summarises the attempts of message m in one lateral probe per
// row: the latest outcome and status, and whether ANY attempt has an outcome
// that does not rule out delivery (ADR-0007 D6), not only the latest one.
const historySQL = `LEFT JOIN LATERAL (
	SELECT (array_agg(a.outcome ORDER BY a.id DESC))[1] AS outcome,
	       (array_agg(a.http_status ORDER BY a.id DESC))[1] AS http_status,
	       coalesce(bool_or(a.outcome IN (` + queue.AmbiguousOutcomesSQL + `)), false) AS ambiguous
	FROM message_attempts a WHERE a.message_id = m.id) h ON true`

const failedTotalsSQL = `SELECT count(m.id), count(m.id) FILTER (WHERE h.ambiguous), c.retry_rounds
	FROM campaigns c LEFT JOIN messages m ON m.campaign_id = c.id AND m.status = 'failed'
	` + historySQL + `
	WHERE c.id = $1::uuid GROUP BY c.id`

const failedPageSQL = `SELECT m.id, m.user_id, m.channel::text, m.attempts - m.attempt_base,
		coalesce(h.outcome, ''), coalesce(h.http_status, 0), h.ambiguous
	FROM messages m ` + historySQL + `
	WHERE m.campaign_id = $1::uuid AND m.status = 'failed' AND m.id > $2
	ORDER BY m.id LIMIT $3`

// Failed returns the failed messages of a campaign, oldest id first.
func (s *Service) Failed(ctx context.Context, id string, o FailedOptions) (FailedPage, error) {
	if o.Limit < 1 || o.Limit > MaxPageSize || o.After < 0 {
		return FailedPage{}, ErrBadPage
	}
	if !validID(id) {
		return FailedPage{}, ErrNotFound
	}
	var p FailedPage
	err := s.d.Pool.QueryRow(ctx, failedTotalsSQL, id).Scan(&p.Total, &p.Ambiguous, &p.RetryRound)
	if errors.Is(err, pgx.ErrNoRows) {
		return FailedPage{}, ErrNotFound
	}
	if err != nil {
		return FailedPage{}, fmt.Errorf("campaign: count failed: %w", err)
	}
	p.MaxRetryRounds = MaxRetryRounds
	rows, err := s.d.Pool.Query(ctx, failedPageSQL, id, o.After, o.Limit+1)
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

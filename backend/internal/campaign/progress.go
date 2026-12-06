package campaign

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/queue"
)

// WarningAllSkipped is reported when a campaign reached recipients on paper but
// no message was or will be delivered because every one was skipped (consent
// withdrawn after approval, or the rendered copy was over a limit for all of
// them). It is derived, never stored.
const WarningAllSkipped = "all_recipients_skipped"

// StatusCounts counts one channel's messages by delivery status.
type StatusCounts struct {
	Queued, Sending, Sent, Failed, Skipped int
}

func (c StatusCounts) total() int { return c.Queued + c.Sending + c.Sent + c.Failed + c.Skipped }

// Progress is the live delivery snapshot of a campaign.
type Progress struct {
	Status   Status
	Total    int // messages (recipient-channel pairs)
	SMS      StatusCounts
	Email    StatusCounts
	Warnings []string
}

// Progress reads the campaign status and its message counts. It is the one
// query behind the events stream and the approval warnings.
func (s *Service) Progress(ctx context.Context, id string) (Progress, error) {
	if !validID(id) {
		return Progress{}, ErrNotFound
	}
	var (
		p       Progress
		status  string
		skipped int
	)
	err := s.d.Pool.QueryRow(ctx, `SELECT status::text, skipped_over_limit FROM campaigns WHERE id = $1::uuid`, id).Scan(&status, &skipped)
	if errors.Is(err, pgx.ErrNoRows) {
		return Progress{}, ErrNotFound
	}
	if err != nil {
		return Progress{}, fmt.Errorf("campaign: progress: %w", err)
	}
	p.Status = Status(status)
	rows, err := s.d.Pool.Query(ctx, `SELECT channel::text, status::text, count(*) FROM messages WHERE campaign_id = $1::uuid GROUP BY 1, 2`, id)
	if err != nil {
		return Progress{}, fmt.Errorf("campaign: progress: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ch, st string
		var n int
		if err := rows.Scan(&ch, &st, &n); err != nil {
			return Progress{}, fmt.Errorf("campaign: progress: %w", err)
		}
		c := &p.SMS
		if ch == "email" {
			c = &p.Email
		}
		switch st {
		case "queued":
			c.Queued = n
		case "sending":
			c.Sending = n
		case "sent":
			c.Sent = n
		case "failed":
			c.Failed = n
		case "skipped":
			c.Skipped = n
		}
	}
	if err := rows.Err(); err != nil {
		return Progress{}, fmt.Errorf("campaign: progress: %w", err)
	}
	p.Total = p.SMS.total() + p.Email.total()
	// A cancelled campaign's rows are skipped by the cancel, not by their
	// recipients' consent or length: no warning.
	if p.Status != StatusDraft && p.Status != StatusCancelled && allSkipped(p, skipped) {
		// A skipped message may have been delivered by an earlier ambiguous
		// attempt (consent withdrawn before a resend): then "nothing was
		// delivered" is not known to be true.
		var maybe bool
		if err := s.d.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM message_attempts a JOIN messages m ON m.id = a.message_id
			WHERE m.campaign_id = $1::uuid AND a.outcome IN (`+queue.AmbiguousOutcomesSQL+`))`, id).Scan(&maybe); err != nil {
			return Progress{}, fmt.Errorf("campaign: progress: %w", err)
		}
		if !maybe {
			p.Warnings = []string{WarningAllSkipped}
		}
	}
	return p, nil
}

// allSkipped: there are messages and every one was skipped, or there are none
// only because every recipient was over a limit.
func allSkipped(p Progress, skippedOverLimit int) bool {
	if p.Total == 0 {
		return skippedOverLimit > 0
	}
	return p.SMS.Skipped+p.Email.Skipped == p.Total
}

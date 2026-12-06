package campaign

import (
	"context"
	"errors"
	"fmt"

	"smartcampaign/internal/queue"
)

// MaxRetryRounds is how many resend rounds a campaign may have (ADR-0011
// update). A constant, not configuration: it bounds how often a human can
// re-trigger sends, and nobody should raise it per deployment.
const MaxRetryRounds = 3

// RetryOptions is what the sender of a resend saw and agreed to. Round is the
// campaign's retry round as the sender read it; ConfirmAmbiguous says the
// sender knows some failed messages may already have been delivered.
type RetryOptions struct {
	Round            int
	ConfirmAmbiguous bool
}

// RetryFailed requeues the failed messages of a completed campaign and reopens
// it, in one transaction, and returns how many were requeued (ADR-0011).
//
// The campaign row is locked first, so of two concurrent calls the second sees
// "sending" and gets ErrInvalidState. Only "completed" is accepted: the
// completion sweep never matches such a row, so it cannot complete the campaign
// over rows that were just requeued. With nothing failed nothing changes.
//
// Checks, in this order, each refused with its own error: the state, the round
// the sender saw (a stale tab), the round limit, and the confirmation that
// failed messages which may already have been delivered are sent again. The
// confirmation is a question to the human, not a guard against double
// delivery: if the provider has forgotten the key, the resend delivers twice.
// The round counter moves only when messages were requeued, in the same
// transaction.
func (s *Service) RetryFailed(ctx context.Context, id string, o RetryOptions) (int, Campaign, error) {
	tx, err := s.d.Pool.Begin(ctx)
	if err != nil {
		return 0, Campaign{}, fmt.Errorf("campaign: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	h, err := loadHead(ctx, tx, id, true)
	if err != nil {
		return 0, Campaign{}, err
	}
	if h.Status != StatusCompleted {
		return 0, Campaign{}, fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	// The row is locked: the round cannot move between this read and the update.
	var round int
	if err := tx.QueryRow(ctx, `SELECT retry_rounds FROM campaigns WHERE id = $1::uuid`, id).Scan(&round); err != nil {
		return 0, Campaign{}, fmt.Errorf("campaign: read retry round: %w", err)
	}
	if o.Round != round {
		return 0, Campaign{}, fmt.Errorf("%w: sender saw round %d, campaign is in round %d", ErrRetryRoundStale, o.Round, round)
	}
	if round >= MaxRetryRounds {
		return 0, Campaign{}, fmt.Errorf("%w: %d of %d used", ErrRetryLimit, round, MaxRetryRounds)
	}
	var maybeDelivered int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM messages m WHERE m.campaign_id = $1::uuid AND m.status = 'failed'
		AND EXISTS (SELECT 1 FROM message_attempts a WHERE a.message_id = m.id AND a.outcome IN (`+queue.AmbiguousOutcomesSQL+`))`, id).Scan(&maybeDelivered); err != nil {
		return 0, Campaign{}, fmt.Errorf("campaign: count ambiguous: %w", err)
	}
	if maybeDelivered > 0 && !o.ConfirmAmbiguous {
		return 0, Campaign{}, fmt.Errorf("%w: %d failed messages may have been delivered", ErrRetryConfirmation, maybeDelivered)
	}
	n, err := queue.RequeueFailed(ctx, tx, id, s.d.Clock.Now())
	if err != nil {
		return 0, Campaign{}, err
	}
	if n > 0 {
		if err := Transition(h.Status, StatusSending); err != nil {
			return 0, Campaign{}, err
		}
		tag, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'sending', retry_rounds = retry_rounds + 1 WHERE id = $1::uuid AND status = 'completed'`, id)
		if err != nil {
			return 0, Campaign{}, fmt.Errorf("campaign: reopen: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return 0, Campaign{}, errors.New("campaign: retry lost the row")
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, Campaign{}, fmt.Errorf("campaign: commit retry: %w", err)
		}
	} else if err := tx.Rollback(ctx); err != nil {
		return 0, Campaign{}, fmt.Errorf("campaign: rollback: %w", err)
	}
	c, err := s.Get(ctx, id)
	if err != nil {
		return 0, Campaign{}, err
	}
	return n, c, nil
}

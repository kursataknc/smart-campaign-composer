package campaign

import (
	"context"
	"errors"
	"fmt"

	"smartcampaign/internal/queue"
)

// ErrCancelTooLate: sending already started (or finished), so the campaign can
// no longer be cancelled.
var ErrCancelTooLate = errors.New("sending already started, the campaign can no longer be cancelled")

// Cancel stops an approved campaign before its first message is claimed
// (ADR-0012). It is a conditional update of the campaign row (approved ->
// cancelled), the same row the first claim moves approved -> sending: of the two
// only one wins, and the claim statement refuses rows of a cancelled campaign,
// so no message of a cancelled campaign is ever leased.
//
// A second cancel returns the cancelled campaign (like a repeated approval).
// Sending or completed is ErrCancelTooLate; a draft is ErrInvalidState.
//
// The queued rows are skipped in a separate statement after the status commits
// (queue.SkipCancelled explains why not in one transaction). Until it runs the
// rows stay queued but unclaimable; the dispatcher's sweep repeats it, and so
// does a repeated Cancel.
func (s *Service) Cancel(ctx context.Context, id string) (Campaign, error) {
	tx, err := s.d.Pool.Begin(ctx)
	if err != nil {
		return Campaign{}, fmt.Errorf("campaign: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	h, err := loadHead(ctx, tx, id, true)
	if err != nil {
		return Campaign{}, err
	}
	switch h.Status {
	case StatusApproved:
		if err := Transition(h.Status, StatusCancelled); err != nil {
			return Campaign{}, err
		}
		tag, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled', cancelled_at = $2 WHERE id = $1::uuid AND status = 'approved'`, id, s.d.Clock.Now())
		if err != nil {
			return Campaign{}, fmt.Errorf("campaign: cancel: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return Campaign{}, errors.New("campaign: cancel lost the row")
		}
		if err := tx.Commit(ctx); err != nil {
			return Campaign{}, fmt.Errorf("campaign: commit cancel: %w", err)
		}
	case StatusCancelled:
		_ = tx.Rollback(ctx)
	case StatusSending, StatusCompleted:
		return Campaign{}, fmt.Errorf("%w: status is %s", ErrCancelTooLate, h.Status)
	default:
		return Campaign{}, fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	if _, err := queue.New(s.d.Pool, s.d.Clock).SkipCancelled(ctx); err != nil {
		return Campaign{}, err
	}
	return s.Get(ctx, id)
}

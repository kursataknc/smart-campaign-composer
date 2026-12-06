package campaign

import (
	"context"
	"errors"
	"fmt"

	"smartcampaign/internal/queue"
)

// RetryFailed requeues the failed messages of a completed campaign and reopens
// it, in one transaction, and returns how many were requeued (ADR-0011).
//
// The campaign row is locked first, so of two concurrent calls the second sees
// "sending" and gets ErrInvalidState. Only "completed" is accepted: the
// completion sweep never matches such a row, so it cannot complete the campaign
// over rows that were just requeued. With nothing failed nothing changes.
func (s *Service) RetryFailed(ctx context.Context, id string) (int, Campaign, error) {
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
	n, err := queue.RequeueFailed(ctx, tx, id, s.d.Clock.Now())
	if err != nil {
		return 0, Campaign{}, err
	}
	if n > 0 {
		if err := Transition(h.Status, StatusSending); err != nil {
			return 0, Campaign{}, err
		}
		tag, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'sending' WHERE id = $1::uuid AND status = 'completed'`, id)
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

package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// RequeueFailed puts every failed message of a campaign back in the queue, due
// at now, and returns how many. It runs in the caller's transaction so the
// campaign can be reopened atomically with it (ADR-0011).
//
// attempts is not reset: it is the fence of Record, and resetting it would let
// a claim from before the requeue match a new one. attempt_base starts a new
// round instead. The idempotency key stays, so a send the provider already
// accepted is replayed, not repeated. Skipped messages are never requeued.
func RequeueFailed(ctx context.Context, tx pgx.Tx, campaignID string, now time.Time) (int, error) {
	tag, err := tx.Exec(ctx, `UPDATE messages
		SET status = 'queued', next_attempt_at = $2, locked_until = NULL, attempt_base = attempts
		WHERE campaign_id = $1::uuid AND status = 'failed'`, campaignID, now)
	if err != nil {
		return 0, fmt.Errorf("queue: requeue failed: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

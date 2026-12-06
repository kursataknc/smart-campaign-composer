package queue

import (
	"context"
	"fmt"
)

// CancelledReason is the last_error of a message skipped because its campaign
// was cancelled. It never reaches a client (ADR-0011).
const CancelledReason = "campaign cancelled"

// SkipCancelled marks every queued message of a cancelled campaign skipped and
// returns how many. It is idempotent and takes no campaign lock: Cancel commits
// the campaign's status first and calls this afterwards, because one
// transaction holding the campaign row while updating message rows would
// deadlock with a claim (which holds message rows and then wants the campaign
// row). The claim never leases these rows meanwhile, and the dispatcher's sweep
// tick calls this again, so a crash between the two steps heals.
func (q *Queue) SkipCancelled(ctx context.Context) (int, error) {
	tag, err := q.pool.Exec(ctx, `UPDATE messages m SET status = 'skipped', last_error = $1
		FROM campaigns c WHERE c.id = m.campaign_id AND c.status = 'cancelled' AND m.status = 'queued'`, CancelledReason)
	if err != nil {
		return 0, fmt.Errorf("queue: skip cancelled: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

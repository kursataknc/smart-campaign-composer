// Package queue owns every SQL statement that moves a message between states:
// claim under a lease, fenced result writes, the lease reaper and the campaign
// completion sweep. The messages table is the queue (ADR-0001). "Now" always
// comes from the injected clock, never from the database, so lease and backoff
// behaviour is testable with a fake clock (ADR-0007 D1).
package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/provider"
)

// Message and result states. They match the message_status enum labels.
const (
	StatusQueued  = "queued"
	StatusSent    = "sent"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// AmbiguousOutcomesSQL is the list of message_attempts.outcome values that do
// not rule out delivery (ADR-0007 D6), as a SQL list for an IN (...) clause.
// The failed view, the delivery warnings and the metrics all use it, so they
// cannot disagree about what "may have been delivered" means.
const AmbiguousOutcomesSQL = `'ambiguous', 'timeout_ambiguous', 'transport_ambiguous', 'lease_expired'`

// Queue is safe for concurrent use.
type Queue struct {
	pool *pgxpool.Pool
	clk  clock.Clock
}

// New returns a Queue over pool.
func New(pool *pgxpool.Pool, clk clock.Clock) *Queue { return &Queue{pool: pool, clk: clk} }

// Claimed is one leased message, ready to send. Attempts is the attempt number
// this claim represents (already incremented) and doubles as the fence token
// for Record.
type Claimed struct {
	ID         int64
	CampaignID string
	UserID     int64
	Channel    provider.Channel
	To         string // email address, or phone for sms ("" when the user has none)
	Subject    string
	Body       string
	Key        string // stored idempotency key, sent to the provider as is
	Attempts   int
	// AttemptBase is the attempt count when the current retry round started;
	// the retry policy counts Attempts - AttemptBase.
	AttemptBase int
}

// Result is what happened to a claimed message.
type Result struct {
	Status     string    // StatusSent, StatusQueued (retry), StatusFailed or StatusSkipped
	NextAt     time.Time // retry time, for StatusQueued
	ProviderID string
	Outcome    string // message_attempts.outcome
	Error      string
	HTTPStatus int
	Latency    time.Duration
}

const claimSQL = `
WITH picked AS (
	-- Only rows of a campaign that is open for sending (ADR-0012): filtering here,
	-- before the LIMIT, keeps a cancelled campaign's rows from using up the batch.
	SELECT m.id, m.campaign_id FROM messages m JOIN campaigns c ON c.id = m.campaign_id
	WHERE m.status = 'queued' AND m.channel = $1::channel AND m.next_attempt_at <= $2
		AND c.status IN ('approved', 'sending')
	ORDER BY m.next_attempt_at, m.id
	LIMIT $3
	FOR UPDATE OF m SKIP LOCKED
), flip AS (
	-- The campaign's first claim and a cancel are conditional updates of the same
	-- row: whichever runs first wins, and the other finds the status changed.
	-- Same statement as the claim: a cancelled caller cannot leave rows claimed
	-- but unreported, and the campaign cannot lag its first claim.
	UPDATE campaigns SET status = 'sending'
	WHERE id IN (SELECT campaign_id FROM picked) AND status = 'approved'
	RETURNING id
), open AS (
	-- A row is leased only if its campaign is sending (it was, when the statement
	-- began: a sending campaign cannot be cancelled) or this statement just moved
	-- it there. A campaign that was approved a moment ago and is now cancelled is
	-- in neither list, so its rows stay queued; the cancel skips them.
	SELECT id FROM campaigns WHERE id IN (SELECT campaign_id FROM picked) AND status = 'sending'
	UNION
	SELECT id FROM flip
), upd AS (
	UPDATE messages m
	SET status = 'sending', locked_until = $4, attempts = m.attempts + 1
	FROM picked
	WHERE m.id = picked.id AND picked.campaign_id IN (SELECT id FROM open)
	RETURNING m.id, m.campaign_id::text AS campaign_id, m.user_id, m.channel::text AS channel,
		coalesce(m.rendered_subject, '') AS subject, m.rendered_body, m.idempotency_key, m.attempts, m.attempt_base
)
SELECT upd.id, upd.campaign_id, upd.user_id, upd.channel, upd.subject, upd.rendered_body, upd.idempotency_key, upd.attempts, upd.attempt_base,
	CASE upd.channel WHEN 'email' THEN u.email ELSE coalesce(u.phone, '') END
FROM upd JOIN users u ON u.id = upd.user_id
ORDER BY upd.id`

// Claim leases up to n due queued messages of ch for lease. It is one committed
// statement: no transaction stays open while the caller sends, the lease
// (locked_until) covers that. attempts is incremented here, so a message that
// keeps killing its worker is still bounded by the attempt limit. The first
// claim of a campaign moves it approved -> sending in the same statement, and
// rows of a campaign that is not approved or sending (cancelled) are never
// leased. A worker that loses the first-claim race to another worker or to a
// cancel gets nothing this round and succeeds on its next poll.
func (q *Queue) Claim(ctx context.Context, ch provider.Channel, n int, lease time.Duration) ([]Claimed, error) {
	now := q.clk.Now()
	rows, err := q.pool.Query(ctx, claimSQL, string(ch), now, n, now.Add(lease))
	if err != nil {
		return nil, fmt.Errorf("queue: claim: %w", err)
	}
	defer rows.Close()
	var out []Claimed
	for rows.Next() {
		var c Claimed
		var channel string
		if err := rows.Scan(&c.ID, &c.CampaignID, &c.UserID, &channel, &c.Subject, &c.Body, &c.Key, &c.Attempts, &c.AttemptBase, &c.To); err != nil {
			return nil, fmt.Errorf("queue: claim scan: %w", err)
		}
		c.Channel = provider.Channel(channel)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("queue: claim: %w", err)
	}
	rows.Close()
	return out, nil
}

// Record writes the outcome of a claimed message and its attempt row in one
// transaction. The update is fenced by (status = 'sending', attempts = the
// claim's): if the lease was reaped and someone else claimed the message, zero
// rows change, nothing is written and applied is false. The caller counts the
// drop; the new owner's result stands.
func (q *Queue) Record(ctx context.Context, c Claimed, r Result) (applied bool, err error) {
	now := q.clk.Now()
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("queue: record begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var next *time.Time
	if r.Status == StatusQueued {
		next = &r.NextAt
	}
	tag, err := tx.Exec(ctx, `UPDATE messages SET
			status = $3::message_status,
			next_attempt_at = coalesce($4::timestamptz, next_attempt_at),
			locked_until = NULL,
			provider_message_id = coalesce(nullif($5, ''), provider_message_id),
			last_error = nullif($6, ''),
			sent_at = CASE WHEN $3 = 'sent' THEN $7::timestamptz ELSE sent_at END
		WHERE id = $1 AND status = 'sending' AND attempts = $2`,
		c.ID, c.Attempts, r.Status, next, r.ProviderID, r.Error, now)
	if err != nil {
		return false, fmt.Errorf("queue: record: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return false, nil
	}
	var httpStatus *int
	if r.HTTPStatus != 0 {
		httpStatus = &r.HTTPStatus
	}
	if _, err := tx.Exec(ctx, `INSERT INTO message_attempts (message_id, attempt_no, outcome, http_status, latency_ms, error, at)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''), $7)`,
		c.ID, c.Attempts, r.Outcome, httpStatus, int(r.Latency.Milliseconds()), r.Error, now); err != nil {
		return false, fmt.Errorf("queue: record attempt: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("queue: record commit: %w", err)
	}
	return true, nil
}

// Release hands a claimed message back without an attempt: it was never sent.
// The attempt counter is rolled back so the abandoned claim does not use up
// one of the message's tries. Fenced like Record; applied is false if the
// lease was already reaped.
func (q *Queue) Release(ctx context.Context, c Claimed) (applied bool, err error) {
	tag, err := q.pool.Exec(ctx, `UPDATE messages SET status = 'queued', locked_until = NULL, attempts = attempts - 1
		WHERE id = $1 AND status = 'sending' AND attempts = $2`, c.ID, c.Attempts)
	if err != nil {
		return false, fmt.Errorf("queue: release: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

const reapSQL = `
WITH expired AS (
	SELECT id, attempts, attempts - attempt_base AS tries FROM messages
	WHERE status = 'sending' AND locked_until < $1
	FOR UPDATE SKIP LOCKED
), upd AS (
	UPDATE messages m
	SET status = (CASE WHEN e.tries >= $2 THEN 'failed' ELSE 'queued' END)::message_status,
		locked_until = NULL,
		next_attempt_at = $1,
		last_error = 'ambiguous: lease expired after attempt ' || e.attempts || '; the send may have happened'
	FROM expired e
	WHERE m.id = e.id
	RETURNING m.id, m.status::text AS status, m.attempts
), ins AS (
	INSERT INTO message_attempts (message_id, attempt_no, outcome, error, at)
	SELECT id, attempts, 'lease_expired', 'ambiguous: lease expired', $1 FROM upd
)
SELECT count(*) FILTER (WHERE status = 'queued'), count(*) FILTER (WHERE status = 'failed') FROM upd`

// Reap returns messages whose lease expired (a crashed or stalled worker) to
// the queue, or fails them once maxAttempts is reached in the current retry
// round (attempts - attempt_base). The send may have
// happened, so the row says "ambiguous"; the provider's idempotency key makes
// the retry safe.
func (q *Queue) Reap(ctx context.Context, maxAttempts int) (requeued, failed int, err error) {
	if err := q.pool.QueryRow(ctx, reapSQL, q.clk.Now(), maxAttempts).Scan(&requeued, &failed); err != nil {
		return 0, 0, fmt.Errorf("queue: reap: %w", err)
	}
	return requeued, failed, nil
}

// Consent reports whether the user currently grants ch. No row is not granted.
func (q *Queue) Consent(ctx context.Context, userID int64, ch provider.Channel) (bool, error) {
	var ok bool
	err := q.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM channel_consents WHERE user_id = $1 AND channel = $2::channel AND status = 'granted')`,
		userID, string(ch)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("queue: consent: %w", err)
	}
	return ok, nil
}

// Sweep completes every approved or sending campaign that has no queued or
// sending message left, in one idempotent statement (no per-worker "was I the
// last message" check, which races under READ COMMITTED). It also completes a
// campaign approved with nothing to send. Approval writes the status and the
// messages in one transaction, so a campaign cannot be seen approved without
// its messages. A scheduled campaign with nothing to send is completed only at
// its send time, so it stays cancellable until then. It returns the ids it
// completed.
func (q *Queue) Sweep(ctx context.Context) ([]string, error) {
	rows, err := q.pool.Query(ctx, `UPDATE campaigns c SET status = 'completed'
		WHERE c.status IN ('approved', 'sending')
		AND (c.send_at IS NULL OR c.send_at <= $1)
		AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id AND m.status IN ('queued', 'sending'))
		RETURNING c.id::text`, q.clk.Now())
	if err != nil {
		return nil, fmt.Errorf("queue: sweep: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("queue: sweep: %w", err)
	}
	return ids, nil
}

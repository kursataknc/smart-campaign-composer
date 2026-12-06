package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/content"
	"smartcampaign/internal/segment"
)

// ApproveOptions are the marketer's explicit acknowledgements.
type ApproveOptions struct {
	// Revision is the content revision the marketer saw. It must be the current
	// one, so a regenerate or edit made meanwhile is never queued unseen. A retry
	// of an approval that already happened does not need it.
	Revision int
	// AllowEmptyAudience lets a campaign be approved when nobody is reachable.
	AllowEmptyAudience bool
	// SendAt is when the messages become due; nil means now. It is checked
	// against the clock (ValidateSendAt) only by the approval that makes the
	// campaign approved. A retry of that approval is a replay: it returns the
	// stored campaign and its stored send time, whatever it names.
	SendAt *time.Time
}

// IdempotencyKey is the key the dispatcher sends to the provider for one
// message: a hash of (lower-cased campaign id, user, channel), so a retry after an ambiguous
// timeout cannot double-send.
func IdempotencyKey(campaignID string, userID int64, ch segment.Channel) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", strings.ToLower(campaignID), userID, ch)))
	return hex.EncodeToString(sum[:])
}

// Approve turns a draft into queued messages in one transaction. The campaign
// row is locked first, so concurrent approvals serialize and every later one
// finds the campaign approved and returns the stored result.
//
// The stored content is re-validated with the worst-case first-name length it
// was validated with when the human saw it (a content.Validated is required to
// render); the audience is recomputed now, so permission changes and new users
// are honoured. A recipient whose name no longer fits is not queued and is
// counted in SkippedOverLimit.
func (s *Service) Approve(ctx context.Context, id string, o ApproveOptions) (Campaign, error) {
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
	case StatusDraft:
	case StatusApproved, StatusSending, StatusCompleted:
		_ = tx.Rollback(ctx)
		return s.Get(ctx, id) // idempotent: report what the first approval did
	default:
		return Campaign{}, fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	now := s.d.Clock.Now()
	due := now
	var sendAt *time.Time
	if o.SendAt != nil {
		at, err := ValidateSendAt(now, *o.SendAt)
		if err != nil {
			return Campaign{}, err
		}
		due, sendAt = at, &at
	}
	if h.Rule == nil {
		return Campaign{}, ErrNoSegment
	}
	cv, err := loadLatestContent(ctx, tx, id)
	if err != nil {
		return Campaign{}, err
	}
	if cv == nil {
		return Campaign{}, ErrNoContent
	}
	if o.Revision <= 0 {
		return Campaign{}, ErrRevisionRequired
	}
	if o.Revision != cv.Revision {
		return Campaign{}, ErrContentChanged
	}
	validated, err := content.Validate(
		content.Content{SMSBody: cv.SMSBody, EmailSubject: cv.EmailSubject, EmailBody: cv.EmailBody},
		content.WorstCase{MaxFirstNameRunes: cv.MaxFirstNameRunes})
	if err != nil {
		return Campaign{}, err
	}

	smsRs, err := recipients(ctx, tx, *h.Rule, segment.ChannelSMS, s.d.Clock)
	if err != nil {
		return Campaign{}, err
	}
	emailRs, err := recipients(ctx, tx, *h.Rule, segment.ChannelEmail, s.d.Clock)
	if err != nil {
		return Campaign{}, err
	}
	approved := counts(ids(smsRs), ids(emailRs))
	if approved.Total == 0 && !o.AllowEmptyAudience {
		return Campaign{}, ErrEmptyAudience
	}

	skipped := 0
	for _, c := range []struct {
		ch segment.Channel
		rs []recipient
	}{{segment.ChannelSMS, smsRs}, {segment.ChannelEmail, emailRs}} {
		_, sk, err := enqueue(ctx, tx, id, c.ch, validated, c.rs, due)
		if err != nil {
			return Campaign{}, err
		}
		skipped += sk
	}

	if err := Transition(h.Status, StatusApproved); err != nil {
		return Campaign{}, err
	}
	rule, err := segment.Marshal(*h.Rule)
	if err != nil {
		return Campaign{}, fmt.Errorf("campaign: encode approved rule: %w", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'approved', approved_at = $2, segment_rule = $3::jsonb,
		segment_size = $4, approved_sms = $5, approved_email = $6, skipped_over_limit = $7, send_at = $8
		WHERE id = $1::uuid AND status = 'draft'`,
		id, now, string(rule), approved.Total, approved.SMS, approved.Email, skipped, sendAt)
	if err != nil {
		return Campaign{}, fmt.Errorf("campaign: mark approved: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return Campaign{}, errors.New("campaign: approval lost the row")
	}
	if err := tx.Commit(ctx); err != nil {
		return Campaign{}, fmt.Errorf("campaign: commit approval: %w", err)
	}
	return s.Get(ctx, id)
}

func ids(rs []recipient) []int64 {
	out := make([]int64, len(rs))
	for i, r := range rs {
		out[i] = r.ID
	}
	return out
}

// enqueue renders v for every recipient and inserts the rows in one statement.
// ON CONFLICT DO NOTHING on UNIQUE(campaign_id, user_id, channel) makes a
// second run a no-op: every row is due at the given time (now, or the send time): queued counts only the rows actually inserted. A
// recipient whose copy is over a limit after rendering (content.ErrOverLimit)
// is skipped and counted, never cut; Render is all-or-nothing per recipient,
// so such a recipient is skipped on every channel (documented in ADR-0006).
func enqueue(ctx context.Context, tx pgx.Tx, campaignID string, ch segment.Channel, v content.Validated, rs []recipient, due time.Time) (queued, skipped int, err error) {
	var (
		userIDs  []int64
		subjects []*string
		bodies   []string
		keys     []string
	)
	for _, r := range rs {
		out, err := v.Render(map[string]string{"first_name": r.FirstName})
		if errors.Is(err, content.ErrOverLimit) {
			skipped++
			continue
		}
		if err != nil {
			return 0, 0, fmt.Errorf("campaign: render for user %d: %w", r.ID, err)
		}
		var subject *string
		body := out.SMSBody
		if ch == segment.ChannelEmail {
			s := out.EmailSubject
			subject, body = &s, out.EmailBody
		}
		userIDs = append(userIDs, r.ID)
		subjects = append(subjects, subject)
		bodies = append(bodies, body)
		keys = append(keys, IdempotencyKey(campaignID, r.ID, ch))
	}
	if len(userIDs) == 0 {
		return 0, skipped, nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO messages (campaign_id, user_id, channel, rendered_subject, rendered_body, idempotency_key, next_attempt_at)
		SELECT $1::uuid, t.user_id, $2::channel, t.subject, t.body, t.key, $7::timestamptz
		FROM unnest($3::bigint[], $4::text[], $5::text[], $6::text[]) AS t(user_id, subject, body, key)
		ON CONFLICT DO NOTHING`, campaignID, string(ch), userIDs, subjects, bodies, keys, due)
	if err != nil {
		return 0, 0, fmt.Errorf("campaign: enqueue %s: %w", ch, err)
	}
	return int(tag.RowsAffected()), skipped, nil
}

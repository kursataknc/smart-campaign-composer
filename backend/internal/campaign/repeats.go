package campaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"smartcampaign/internal/content"
	"smartcampaign/internal/queue"
	"smartcampaign/internal/segment"
)

// RepeatWindow is how far back a delivered message still counts as a repeat.
// A message that has not been sent yet counts whatever its age.
const RepeatWindow = 24 * time.Hour

// repeatRowCounts is the condition a message of another campaign must meet to
// count (ADR-0013 D3), for a recipient row t. Rows of a cancelled campaign never
// count, even before the second cancel step has skipped them (ADR-0012 D6).
// $1 the draft, $5 the channel, $6 the start of the window.
const repeatRowCounts = `m.channel = $5::channel AND m.user_id = t.user_id AND c.status <> 'cancelled'
	  AND (m.status IN ('queued', 'sending')
	    OR (m.status = 'sent' AND m.sent_at > $6)
	    OR (m.status = 'failed' AND EXISTS (SELECT 1 FROM message_attempts a
	          WHERE a.message_id = m.id AND a.at > $6 AND a.outcome IN (` + queue.AmbiguousOutcomesSQL + `))))`

// repeatsSQL returns, among the given recipients ($2 users, $3 subjects, $4
// bodies, $5 channel, $6 the start of the window), those with a counting
// message of another campaign ($1) of any text, and whether one of them carries
// the same rendered text. The lookup per person is by (user_id, channel):
// migration 0009.
const repeatsSQL = `SELECT t.user_id, EXISTS (
		SELECT 1 FROM messages m JOIN campaigns c ON c.id = m.campaign_id
		WHERE m.campaign_id <> $1::uuid AND ` + repeatRowCounts + `
		  AND m.rendered_body = t.body AND m.rendered_subject IS NOT DISTINCT FROM t.subject) AS same_text
	FROM unnest($2::bigint[], $3::text[], $4::text[]) AS t(user_id, subject, body)
	WHERE EXISTS (
		SELECT 1 FROM messages m JOIN campaigns c ON c.id = m.campaign_id
		WHERE m.campaign_id <> $1::uuid AND ` + repeatRowCounts + `)`

// RepeatNotice says how many people would receive, from this draft, exactly
// the text another campaign has sent them or is about to send them. It is
// information for the marketer: nothing is blocked, and it holds counts only.
type RepeatNotice struct {
	// Revision is the content revision the counts were computed for.
	Revision int
	// SMS and Email count people per channel who have exactly this text from
	// another campaign; Total counts distinct people.
	SMS, Email, Total int
	// The Contacted fields count people who have any message from another
	// campaign, whatever its text, under the same row rules. A model rewrites
	// the copy for every campaign, so this is the tier that still fires then.
	// Always at least the exact counts.
	ContactedSMS, ContactedEmail, ContactedTotal int
}

// Repeats counts the people in the draft's current audience who already have,
// from a different campaign, a message on the same channel: with the same
// rendered text (subject and body for email) for SMS, Email and Total, with any
// text for the Contacted fields. A row counts when it
//   - is queued or sending (a scheduled campaign waits for its time, however
//     long ago it was approved), or
//   - was sent within RepeatWindow, or
//   - failed with an attempt that may have been delivered, within RepeatWindow.
//
// Skipped rows never count, and neither do the rows of a cancelled campaign. The
// comparison is on the rendered text each person would get, rendered the way
// Approve renders it, so a name that makes the copy differ is not a repeat and
// a recipient whose copy would be over a limit (and so is not queued) is left
// out.
//
// revision must be the draft's latest, so the notice never describes text the
// person has since edited away.
func (s *Service) Repeats(ctx context.Context, id string, revision int) (RepeatNotice, error) {
	h, err := loadHead(ctx, s.d.Pool, id, false)
	if err != nil {
		return RepeatNotice{}, err
	}
	if h.Status != StatusDraft {
		return RepeatNotice{}, fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	if h.Rule == nil {
		return RepeatNotice{}, ErrNoSegment
	}
	cv, err := loadLatestContent(ctx, s.d.Pool, id)
	if err != nil {
		return RepeatNotice{}, err
	}
	if cv == nil {
		return RepeatNotice{}, ErrNoContent
	}
	if revision != cv.Revision {
		return RepeatNotice{}, ErrContentChanged
	}
	validated, err := content.Validate(
		content.Content{SMSBody: cv.SMSBody, EmailSubject: cv.EmailSubject, EmailBody: cv.EmailBody},
		content.WorstCase{MaxFirstNameRunes: cv.MaxFirstNameRunes})
	if err != nil {
		return RepeatNotice{}, err
	}
	since := s.d.Clock.Now().Add(-RepeatWindow)

	out := RepeatNotice{Revision: cv.Revision}
	people := map[int64]struct{}{}
	contacted := map[int64]struct{}{}
	for _, ch := range []segment.Channel{segment.ChannelSMS, segment.ChannelEmail} {
		rs, err := recipients(ctx, s.d.Pool, *h.Rule, ch, s.d.Clock)
		if err != nil {
			return RepeatNotice{}, err
		}
		var (
			userIDs  []int64
			subjects []*string
			bodies   []string
		)
		for _, r := range rs {
			rendered, err := validated.Render(map[string]string{"first_name": r.FirstName})
			if errors.Is(err, content.ErrOverLimit) {
				continue
			}
			if err != nil {
				return RepeatNotice{}, fmt.Errorf("campaign: render for user %d: %w", r.ID, err)
			}
			var subject *string
			body := rendered.SMSBody
			if ch == segment.ChannelEmail {
				sub := rendered.EmailSubject
				subject, body = &sub, rendered.EmailBody
			}
			userIDs = append(userIDs, r.ID)
			subjects = append(subjects, subject)
			bodies = append(bodies, body)
		}
		if len(userIDs) == 0 {
			continue
		}
		rows, err := s.d.Pool.Query(ctx, repeatsSQL, id, userIDs, subjects, bodies, string(ch), since)
		if err != nil {
			return RepeatNotice{}, fmt.Errorf("campaign: repeats on %s: %w", ch, err)
		}
		same, anyText := 0, 0
		for rows.Next() {
			var (
				uid    int64
				isSame bool
			)
			if err := rows.Scan(&uid, &isSame); err != nil {
				rows.Close()
				return RepeatNotice{}, fmt.Errorf("campaign: repeats on %s: %w", ch, err)
			}
			anyText++
			contacted[uid] = struct{}{}
			if isSame {
				same++
				people[uid] = struct{}{}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return RepeatNotice{}, fmt.Errorf("campaign: repeats on %s: %w", ch, err)
		}
		if ch == segment.ChannelSMS {
			out.SMS, out.ContactedSMS = same, anyText
		} else {
			out.Email, out.ContactedEmail = same, anyText
		}
	}
	out.ContactedTotal = len(contacted)
	out.Total = len(people)
	return out, nil
}

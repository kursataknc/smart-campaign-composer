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

// repeatsSQL finds, among the given recipients ($2 users, $3 subjects, $4
// bodies, $5 channel, $6 the start of the window), those with a message of
// another campaign ($1) that has the same text and still counts (see Repeats).
// The lookup per person is by (user_id, channel): migration 0009.
const repeatsSQL = `SELECT DISTINCT t.user_id
	FROM unnest($2::bigint[], $3::text[], $4::text[]) AS t(user_id, subject, body)
	WHERE EXISTS (
		SELECT 1 FROM messages m
		WHERE m.campaign_id <> $1::uuid AND m.channel = $5::channel AND m.user_id = t.user_id
		  AND m.rendered_body = t.body AND m.rendered_subject IS NOT DISTINCT FROM t.subject
		  AND (m.status IN ('queued', 'sending')
		    OR (m.status = 'sent' AND m.sent_at > $6)
		    OR (m.status = 'failed' AND EXISTS (SELECT 1 FROM message_attempts a
		          WHERE a.message_id = m.id AND a.at > $6 AND a.outcome IN (` + queue.AmbiguousOutcomesSQL + `))))
	)`

// RepeatNotice says how many people would receive, from this draft, exactly
// the text another campaign has sent them or is about to send them. It is
// information for the marketer: nothing is blocked, and it holds counts only.
type RepeatNotice struct {
	// Revision is the content revision the counts were computed for.
	Revision int
	// SMS and Email count people per channel; Total counts distinct people.
	SMS, Email, Total int
}

// Repeats counts the people in the draft's current audience who already have,
// from a different campaign, a message with the same rendered text on the
// same channel (subject and body for email). A row counts when it
//   - is queued or sending (a scheduled campaign waits for its time, however
//     long ago it was approved), or
//   - was sent within RepeatWindow, or
//   - failed with an attempt that may have been delivered, within RepeatWindow.
//
// Skipped rows never count, which also leaves out cancelled campaigns. The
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
		n := 0
		for rows.Next() {
			var uid int64
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return RepeatNotice{}, fmt.Errorf("campaign: repeats on %s: %w", ch, err)
			}
			n++
			people[uid] = struct{}{}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return RepeatNotice{}, fmt.Errorf("campaign: repeats on %s: %w", ch, err)
		}
		if ch == segment.ChannelSMS {
			out.SMS = n
		} else {
			out.Email = n
		}
	}
	out.Total = len(people)
	return out, nil
}

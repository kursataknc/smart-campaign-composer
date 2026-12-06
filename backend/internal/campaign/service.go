package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
	"smartcampaign/internal/store"
)

// Errors the API maps to fixed responses.
var (
	ErrNotFound      = errors.New("campaign not found")
	ErrInvalidState  = errors.New("campaign is not in a state that allows this")
	ErrNoSegment     = errors.New("campaign has no audience rule yet")
	ErrNoContent     = errors.New("campaign has no content yet")
	ErrEmptyAudience = errors.New("the audience is empty")
	ErrBriefInvalid  = errors.New("the brief contains control characters")
	// ErrRevisionRequired: approval must name the content revision the human saw.
	ErrRevisionRequired = errors.New("approval must name the content revision")
	// ErrContentChanged: a newer revision exists than the one being approved.
	ErrContentChanged = errors.New("the content changed since the revision being approved")
	// ErrRetryRoundStale: the resend named another round than the campaign is
	// in (an old tab, or another resend happened meanwhile).
	ErrRetryRoundStale = errors.New("the resend round is not the campaign's current round")
	// ErrRetryLimit: the campaign has used all its resend rounds.
	ErrRetryLimit = errors.New("the campaign has no resend rounds left")
	// ErrRetryConfirmation: some failed messages may have been delivered and the
	// resend did not confirm that it knows.
	ErrRetryConfirmation = errors.New("resending messages that may have been delivered needs confirmation")
)

// Deps are the service's collaborators. Model names the model for the
// campaigns.llm_model column.
type Deps struct {
	Pool  *pgxpool.Pool
	LLM   llm.Client
	Clock clock.Clock
	Model string
}

// Service owns campaign state. It is safe for concurrent use.
type Service struct{ d Deps }

// NewService returns a Service over d.
func NewService(d Deps) *Service { return &Service{d: d} }

// Campaign is the read model of one campaign.
type Campaign struct {
	ID, Brief string
	Status    Status
	Model     string
	CreatedAt time.Time
	Segment   *SegmentInfo
	Content   *ContentView
	Approval  *ApprovalInfo
	// CancelledAt is set when the campaign was cancelled before sending started.
	CancelledAt *time.Time
}

// SegmentInfo is the stored rule and the audience shown to the marketer.
type SegmentInfo struct {
	Rule     json.RawMessage
	Shown    Counts
	Warnings []string
}

// ContentView is one content revision.
type ContentView struct {
	Revision                         int
	Source                           string
	SMSBody, EmailSubject, EmailBody string
	MaxFirstNameRunes                int
}

// ApprovalInfo is what approval did.
type ApprovalInfo struct {
	ApprovedAt time.Time
	// SendAt is the time the marketer chose, in UTC; nil when the campaign was
	// approved to send at once.
	SendAt           *time.Time
	Approved, Queued Counts
	SkippedOverLimit int
	Warnings         []string
}

// validID accepts only the canonical 36-character UUID text, so nothing else
// reaches a uuid parameter.
func validID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if r != '-' {
				return false
			}
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// checkBriefChars refuses control characters except newline, carriage return
// and tab. Postgres text cannot hold NUL, and the rest has no place in a brief.
func checkBriefChars(brief string) error {
	for _, r := range brief {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r < 0x20 || (r >= 0x7f && r < 0xa0) || r == ' ' || r == ' ' {
			return ErrBriefInvalid
		}
	}
	return nil
}

// Create validates the brief, opens a draft and asks the model for the rule.
// The draft exists before the call because llm_calls.campaign_id references
// it; if the call fails the draft stays (without a rule) so the failed audit
// rows stay linked, and the returned Campaign carries its ID.
func (s *Service) Create(ctx context.Context, brief string) (Campaign, error) {
	if err := llm.ValidateBrief(brief); err != nil {
		return Campaign{}, err
	}
	if err := checkBriefChars(brief); err != nil {
		return Campaign{}, err
	}
	var id string
	err := s.d.Pool.QueryRow(ctx, `INSERT INTO campaigns (brief, llm_model) VALUES ($1, $2) RETURNING id::text`, brief, s.d.Model).Scan(&id)
	if err != nil {
		return Campaign{}, fmt.Errorf("campaign: create draft: %w", err)
	}
	fail := func(err error) (Campaign, error) { return Campaign{ID: id}, err }

	cat, err := store.LoadCatalog(ctx, s.d.Pool)
	if err != nil {
		return fail(err)
	}
	out, err := s.d.LLM.Segment(ctx, id, brief, segment.Catalog(cat))
	if err != nil {
		return fail(err)
	}
	sms, email, err := audienceIDs(ctx, s.d.Pool, out.Rule, s.d.Clock)
	if err != nil {
		return fail(err)
	}
	n := counts(sms, email)
	_, err = s.d.Pool.Exec(ctx, `UPDATE campaigns SET segment_rule=$2::jsonb, segment_size=$3, shown_size=$3, shown_sms=$4, shown_email=$5
		WHERE id=$1::uuid`, id, string(out.RuleJSON), n.Total, n.SMS, n.Email)
	if err != nil {
		return fail(fmt.Errorf("campaign: store rule: %w", err))
	}
	c, err := s.Get(ctx, id)
	if err != nil {
		return fail(err)
	}
	return c, nil
}

// Get loads a campaign. A malformed id is ErrNotFound.
func (s *Service) Get(ctx context.Context, id string) (Campaign, error) {
	if !validID(id) {
		return Campaign{}, ErrNotFound
	}
	var (
		c                              Campaign
		status                         string
		rule                           *string
		shownSize, shownSMS, shownMail *int
		approvedAt, sendAt             *time.Time
		approvedSMS, approvedMail      *int
		size, skipped                  int
	)
	err := s.d.Pool.QueryRow(ctx, `SELECT id::text, brief, status::text, coalesce(llm_model,''), created_at, segment_rule::text,
		shown_size, shown_sms, shown_email, approved_at, approved_sms, approved_email, coalesce(segment_size, 0), skipped_over_limit, send_at, cancelled_at
		FROM campaigns WHERE id = $1::uuid`, id).
		Scan(&c.ID, &c.Brief, &status, &c.Model, &c.CreatedAt, &rule, &shownSize, &shownSMS, &shownMail,
			&approvedAt, &approvedSMS, &approvedMail, &size, &skipped, &sendAt, &c.CancelledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Campaign{}, ErrNotFound
	}
	if err != nil {
		return Campaign{}, fmt.Errorf("campaign: load: %w", err)
	}
	c.Status = Status(status)
	if rule != nil && shownSize != nil && shownSMS != nil && shownMail != nil {
		// jsonb does not keep key order; re-encode canonically from the parsed tree.
		n, err := segment.Parse([]byte(*rule))
		if err != nil {
			return Campaign{}, fmt.Errorf("campaign: stored rule is invalid: %w", err)
		}
		b, err := segment.Marshal(n)
		if err != nil {
			return Campaign{}, fmt.Errorf("campaign: stored rule is invalid: %w", err)
		}
		shown := Counts{SMS: *shownSMS, Email: *shownMail, Total: *shownSize}
		c.Segment = &SegmentInfo{Rule: b, Shown: shown, Warnings: segment.AudienceWarnings(shown.Total)}
	}
	if c.Content, err = loadLatestContent(ctx, s.d.Pool, id); err != nil {
		return Campaign{}, err
	}
	if approvedAt != nil && approvedSMS != nil && approvedMail != nil {
		if sendAt != nil {
			u := sendAt.UTC()
			sendAt = &u
		}
		a := &ApprovalInfo{ApprovedAt: *approvedAt, SendAt: sendAt, Approved: Counts{SMS: *approvedSMS, Email: *approvedMail, Total: size}, SkippedOverLimit: skipped}
		rows, err := s.d.Pool.Query(ctx, `SELECT channel::text, count(*) FROM messages WHERE campaign_id = $1::uuid GROUP BY channel`, id)
		if err != nil {
			return Campaign{}, fmt.Errorf("campaign: count messages: %w", err)
		}
		for rows.Next() {
			var ch string
			var n int
			if err := rows.Scan(&ch, &n); err != nil {
				rows.Close()
				return Campaign{}, fmt.Errorf("campaign: count messages: %w", err)
			}
			if ch == "sms" {
				a.Queued.SMS = n
			} else {
				a.Queued.Email = n
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return Campaign{}, fmt.Errorf("campaign: count messages: %w", err)
		}
		a.Queued.Total, err = s.queuedPeople(ctx, id)
		if err != nil {
			return Campaign{}, err
		}
		if c.Segment != nil && a.Approved != c.Segment.Shown {
			a.Warnings = []string{WarningAudienceChanged}
		}
		p, err := s.Progress(ctx, id)
		if err != nil {
			return Campaign{}, err
		}
		a.Warnings = append(a.Warnings, p.Warnings...)
		c.Approval = a
	}
	return c, nil
}

// WarningAudienceChanged is reported when the approved audience sizes differ
// from the sizes shown before approval. It compares sizes, not membership.
const WarningAudienceChanged = "audience_changed"

func (s *Service) queuedPeople(ctx context.Context, id string) (int, error) {
	var n int
	if err := s.d.Pool.QueryRow(ctx, `SELECT count(DISTINCT user_id) FROM messages WHERE campaign_id = $1::uuid`, id).Scan(&n); err != nil {
		return 0, fmt.Errorf("campaign: count queued people: %w", err)
	}
	return n, nil
}

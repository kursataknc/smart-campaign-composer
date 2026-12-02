package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

// ContentEvent is one step of StreamContent. Kinds are llm.EventPreview,
// llm.EventRetry, then exactly one llm.EventFinal (Content is set, the
// revision is already stored) or llm.EventError.
type ContentEvent struct {
	Kind     llm.EventKind
	Partial  llm.PartialContent
	Content  *ContentView
	Repaired bool
	Err      error
}

// head is the part of a campaign row the content and approval paths need.
type head struct {
	Status   Status
	Brief    string
	Rule     *segment.Node
	RuleJSON []byte
	Size     int
}

// loadHead reads the campaign row; with lock it takes FOR UPDATE so the
// status cannot change until the transaction ends.
func loadHead(ctx context.Context, q querier, id string, lock bool) (head, error) {
	if !validID(id) {
		return head{}, ErrNotFound
	}
	sql := `SELECT status::text, brief, segment_rule::text, coalesce(segment_size, 0) FROM campaigns WHERE id = $1::uuid`
	if lock {
		sql += ` FOR UPDATE`
	}
	var (
		h      head
		status string
		rule   *string
	)
	err := q.QueryRow(ctx, sql, id).Scan(&status, &h.Brief, &rule, &h.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return head{}, ErrNotFound
	}
	if err != nil {
		return head{}, fmt.Errorf("campaign: load: %w", err)
	}
	h.Status = Status(status)
	if rule != nil {
		n, err := segment.Parse([]byte(*rule))
		if err != nil {
			return head{}, fmt.Errorf("campaign: stored rule is invalid: %w", err)
		}
		b, err := segment.Marshal(n)
		if err != nil {
			return head{}, fmt.Errorf("campaign: stored rule is invalid: %w", err)
		}
		h.Rule, h.RuleJSON = &n, b
	}
	return h, nil
}

// requireDraftWithRule is the precondition of every content operation.
func (h head) requireDraftWithRule() error {
	if h.Status != StatusDraft {
		return fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	if h.Rule == nil {
		return ErrNoSegment
	}
	return nil
}

// currentWorst is the longest first name among everyone the rule reaches now.
func (s *Service) currentWorst(ctx context.Context, n segment.Node) (int, error) {
	sms, email, err := audienceIDs(ctx, s.d.Pool, n, s.d.Clock)
	if err != nil {
		return 0, err
	}
	return worstFirstName(ctx, s.d.Pool, append(sms, email...))
}

// StreamContent generates copy for a draft. The preconditions are checked
// before the sequence is returned; the sequence stores the revision before it
// yields the final event. A consumer that stops ends the model call and
// nothing is stored.
func (s *Service) StreamContent(ctx context.Context, id string) (iter.Seq[ContentEvent], error) {
	h, err := loadHead(ctx, s.d.Pool, id, false)
	if err != nil {
		return nil, err
	}
	if err := h.requireDraftWithRule(); err != nil {
		return nil, err
	}
	worst, err := s.currentWorst(ctx, *h.Rule)
	if err != nil {
		return nil, err
	}
	req := llm.ContentRequest{
		CampaignID: id,
		Brief:      h.Brief,
		Audience:   llm.Audience{Size: h.Size, RuleJSON: h.RuleJSON},
		Worst:      content.WorstCase{MaxFirstNameRunes: worst},
	}
	return func(yield func(ContentEvent) bool) {
		for ev := range s.d.LLM.StreamContent(ctx, req) {
			switch ev.Kind {
			case llm.EventFinal:
				v, err := s.saveRevision(ctx, id, ev.Final.Content(), "llm", worst)
				if err != nil {
					yield(ContentEvent{Kind: llm.EventError, Err: err})
					return
				}
				yield(ContentEvent{Kind: llm.EventFinal, Content: &v, Repaired: ev.Repaired})
				return
			case llm.EventError:
				yield(ContentEvent{Kind: llm.EventError, Err: ev.Err, Repaired: ev.Repaired})
				return
			default:
				if !yield(ContentEvent{Kind: ev.Kind, Partial: ev.Partial}) {
					return
				}
			}
		}
	}, nil
}

// EditContent stores a human edit as a new revision after validating it
// against today's audience.
func (s *Service) EditContent(ctx context.Context, id string, c content.Content) (ContentView, error) {
	h, err := loadHead(ctx, s.d.Pool, id, false)
	if err != nil {
		return ContentView{}, err
	}
	if err := h.requireDraftWithRule(); err != nil {
		return ContentView{}, err
	}
	worst, err := s.currentWorst(ctx, *h.Rule)
	if err != nil {
		return ContentView{}, err
	}
	if _, err := content.Validate(c, content.WorstCase{MaxFirstNameRunes: worst}); err != nil {
		return ContentView{}, err
	}
	return s.saveRevision(ctx, id, c, "human_edit", worst)
}

// saveRevision writes both channel rows of the next revision in one
// transaction, holding the campaign row so approval cannot interleave.
func (s *Service) saveRevision(ctx context.Context, id string, c content.Content, source string, worst int) (ContentView, error) {
	tx, err := s.d.Pool.Begin(ctx)
	if err != nil {
		return ContentView{}, fmt.Errorf("campaign: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	h, err := loadHead(ctx, tx, id, true)
	if err != nil {
		return ContentView{}, err
	}
	if h.Status != StatusDraft {
		return ContentView{}, fmt.Errorf("%w: status is %s", ErrInvalidState, h.Status)
	}
	var rev int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(revision), 0) + 1 FROM campaign_contents WHERE campaign_id = $1::uuid`, id).Scan(&rev); err != nil {
		return ContentView{}, fmt.Errorf("campaign: next revision: %w", err)
	}
	validation, _ := json.Marshal(map[string]int{"max_first_name_runes": worst})
	for _, r := range []struct {
		channel, body string
		subject       *string
	}{{"sms", c.SMSBody, nil}, {"email", c.EmailBody, &c.EmailSubject}} {
		if _, err := tx.Exec(ctx, `INSERT INTO campaign_contents (campaign_id, channel, revision, subject, body, source, validation)
			VALUES ($1::uuid, $2::channel, $3, $4, $5, $6, $7::jsonb)`, id, r.channel, rev, r.subject, r.body, source, string(validation)); err != nil {
			return ContentView{}, fmt.Errorf("campaign: store revision: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ContentView{}, fmt.Errorf("campaign: commit revision: %w", err)
	}
	return ContentView{Revision: rev, Source: source, SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody, MaxFirstNameRunes: worst}, nil
}

// loadLatestContent returns the newest revision (both channel rows), or nil
// when there is none.
func loadLatestContent(ctx context.Context, q querier, id string) (*ContentView, error) {
	rows, err := q.Query(ctx, `SELECT channel::text, coalesce(subject, ''), body, source, revision, coalesce((validation->>'max_first_name_runes')::int, 0)
		FROM campaign_contents WHERE campaign_id = $1::uuid
		AND revision = (SELECT max(revision) FROM campaign_contents WHERE campaign_id = $1::uuid)`, id)
	if err != nil {
		return nil, fmt.Errorf("campaign: load content: %w", err)
	}
	defer rows.Close()
	var v ContentView
	seen := map[string]bool{}
	for rows.Next() {
		var ch, subject, body string
		var worst int
		if err := rows.Scan(&ch, &subject, &body, &v.Source, &v.Revision, &worst); err != nil {
			return nil, fmt.Errorf("campaign: load content: %w", err)
		}
		seen[ch] = true
		v.MaxFirstNameRunes = worst
		if ch == "sms" {
			v.SMSBody = body
		} else {
			v.EmailSubject, v.EmailBody = subject, body
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("campaign: load content: %w", err)
	}
	if len(seen) == 0 {
		return nil, nil
	}
	if !seen["sms"] || !seen["email"] {
		return nil, fmt.Errorf("campaign: revision %d is missing a channel", v.Revision)
	}
	return &v, nil
}

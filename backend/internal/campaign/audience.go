package campaign

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/segment"
)

// querier is the subset of *pgxpool.Pool and pgx.Tx the audience code needs,
// so the same queries run inside the approval transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Counts is an audience size. Consent is per channel, so SMS and Email are the
// people reachable on each; Total is the distinct people reachable on at least one.
type Counts struct{ SMS, Email, Total int }

// recipient is one person to render a message for.
type recipient struct {
	ID        int64
	FirstName string
}

func counts(sms, email []int64) Counts {
	seen := make(map[int64]struct{}, len(sms)+len(email))
	for _, id := range sms {
		seen[id] = struct{}{}
	}
	for _, id := range email {
		seen[id] = struct{}{}
	}
	return Counts{SMS: len(sms), Email: len(email), Total: len(seen)}
}

// audienceIDs runs the rule once per channel. Compile adds the consent filter.
func audienceIDs(ctx context.Context, q querier, n segment.Node, clk clock.Clock) (sms, email []int64, err error) {
	for _, c := range []struct {
		ch  segment.Channel
		dst *[]int64
	}{{segment.ChannelSMS, &sms}, {segment.ChannelEmail, &email}} {
		comp, err := segment.Compile(n, c.ch, clk)
		if err != nil {
			return nil, nil, fmt.Errorf("campaign: compile %s audience: %w", c.ch, err)
		}
		rows, err := q.Query(ctx, comp.SQL, comp.Args...)
		if err != nil {
			return nil, nil, fmt.Errorf("campaign: %s audience: %w", c.ch, err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return nil, nil, fmt.Errorf("campaign: %s audience: %w", c.ch, err)
		}
		*c.dst = ids
	}
	return sms, email, nil
}

// worstFirstName is the longest first name, in runes, among ids: the number
// content validation needs. No name leaves the database.
func worstFirstName(ctx context.Context, q querier, ids []int64) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT coalesce(max(char_length(first_name)), 0) FROM users WHERE id = ANY($1::bigint[])`, ids).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("campaign: longest first name: %w", err)
	}
	return n, nil
}

// recipients returns who gets a message on ch, with the name to render. The
// compiled query is wrapped in fixed text only; its arguments pass through.
func recipients(ctx context.Context, q querier, n segment.Node, ch segment.Channel, clk clock.Clock) ([]recipient, error) {
	comp, err := segment.Compile(n, ch, clk)
	if err != nil {
		return nil, fmt.Errorf("campaign: compile %s audience: %w", ch, err)
	}
	rows, err := q.Query(ctx, `SELECT x.id, x.first_name FROM users x WHERE x.id IN (`+comp.SQL+`) ORDER BY x.id`, comp.Args...)
	if err != nil {
		return nil, fmt.Errorf("campaign: %s recipients: %w", ch, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (recipient, error) {
		var x recipient
		return x, r.Scan(&x.ID, &x.FirstName)
	})
	if err != nil {
		return nil, fmt.Errorf("campaign: %s recipients: %w", ch, err)
	}
	return out, nil
}
